package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// AI network and queue operations do not need the catalog lock. Review and undo
// take writeMu in the router before reading or replacing book data.
func (s *Server) governance(w http.ResponseWriter, r *http.Request, actor string) {
	if r.Method == "POST" && r.URL.Path == "/api/ai/review" {
		s.reviewAI(w, r, actor)
		return
	}
	size := s.state.displaySettings().AI
	s.mu.Unlock()
	defer s.mu.Lock()
	switch r.Method + " " + r.URL.Path {
	case "GET /api/ai/config", "POST /api/ai/config", "POST /api/ai/test":
		s.aiSettings(w, r, r.URL.Path == "/api/ai/test")
	case "POST /api/ai/jobs":
		s.aiJobAction(w, r)
	case "GET /api/ai/jobs", "GET /api/ai/review", "GET /api/ai/history", "GET /api/ai/aliases":
		s.aiPage(w, r, size)
	case "POST /api/ai/history", "DELETE /api/ai/history", "DELETE /api/ai/aliases", "DELETE /api/ai/jobs":
		var in struct {
			ID     int64
			IDs    []int64
			Action string
		}
		if !decode(w, r, &in) {
			return
		}
		if in.ID != 0 && in.IDs == nil {
			in.IDs = []int64{in.ID}
		} else if in.ID != 0 {
			fail(w, 400, "请勿同时指定单条和批量记录")
			return
		}
		slices.Sort(in.IDs)
		if len(in.IDs) == 0 || len(in.IDs) > 100 || in.IDs[0] <= 0 || len(slices.Compact(in.IDs)) != len(in.IDs) {
			fail(w, 400, "请选择 1 到 100 条不重复的记录")
			return
		}
		var err error
		switch {
		case r.Method == "DELETE" && in.Action == "":
			switch r.URL.Path {
			case "/api/ai/jobs":
				err = s.deleteAIJobs(r.Context(), in.IDs)
			case "/api/ai/aliases":
				err = s.updateSelection(r.Context(), "DELETE FROM metadata_aliases WHERE id IN (SELECT value FROM json_each(?))", in.IDs)
			case "/api/ai/history":
				err = s.updateSelection(r.Context(), "UPDATE metadata_changes SET deleted=1 WHERE deleted=0 AND id IN (SELECT value FROM json_each(?))", in.IDs)
			}
		case r.Method == "POST" && in.Action == "restore":
			err = s.updateSelection(r.Context(), "UPDATE metadata_changes SET deleted=0 WHERE deleted=1 AND id IN (SELECT value FROM json_each(?))", in.IDs)
		case r.Method == "POST" && (in.Action == "undo" || in.Action == "" && in.ID != 0):
			err = s.undoChange(r.Context(), in.IDs...)
		default:
			fail(w, 400, "无效的操作")
			return
		}
		if err == errStaleSelection || err == errAlreadyUndone || err == errBookOffline || err == errLaterChange || err == errFieldChanged {
			fail(w, 409, err.Error())
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, true)
	default:
		fail(w, 404, "接口不存在")
	}
}
func (s *Server) aiPage(w http.ResponseWriter, r *http.Request, size int) {
	p := r.URL.Query()
	kind := p.Get("kind")
	if kind != "" && !metadataKind(kind) {
		fail(w, 400, "无效的书目分类")
		return
	}
	var fields, table string
	var filters []string
	var args []any
	if kind != "" {
		filters = append(filters, "kind=?")
		args = append(args, kind)
	}
	switch r.URL.Path {
	case "/api/ai/jobs":
		table = "ai_jobs"
		filters = append(filters, "status!='deleted'")
		fields = "id,kind,scope,status,created,total,done,calls,tokens,error,model"
	case "/api/ai/history":
		table = "metadata_changes"
		fields = "id,kind,names,actor,origin,count,created,undone,deleted"
		filters = append(filters, "deleted=?")
		args = append(args, p.Get("deleted") == "1")
	case "/api/ai/aliases":
		table = "metadata_aliases"
		fields = "id,kind,source,target"
	case "/api/ai/review":
		table = "ai_suggestions"
		fields = "id,kind,source,target,reason,confidence,count,status,job_id"
		status := p.Get("status")
		if status == "" {
			status = "pending"
		}
		if !slices.Contains([]string{"pending", "ignored", "clean"}, status) {
			fail(w, 400, "无效的审核状态")
			return
		}
		filters = append(filters, "status=?")
		args = append(args, status)
		if status == "pending" {
			fields += ",evidence"
		}
	}
	if q := strings.TrimSpace(p.Get("q")); q != "" && (table == "ai_suggestions" || table == "metadata_aliases") {
		filters = append(filters, "(instr(lower(source),lower(?))>0 OR instr(lower(target),lower(?))>0)")
		args = append(args, q, q)
	}
	from := " FROM " + table
	if len(filters) > 0 {
		from += " WHERE " + strings.Join(filters, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(r.Context(), "SELECT count(*)"+from, args...).Scan(&total); err != nil {
		storageError(w, err)
		return
	}
	page, pages, start, end := adminPage(p.Get("page"), total, size)
	items := []map[string]any{}
	var active bool
	columns := strings.Split(fields, ",")
	err := readRowsContext(r.Context(), s.db, "SELECT "+fields+from+" ORDER BY id DESC LIMIT ? OFFSET ?", func(rows *sql.Rows) error {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		item := map[string]any{}
		for i, k := range columns {
			item[k] = values[i]
		}
		if data, ok := item["names"].(string); ok {
			item["names"] = json.RawMessage(data)
		}
		if item["status"] == "running" || item["status"] == "queued" {
			active = true
		}
		items = append(items, item)
		return nil
	}, append(args, end-start, start)...)
	if err != nil {
		storageError(w, err)
		return
	}
	// Recheck only the displayed page, after releasing the database rows.
	for _, item := range items {
		if item["status"] != "pending" {
			continue
		}
		s.mu.Lock()
		count, current := s.groupEvidence(item["kind"].(string), item["source"].(string))
		s.mu.Unlock()
		if current != item["evidence"] {
			item["previousCount"] = item["count"]
			item["changed"] = true
		}
		item["count"], item["evidence"] = count, current
	}
	if table == "ai_jobs" && !active {
		if err = s.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM ai_jobs WHERE status IN ('queued','running'))`).Scan(&active); err != nil {
			storageError(w, err)
			return
		}
	}
	reply(w, map[string]any{"items": items, "total": total, "page": page, "pages": pages, "active": active})
}

func (s *Server) reviewAI(w http.ResponseWriter, r *http.Request, actor string) {
	var in struct {
		IDs            []int64
		Keep           []int64
		Evidence       map[int64]string
		Confirmed      bool
		Action, Target string
		Remember       bool
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 100 || in.Target != "" && len(in.IDs) != 1 {
		fail(w, 400, "请选择 1 到 100 条建议，修改目标时只能选一条")
		return
	}
	ctx := r.Context()
	if in.Action == "ignore" {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			storageError(w, err)
			return
		}
		defer tx.Rollback()
		if err = decide(ctx, tx, in.IDs, "ignored"); err == nil {
			err = tx.Commit()
		}
		if err == errStaleChange {
			fail(w, 409, err.Error())
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		reply(w, true)
		return
	}
	if in.Action != "accept" {
		fail(w, 400, "无效审核操作")
		return
	}
	change := groupChange{Actor: actor, Names: map[string]string{}, Remember: in.Remember}
	keep := map[int64]string{}
	for _, id := range in.Keep {
		keep[id] = ""
	}
	for _, id := range in.IDs {
		var kind, source, target, evidence string
		err := s.db.QueryRowContext(ctx, `SELECT kind,source,target,evidence FROM ai_suggestions WHERE id=? AND status='pending'`, id).Scan(&kind, &source, &target, &evidence)
		if err == sql.ErrNoRows {
			fail(w, 409, errStaleChange.Error())
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		if in.Target != "" {
			target = strings.TrimSpace(in.Target)
		}
		if !metadataKind(kind) || source == unknownGroup[kind] || source == target || !validGroupName(target) || change.Kind != "" && kind != change.Kind {
			fail(w, 400, "请按同一分类审核，并填写不同于原名的有效目标")
			return
		}
		count, current := s.groupEvidence(kind, source)
		// A changed source requires both explicit acknowledgement and a fresh snapshot.
		if count == 0 || (in.Evidence != nil && in.Evidence[id] != current) ||
			(current != evidence && (!in.Confirmed || in.Evidence == nil)) {
			fail(w, 409, "「"+source+"」的关联书籍已变化，请重新核对最新范围")
			return
		}
		change.Kind = kind
		change.Names[source] = target
		if _, ok := keep[id]; ok {
			keep[id] = source
			change.Ignored = append(change.Ignored, id)
		} else {
			change.Suggestions = append(change.Suggestions, id)
		}
	}
	if change.Kind == "titles" {
		if len(keep) > 0 || change.Remember {
			fail(w, 400, "书籍显示名称不支持合并或保存别名")
			return
		}
		s.applyGroups(w, r, change)
		return
	}
	// A retained name must break exactly one cycle, never an unrelated chain.
	for _, source := range keep {
		next := change.Names[source]
		for steps := 0; next != "" && next != source && steps < len(change.Names); steps++ {
			next = change.Names[next]
		}
		if source == "" || next != source {
			fail(w, 400, "每组循环建议只能选择一个保留名称")
			return
		}
		delete(change.Names, source)
	}
	for source, target := range change.Names {
		path := []string{source}
		for change.Names[target] != "" {
			if start := slices.Index(path, target); start >= 0 {
				fail(w, 409, "请选择要保留的名称（"+strings.Join(path[start:], "、")+"）")
				return
			}
			path = append(path, target)
			target = change.Names[target]
		}
		change.Names[source] = target
	}
	s.applyGroups(w, r, change)
}
