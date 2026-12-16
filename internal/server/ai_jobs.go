package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// One dispatcher per server. Its mutex is never held during model calls or while acquiring s.mu.
type aiWorker struct {
	sync.Mutex
	running bool
	current int64
	cancel  context.CancelFunc
}

type aiSelection struct {
	Kind, Scope, Query string
	Names              []string
}
type aiJob struct {
	aiSelection
	applied      map[string]string
	destinations map[string]bool
	ID           int64
	Cursor       string
	Done         int
}

func (s *Server) startAI() error {
	if _, err := s.db.Exec(`UPDATE ai_jobs SET status='queued' WHERE status='running'`); err != nil {
		return err
	}
	s.wakeAI()
	return nil
}
func (s *Server) setAIConfig(data []byte) error {
	a := &s.aiWorker
	a.Lock()
	defer a.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO ai_config(id,config) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET config=excluded.config`, string(data)); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE ai_jobs SET status='paused',error='配置已更新，请确认后继续' WHERE status IN ('queued','running')`); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil && a.cancel != nil {
		a.cancel()
	}
	return err
}
func (s *Server) afterScanAI() {
	for _, kind := range []string{"publishers", "authors", "series"} {
		if _, err := s.queueAI(aiSelection{Kind: kind, Scope: "incremental"}, true); err != nil {
			slog.Warn("ai_queue", "cause", errorKind(err))
			return
		}
	}
}

var errDisabled = errors.New("请先在后台管理中配置并启用 AI 服务")

func (s *Server) queueAI(sel aiSelection, auto bool) (int64, error) {
	a := &s.aiWorker
	a.Lock()
	defer a.Unlock()
	cfg, err := s.aiConfig()
	if err != nil {
		return 0, err
	}
	if auto && (!cfg.Enabled || !cfg.AfterScan) {
		return 0, nil
	}
	if !cfg.Enabled {
		return 0, errDisabled
	}
	if auto {
		var exists bool
		if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM ai_jobs WHERE kind=? AND scope='incremental' AND status='queued')`, sel.Kind).Scan(&exists); err != nil || exists {
			return 0, err
		}
	}
	raw, _ := json.Marshal(sel)
	res, err := s.db.Exec(`INSERT INTO ai_jobs(kind,scope,selection,status,created,model) VALUES(?,?,?,'queued',?,?)`, sel.Kind, sel.Scope, string(raw), time.Now().UnixMilli(), cfg.Model)
	if err != nil {
		return 0, err
	}
	s.wakeAILocked()
	return res.LastInsertId()
}

// Keep the job ID for existing suggestions and prevent reuse by later jobs.
func (s *Server) deleteAIJobs(ctx context.Context, ids []int64) error {
	a := &s.aiWorker
	a.Lock()
	defer a.Unlock()
	err := s.updateSelection(ctx, `UPDATE ai_jobs SET status='deleted',selection='{}',cursor='',error='',model='',
 kind='',scope='',created=0,total=0,done=0,calls=0,tokens=0
 WHERE status!='deleted' AND id IN (SELECT value FROM json_each(?))`, ids)
	if err == nil && a.cancel != nil && slices.Contains(ids, a.current) {
		a.cancel()
	}
	return err
}

func (s *Server) aiJobAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		aiSelection
		ID     int64
		Action string
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Action == "" {
		in.Query = strings.TrimSpace(in.Query)
		if !metadataKind(in.Kind) || !slices.Contains([]string{"selected", "search", "all", "incremental"}, in.Scope) || in.Scope == "selected" && len(in.Names) == 0 || in.Scope == "search" && in.Query == "" {
			fail(w, 400, "请选择有效的分类和处理范围")
			return
		}
		if in.Scope != "selected" {
			in.Names = nil
		}
		if in.Scope != "search" {
			in.Query = ""
		}
		id, err := s.queueAI(in.aiSelection, false)
		if err == errDisabled {
			fail(w, 400, err.Error())
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, map[string]int64{"ID": id})
		return
	}
	a := &s.aiWorker
	a.Lock()
	defer a.Unlock()
	var query string
	switch in.Action {
	case "pause":
		query = `UPDATE ai_jobs SET status='paused' WHERE id=? AND status IN ('running','queued')`
	case "cancel":
		query = `UPDATE ai_jobs SET status='canceled',error='' WHERE id=? AND status IN ('running','queued','paused','failed')`
	case "resume":
		cfg, err := s.aiConfig()
		if err != nil {
			storageError(w, err)
			return
		}
		if !cfg.Enabled {
			fail(w, 400, errDisabled.Error())
			return
		}
		query = `UPDATE ai_jobs SET status='queued',error='',model=(SELECT json_extract(config,'$.Model') FROM ai_config WHERE id=1) WHERE id=? AND status IN ('failed','paused')`
	default:
		fail(w, 400, "无效操作")
		return
	}
	res, err := s.db.Exec(query, in.ID)
	if err != nil {
		storageError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 409, "任务状态已变化")
		return
	}
	if a.current == in.ID && a.cancel != nil {
		a.cancel()
	}
	s.wakeAILocked()
	reply(w, true)
}
func (s *Server) wakeAI() { s.aiWorker.Lock(); defer s.aiWorker.Unlock(); s.wakeAILocked() }
func (s *Server) wakeAILocked() {
	if !s.aiWorker.running {
		s.aiWorker.running = true
		go s.dispatchAI()
	}
}
func (s *Server) dispatchAI() {
	a := &s.aiWorker
	for {
		a.Lock()
		var job aiJob
		var raw string
		err := s.db.QueryRow(`UPDATE ai_jobs SET status='running' WHERE id=(SELECT id FROM ai_jobs WHERE status='queued' ORDER BY id LIMIT 1) RETURNING id,selection,cursor,done`).Scan(&job.ID, &raw, &job.Cursor, &job.Done)
		if err != nil {
			a.running = false
			a.Unlock()
			if err != sql.ErrNoRows {
				slog.Error("ai_dispatch", "cause", errorKind(err))
			}
			return
		}
		cfg, err := s.aiConfig()
		ctx, cancel := context.WithCancel(context.Background())
		a.current = job.ID
		a.cancel = cancel
		a.Unlock()
		if err == nil {
			err = json.Unmarshal([]byte(raw), &job.aiSelection)
		}
		if err == nil && !cfg.Enabled {
			err = errDisabled
		}
		if err == nil {
			err = s.runAIJob(ctx, cfg, job)
		}
		a.Lock()
		if ctx.Err() == nil {
			status, message := "completed", ""
			if err != nil {
				status, message = "failed", "任务存储失败，请重试"
				var modelErr *aiCallError
				if errors.As(err, &modelErr) || err == errDisabled {
					message = err.Error()
				}
				slog.Warn("ai_job", "job_id", job.ID, "cause", errorKind(err))
			}
			if _, e := s.db.Exec(`UPDATE ai_jobs SET status=?,error=? WHERE id=? AND status='running'`, status, message, job.ID); e != nil {
				slog.Error("ai_finish", "cause", errorKind(e))
			}
		}
		cancel()
		a.current = 0
		a.cancel = nil
		a.Unlock()
	}
}

type aiCallError struct{ error }

func matchKey(kind, n string) string {
	n = strings.ToLower(norm.NFKC.String(n))
	n = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return r
	}, n)
	if kind == "authors" && utf8.RuneCountInString(n) > 2 {
		n = strings.TrimSuffix(n, "著")
	}
	return n
}

// A sorted index supplies a bounded neighbourhood instead of comparing all pairs.
func (s *Server) aiNames(job aiJob) ([]string, func(string) []string) {
	if job.Kind == "titles" {
		return s.aiTitleNames(job), func(string) []string { return nil }
	}
	s.mu.Lock()
	all := map[string]bool{}
	for _, lib := range s.home {
		for name := range lib.groups[job.Kind] {
			if name != unknownGroup[job.Kind] && validGroupName(name) {
				all[name] = true
			}
		}
	}
	s.mu.Unlock()
	type keyName struct{ key, name string }
	ordered := make([]keyName, 0, len(all))
	for n := range all {
		ordered = append(ordered, keyName{matchKey(job.Kind, n), n})
	}
	slices.SortFunc(ordered, func(a, b keyName) int {
		if a.key == b.key {
			return strings.Compare(a.name, b.name)
		}
		return strings.Compare(a.key, b.key)
	})
	selected := map[string]bool{}
	for _, name := range job.Names {
		selected[name] = true
	}
	q := strings.ToLower(job.Query)
	var names []string
	positions := map[string]int{}
	for i, item := range ordered {
		n := item.name
		if n <= job.Cursor || job.Scope == "selected" && !selected[n] || job.Scope == "search" && !strings.Contains(strings.ToLower(n), q) {
			continue
		}
		names = append(names, n)
		positions[n] = i
	}
	slices.Sort(names)
	return names, func(name string) []string {
		i := positions[name]
		item := ordered[i]
		first, _ := utf8.DecodeRuneInString(item.key)
		var candidates []string
		for _, other := range ordered[max(i-3, 0):min(i+4, len(ordered))] {
			if item.name == other.name || item.key == "" || other.key == "" {
				continue
			}
			if r, _ := utf8.DecodeRuneInString(other.key); r == first {
				candidates = append(candidates, other.name)
			}
		}
		return candidates
	}
}

// A title is never a merge candidate for another title.
func (s *Server) aiTitleNames(job aiJob) []string {
	q := strings.ToLower(job.Query)
	names := []string{}
	if job.Scope == "selected" {
		for _, name := range job.Names {
			if name > job.Cursor && validGroupName(name) {
				names = append(names, name)
			}
		}
	} else {
		s.mu.Lock()
		for _, lib := range s.home {
			for name := range s.metadataGroup(lib, "titles") {
				if name > job.Cursor && validGroupName(name) && (q == "" || strings.Contains(strings.ToLower(name), q)) {
					names = append(names, name)
				}
			}
		}
		s.mu.Unlock()
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Call with s.mu held. A work can keep its ID while just one format changes attribution.
func (s *Server) groupEvidence(kind, name string) (int, string) {
	var ids []int64
	count := 0
	for _, lib := range s.home {
		for _, first := range s.metadataGroup(lib, kind)[name] {
			count++
			for _, id := range lib.editions[workPath(s.books[first])] {
				if kind != "series" || s.books[id].supportsSeries() {
					ids = append(ids, id)
				}
			}
		}
	}
	slices.Sort(ids)
	h := sha256.New()
	var header [16]byte
	for _, id := range ids {
		value := fieldValue(s.books[id], kind)
		binary.LittleEndian.PutUint64(header[:8], uint64(id))
		binary.LittleEndian.PutUint64(header[8:], uint64(len(value)))
		h.Write(header[:])
		h.Write([]byte(value))
	}
	return count, fmt.Sprintf("%x", h.Sum(nil))
}

type analysisItem struct {
	aiInput
	fromAlias             bool
	evidence, fingerprint string
	output                aiOutput
}

type aiCached struct{ alias, fingerprint string }

func (s *Server) aiCache(ctx context.Context, kind string, names []string) (map[string]aiCached, error) {
	raw, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	cache := make(map[string]aiCached, len(names))
	err = readRowsContext(ctx, s.db, `SELECT n.value, coalesce(a.target,''), coalesce(s.fingerprint,'')
 FROM json_each(?1) n LEFT JOIN metadata_aliases a ON a.kind=?2 AND a.source=n.value
 LEFT JOIN ai_suggestions s ON s.kind=?2 AND s.source=n.value AND s.status!='accepted'`, func(rows *sql.Rows) error {
		var name string
		var cached aiCached
		if err := rows.Scan(&name, &cached.alias, &cached.fingerprint); err != nil {
			return err
		}
		cache[name] = cached
		return nil
	}, string(raw), kind)
	return cache, err
}

func (s *Server) runAIJob(ctx context.Context, cfg aiConfig, job aiJob) error {
	if cfg.AutoApproveAbove != nil {
		job.applied = map[string]string{}
		job.destinations = map[string]bool{}
		if job.Done > 0 {
			err := readRowsContext(ctx, s.db, `SELECT source,target FROM ai_suggestions WHERE job_id=? AND status='accepted'`, func(rows *sql.Rows) error {
				var source, target string
				if err := rows.Scan(&source, &target); err != nil {
					return err
				}
				job.applied[source] = target
				job.destinations[target] = true
				return nil
			}, job.ID)
			if err != nil {
				return err
			}
		}
	}
	names, candidates := s.aiNames(job)
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_jobs SET total=? WHERE id=? AND status='running'`, job.Done+len(names), job.ID); err != nil {
		return err
	}
	// Read larger cache windows for incremental jobs, but checkpoint every model batch.
	var cache map[string]aiCached
	for len(names) > 0 {
		if len(cache) == 0 {
			var err error
			cache, err = s.aiCache(ctx, job.Kind, names[:min(256, len(names))])
			if err != nil {
				return err
			}
		}
		var work []analysisItem
		var inputs []aiInput
		for len(cache) > 0 && len(work) < cfg.Batch {
			n := names[0]
			names = names[1:]
			cached := cache[n]
			delete(cache, n)
			job.Cursor = n
			job.Done++
			if err := ctx.Err(); err != nil {
				return err
			}
			s.mu.Lock()
			count, evidence := s.groupEvidence(job.Kind, n)
			s.mu.Unlock()
			if count == 0 {
				continue
			}
			alias := cached.alias
			input := aiInput{n, count, candidates(n)}
			data, _ := json.Marshal([]any{promptFor(job.Kind), job.Kind, input, evidence, cfg.Provider, cfg.BaseURL, cfg.Model, alias})
			fingerprint := fmt.Sprintf("%x", sha256.Sum256(data))
			if job.Scope == "incremental" && fingerprint == cached.fingerprint {
				continue
			}
			item := analysisItem{aiInput: input, evidence: evidence, fingerprint: fingerprint}
			if alias != "" {
				item.fromAlias = true
				one := 1.0
				item.output = aiOutput{n, alias, "已确认的别名规则", &one}
			} else {
				inputs = append(inputs, input)
			}
			work = append(work, item)
		}
		if len(inputs) > 0 {
			result := make(map[string]aiOutput, len(inputs))
			if err := s.analyzeBatch(ctx, cfg, job, inputs, result, 0); err != nil {
				return err
			}
			for i := range work {
				if out, ok := result[work[i].Source]; ok {
					work[i].output = out
				}
			}
		}
		if err := s.saveAnalysis(ctx, job, work, cfg.AutoApproveAbove); err != nil {
			return err
		}
	}
	return nil
}

// Keep split results in memory until the complete original batch passes validation.
func (s *Server) analyzeBatch(ctx context.Context, cfg aiConfig, job aiJob, inputs []aiInput, result map[string]aiOutput, attempt int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	items, tokens, err := cfg.analyze(ctx, job.Kind, inputs)
	if _, e := s.db.Exec(`UPDATE ai_jobs SET calls=calls+1,tokens=tokens+? WHERE id=? AND status!='deleted'`, tokens, job.ID); e != nil {
		return e
	}
	if err == nil {
		for source, item := range items {
			result[source] = item
		}
		return nil
	}
	if attempt >= cfg.Retries {
		if errors.Is(err, errAIResponse) {
			err = fmt.Errorf("%w（本次 %d 项）", err, len(inputs))
		}
		return &aiCallError{err}
	}
	if errors.Is(err, errAIResponse) && len(inputs) > 1 {
		mid := len(inputs) / 2
		if err := s.analyzeBatch(ctx, cfg, job, inputs[:mid], result, attempt+1); err != nil {
			return err
		}
		return s.analyzeBatch(ctx, cfg, job, inputs[mid:], result, attempt+1)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second << attempt):
		return s.analyzeBatch(ctx, cfg, job, inputs, result, attempt+1)
	}
}

var contactSuffix = regexp.MustCompile(`(?i)^[\s_·|,，-]*[【（(\[]?\s*(?:微信[号號]?|(?:微信)?公[众眾][号號]|QQ群?|wechat|vx)\s*[:：]\s*[a-z0-9_-]{3,64}\s*[】）)\]]?$`)

// Leave dependent renames for review so an automatic merge cannot cascade.
func (job aiJob) automaticChanges(work []analysisItem, above *int) groupChange {
	change := groupChange{Kind: job.Kind, Actor: fmt.Sprintf("任务 #%d", job.ID), Automatic: true, Names: map[string]string{}}
	if above == nil {
		return change
	}
	sources, targets := map[string]bool{}, map[string]bool{}
	for _, item := range work {
		if item.Source != item.output.Target {
			sources[item.Source] = true
			targets[item.output.Target] = true
		}
	}
	for _, item := range work {
		source, target := item.Source, item.output.Target
		if item.fromAlias || source == target || target == unknownGroup[job.Kind] || *item.output.Confidence <= float64(*above)/100 {
			continue
		}
		if sources[target] || targets[source] || job.destinations[source] || job.applied[target] != "" {
			continue
		}
		if job.Kind == "titles" {
			suffix, ok := strings.CutPrefix(source, target)
			if !ok || !contactSuffix.MatchString(suffix) || !strings.ContainsFunc(target, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
				continue
			}
		}
		change.Names[source] = target
	}
	return change
}

func (s *Server) saveAnalysis(ctx context.Context, job aiJob, work []analysisItem, above *int) error {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	work = slices.DeleteFunc(work, func(item analysisItem) bool {
		_, current := s.groupEvidence(job.Kind, item.Source)
		return current != item.evidence
	})
	change := job.automaticChanges(work, above)
	var updates map[int64]groupUpdate
	var publish func()
	if len(change.Names) > 0 {
		updates, publish = s.prepareGroups(&change)
	}
	s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE ai_jobs SET cursor=?,done=? WHERE id=? AND status='running'`, job.Cursor, job.Done, job.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return context.Canceled
	}
	for _, item := range work {
		out := item.output
		status := "pending"
		if out.Source == out.Target {
			status = "clean"
		}
		result, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO ai_suggestions(kind,source,target,reason,confidence,count,evidence,fingerprint,status,job_id) VALUES(?,?,?,?,?,?,?,?,?,?)`, job.Kind, item.Source, out.Target, out.Reason, *out.Confidence, item.Count, item.evidence, item.fingerprint, status, job.ID)
		if err != nil {
			return err
		}
		if change.Names[item.Source] != "" {
			id, err := result.LastInsertId()
			if err != nil {
				return err
			}
			change.Suggestions = append(change.Suggestions, id)
		}
	}
	if len(updates) > 0 {
		if err := writeGroupRename(ctx, tx, updates, change); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(updates) > 0 {
		s.mu.Lock()
		publish()
		s.mu.Unlock()
		for source, target := range change.Names {
			job.applied[source] = target
			job.destinations[target] = true
		}
	}
	return nil
}
