package server

// 本文件管理书库配置、目录扫描、书籍元数据以及书籍文件服务。
import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Metadata 是从书籍文件和同名 JSON 文件读取的通用书目字段。
type Metadata struct {
	Title                                   string
	Authors                                 []string
	Publisher, Series                       string
	Subjects                                []string
	Description, Language, Identifier, Date string
	Region, Device                          string `json:",omitempty"`
}

// Book 是扫描后可展示和阅读的书籍记录，root 等字段仅供服务端使用。
type Book struct {
	Metadata
	DisplayName            string
	ID                     int64
	Library                int64
	Path, Format           string
	Added                  time.Time
	Pages, FavoriteCount   int
	root, cover, epubCover string
}

func (b Book) supportsSeries() bool {
	format := b.Format
	if format == "" {
		format = fileFormat(b.Path)
	}
	switch strings.ToLower(format) {
	case "epub", "pdf", "txt", "mobi", "azw", "azw3", "fb2", "cbz", "chm":
		return true
	}
	return false
}

// library 新建、更新或删除书库配置，并在配置变化后刷新书目索引。
func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	var lib Library
	if !decode(w, r, &lib) {
		return
	}
	if r.Method == "POST" {
		if formats, ok := libraryFormats[lib.Kind]; ok {
			lib.Formats = formats
		} else if lib.Kind == "" || lib.Kind == "mixed" {
			lib.Kind = "mixed"
		} else {
			fail(w, 400, "书库类型无效")
			return
		}
		if len(lib.Formats) == 0 {
			lib.Formats = slices.Concat(supportedFormats, audioFormats)
		} else {
			lib.Formats = filterLibraryFormats(lib.Formats)
			if len(lib.Formats) == 0 {
				fail(w, 400, "请至少选择一种支持的格式")
				return
			}
		}
		lib.Name = strings.TrimSpace(lib.Name)
		lib.Directory = strings.TrimSpace(lib.Directory)
		if lib.Name == "" || !filepath.IsAbs(lib.Directory) {
			fail(w, 400, "请输入书库名称和绝对目录")
			return
		}
		dir, err := filepath.EvalSymlinks(lib.Directory)
		if err != nil {
			fail(w, 400, "目录不存在")
			return
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			fail(w, 400, "目录不可用")
			return
		}
		f, err := os.Open(dir)
		if err != nil {
			fail(w, 400, "目录不可读")
			return
		}
		f.Close()
		lib.Directory = dir
	}
	scanNeeded := lib.ID == 0 || r.Method == "DELETE"
	libraryIndex := -1
	previousLibraryID := lib.ID
	if s.update(w, func(next *State) error {
		for i, item := range next.Libraries {
			if item.ID != lib.ID {
				continue
			}
			if r.Method == "DELETE" || item.Directory != lib.Directory || !sameStrings(item.Formats, lib.Formats) {
				for id, user := range next.Users {
					user.LibraryIDs = slices.DeleteFunc(user.LibraryIDs, func(id int64) bool { return id == item.ID })
					next.Users[id] = user
				}
			}
			if r.Method == "DELETE" {
				next.Libraries = append(next.Libraries[:i], next.Libraries[i+1:]...)
			} else {
				if item.Directory != lib.Directory {
					scanNeeded = true
					libraryIndex = i
					lib.ID = 0
				} else if item.Kind != lib.Kind || !sameStrings(item.Formats, lib.Formats) {
					scanNeeded = true
					libraryIndex = i
				}
				lib.key = item.key
				next.Libraries[i] = lib
			}
			return nil
		}
		if lib.ID != 0 || r.Method == "DELETE" {
			return errors.New("书库不存在")
		}
		libraryIndex = len(next.Libraries)
		next.Libraries = append(next.Libraries, lib)
		return nil
	}) {
		if scanNeeded {
			var libraryID int64
			if libraryIndex >= 0 {
				libraryID = s.state.Libraries[libraryIndex].ID
			}
			if previousLibraryID != 0 && previousLibraryID != libraryID {
				for id, book := range s.books {
					if book.Library == previousLibraryID {
						delete(s.books, id)
					}
				}
				delete(s.directories, previousLibraryID)
				delete(s.home, previousLibraryID)
				s.adminGroups = nil
			}
			if libraryID > 0 {
				s.enqueueScan(libraryID, "扫描书库", w.Header().Get("X-Request-ID"))
			}
		}
		reply(w, true)
	}
}

func normalizeLibraryFormats(formats []string) []string {
	result := filterLibraryFormats(formats)
	if len(result) == 0 {
		return slices.Clone(supportedFormats)
	}
	return result
}

func filterLibraryFormats(formats []string) []string {
	allowed := make(map[string]bool, len(supportedFormats))
	for _, format := range supportedFormats {
		allowed[format] = true
	}
	seen := map[string]bool{}
	result := []string{}
	for _, format := range formats {
		format = strings.ToLower(strings.TrimSpace(format))
		if (allowed[format] || isAudioFormat(format)) && !seen[format] {
			seen[format] = true
			result = append(result, format)
		}
	}
	slices.Sort(result)
	return result
}

func sameStrings(a, b []string) bool {
	a, b = normalizeLibraryFormats(a), normalizeLibraryFormats(b)
	return slices.Equal(a, b)
}

func (s *Server) queueLibraryTask(w http.ResponseWriter, r *http.Request, label string) {
	var in struct{ ID int64 }
	if !decode(w, r, &in) {
		return
	}
	if in.ID <= 0 {
		fail(w, http.StatusBadRequest, "书库编号无效")
		return
	}
	if !slices.ContainsFunc(s.state.Libraries, func(lib Library) bool { return lib.ID == in.ID }) {
		fail(w, http.StatusNotFound, errLibraryNotFound.Error())
		return
	}
	if slices.Contains(s.activeScans(), in.ID) {
		fail(w, 409, "该书库已有任务，请在后台任务中查看")
		return
	}
	s.enqueueScan(in.ID, label, w.Header().Get("X-Request-ID"))
	reply(w, true)
}

func (s *Server) enqueueScan(libraryID int64, label, requestID string) {
	if libraryID <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.taskMu.Lock()
	s.taskID++
	task := BackgroundTask{ID: s.taskID, LibraryID: libraryID, Type: label, Status: "queued", Created: time.Now(), cancel: cancel}
	for _, library := range s.state.Libraries {
		if library.ID == libraryID {
			task.Library = library.Name
			break
		}
	}
	index := len(s.tasks)
	s.tasks = append(s.tasks, task)
	s.taskRevision++
	s.taskMu.Unlock()
	logger := slog.With("request_id", requestID, "task_id", task.ID)
	logger.Info("scan", "library_id", libraryID, "status", "queued")
	go s.runScanTask(ctx, index, task, logger)
}

func (s *Server) cancelScan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     int64
		Action string
	}
	if !decode(w, r, &in) {
		return
	}
	if in.ID <= 0 || in.Action != "cancel" {
		fail(w, 400, "无效的任务操作")
		return
	}
	s.taskMu.Lock()
	index := slices.IndexFunc(s.tasks, func(task BackgroundTask) bool { return task.ID == in.ID })
	if index < 0 {
		s.taskMu.Unlock()
		fail(w, 404, "任务不存在")
		return
	}
	task := &s.tasks[index]
	if task.cancel == nil || (task.Status != "queued" && task.Status != "running") {
		s.taskMu.Unlock()
		fail(w, 409, "任务正在取消、提交或已结束，请刷新任务列表")
		return
	}
	task.cancel()
	task.cancel = nil
	if task.Status == "queued" {
		now := time.Now()
		task.Status, task.Finished = "canceled", &now
	} else {
		task.Status = "canceling"
	}
	s.taskRevision++
	status := task.Status
	s.taskMu.Unlock()
	slog.Info("scan", "task_id", in.ID, "status", status)
	reply(w, true)
}

func (s *Server) runScanTask(ctx context.Context, index int, task BackgroundTask, logger *slog.Logger) {
	defer task.cancel()
	libraryID := task.LibraryID
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	started := time.Now()
	s.taskMu.Lock()
	if ctx.Err() != nil {
		s.taskMu.Unlock()
		return
	}
	s.tasks[index].Status = "running"
	s.taskRevision++
	s.tasks[index].Started = &started
	s.taskMu.Unlock()
	logger.Info("scan", "library_id", libraryID, "status", "running", "queue_wait", started.Sub(task.Created).Round(time.Microsecond))
	stats := scanStats{logger: logger, ctx: ctx}
	// Serialize the last cancellation check and the transition to an irreversible commit.
	stats.beforeCommit = func() error {
		s.taskMu.Lock()
		defer s.taskMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		s.tasks[index].Status = "committing"
		s.tasks[index].cancel = nil
		s.taskRevision++
		return nil
	}
	run := s.scanScope
	if task.Type == availabilityTask {
		run = s.checkAvailability
	}
	err := run(libraryID, &stats, func(library, book string) {
		s.taskMu.Lock()
		s.tasks[index].CurrentLibrary = library
		s.tasks[index].CurrentBook = book
		s.tasks[index].FileIndex = stats.fileIndex
		s.tasks[index].FileTotal = stats.fileTotal
		s.tasks[index].FilesCounted = stats.filesCounted
		s.taskRevision++
		s.taskMu.Unlock()
	})
	s.taskMu.Lock()
	finished := time.Now()
	s.tasks[index].Finished = &finished
	s.taskRevision++
	s.tasks[index].CurrentLibrary = ""
	s.tasks[index].CurrentBook = ""
	s.tasks[index].cancel = nil
	if ctx.Err() != nil {
		s.tasks[index].Status = "canceled"
	} else if err != nil {
		s.tasks[index].Status = "failed"
		s.tasks[index].Error = err.Error()
	} else {
		s.tasks[index].RemovedBooks = stats.removedBooks
		s.tasks[index].RemovedDirectories = stats.removedDirectories
		s.tasks[index].RemovedTracks = stats.removedTracks
		s.tasks[index].Status = "completed"
		s.completedScans++
	}
	s.taskMu.Unlock()
	duration := finished.Sub(started).Round(time.Millisecond)
	if ctx.Err() != nil {
		logger.Info("scan", "library_id", libraryID, "status", "canceled", "duration", duration)
		return
	}
	if err != nil {
		logger.Error("scan", "library_id", libraryID, "status", "failed", "duration", duration, "cause", errorKind(err))
		return
	}
	logger.Info("scan", "library_id", libraryID, "status", "completed", "duration", duration, "indexed_books", stats.indexed, "total_indexed_books", stats.total, "entries_with_errors", stats.walkErrors, "index_duration", stats.indexDuration)
	if task.Type != availabilityTask {
		s.afterScanAI()
	}
}

type scanStats struct {
	ctx                                             context.Context
	beforeCommit                                    func() error
	logger                                          *slog.Logger
	fileIndex, fileTotal                            int
	filesCounted                                    bool
	removedBooks, removedDirectories, removedTracks int
	indexed, total, walkErrors                      int
	indexDuration                                   time.Duration
}

type directoryOption struct {
	Name string
	Path string
}

type directoryListing struct {
	Path        string
	Parent      string
	Directories []directoryOption
}

// browseDirectories 为管理员列出指定目录中的子目录，供书库路径选择器使用。
func browseDirectories(w http.ResponseWriter, r *http.Request) {
	directory := strings.TrimSpace(r.URL.Query().Get("path"))
	if directory == "" {
		workingDirectory, err := os.Getwd()
		if err != nil {
			fail(w, http.StatusInternalServerError, "无法读取当前目录")
			return
		}
		directory = workingDirectory
	}
	if !filepath.IsAbs(directory) {
		fail(w, http.StatusBadRequest, "目录路径必须是绝对路径")
		return
	}

	resolved, err := filepath.EvalSymlinks(filepath.Clean(directory))
	if err != nil {
		fail(w, http.StatusBadRequest, "目录不存在或不可访问")
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		fail(w, http.StatusBadRequest, "请选择有效目录")
		return
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		fail(w, http.StatusForbidden, "无法读取该目录")
		return
	}

	listing := directoryListing{Path: resolved, Directories: make([]directoryOption, 0)}
	parent := filepath.Dir(resolved)
	if parent != resolved {
		listing.Parent = parent
	}
	for _, entry := range entries {
		isDirectory := entry.IsDir()
		if !isDirectory && entry.Type()&os.ModeSymlink != 0 {
			childInfo, err := os.Stat(filepath.Join(resolved, entry.Name()))
			isDirectory = err == nil && childInfo.IsDir()
		}
		if !isDirectory {
			continue
		}
		childPath := filepath.Join(resolved, entry.Name())
		if childPath, err = filepath.EvalSymlinks(childPath); err != nil {
			continue
		}
		listing.Directories = append(listing.Directories, directoryOption{Name: entry.Name(), Path: childPath})
	}
	reply(w, listing)
}

var (
	errLibraryNotFound    = errors.New("书库不存在")
	errLibraryUnavailable = errors.New("书库目录不可用")
)

// dir 是相对于书库根目录的目录路径，不包含文件名。
func ignoredLibraryDir(dir string) bool {
	for name := range strings.SplitSeq(dir, "/") {
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@") {
			return true
		}
	}
	return false
}

// 任务详情只显示书库内的相对路径，避免原始错误泄露主机路径。
func scanReadError(rel string, err error) error {
	entry := "部分目录或文件"
	if filepath.IsLocal(rel) && rel != "." {
		entry = "“" + filepath.ToSlash(rel) + "”"
	}
	reason := "读取失败，请检查存储连接"
	switch {
	case err == nil:
		reason = "文件类型已改变"
	case errors.Is(err, os.ErrPermission):
		reason = "权限不足，请检查扫描进程的访问权限"
	case errors.Is(err, os.ErrNotExist):
		reason = "路径已不存在，请确认文件是否已移动或删除"
	case os.IsTimeout(err):
		reason = "读取超时，请检查存储连接"
	}
	return errors.New(entry + "无法读取（" + reason + "），已保留上次扫描结果")
}

// scanScope 仅提取指定书库的元数据，提交成功后替换该库的内存索引。
func (s *Server) scanScope(libraryID int64, stats *scanStats, progress func(library, book string)) error {
	ctx := stats.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if libraryID <= 0 {
		return errLibraryNotFound
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.state.Libraries, func(lib Library) bool { return lib.ID == libraryID })
	if i < 0 {
		s.mu.Unlock()
		return errLibraryNotFound
	}
	lib := s.state.Libraries[i]
	s.mu.Unlock()
	books := map[string]Book{}
	var audio *audioScan
	sidecars := map[string]bool{}
	var directories []string
	if progress != nil {
		progress(lib.Name, "")
	}
	info, err := os.Stat(lib.Directory)
	if err != nil || !info.IsDir() {
		return errLibraryUnavailable
	}
	started := time.Now()
	hasAudio := slices.ContainsFunc(lib.Formats, isAudioFormat)
	// Keep only relative paths so counting and processing use the same files
	// without a second directory walk on network storage.
	var files, cueFiles []string
	discFiles := map[string]videoPart{}
	discTitles := map[string]string{}
	scanDiscs := len(lib.Formats) == 0 || slices.Contains(lib.Formats, "bdmv")
	err = filepath.WalkDir(lib.Directory, func(file string, d os.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			if file != lib.Directory && ignoredLibraryDir(d.Name()) {
				return filepath.SkipDir
			}
			if rel, err := filepath.Rel(lib.Directory, file); err == nil && rel != "." {
				directories = append(directories, filepath.ToSlash(rel))
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		format := fileFormat(file)
		if format == "bdmv" {
			return nil
		}
		if scanDiscs && format == "m2ts" && discStream.MatchString(filepath.ToSlash(file)) {
			rel, err := filepath.Rel(lib.Directory, file)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			dir := filepath.Dir(filepath.Dir(rel))
			if info.Size() > discFiles[dir].size {
				discFiles[dir] = videoPart{name: rel, size: info.Size()}
			}
			return nil
		}
		if hasAudio && format == "cue" {
			rel, err := filepath.Rel(lib.Directory, file)
			if err != nil {
				return err
			}
			cueFiles = append(cueFiles, rel)
			return nil
		}
		isAudio := isAudioFormat(format) && hasAudio
		if !isAudio && !slices.Contains(supportedFormats, format) {
			return nil
		}
		if len(lib.Formats) > 0 && !slices.Contains(lib.Formats, format) && !slices.Contains(lib.Formats, transportFormats[format]) {
			return nil
		}
		rel, err := filepath.Rel(lib.Directory, file)
		if err != nil {
			return err
		}
		files = append(files, rel)
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		stats.walkErrors++
		stats.logger.Warn("scan_walk", "library_id", lib.ID, "cause", errorKind(err))
		var pathErr *os.PathError
		var rel string
		if errors.As(err, &pathErr) {
			rel, _ = filepath.Rel(lib.Directory, pathErr.Path)
			if rel == "." {
				return errLibraryUnavailable
			}
		}
		return scanReadError(rel, err)
	}
	for dir, clip := range discFiles {
		files = append(files, clip.name)
		title := filepath.Base(filepath.Dir(filepath.Join(lib.Directory, dir)))
		if dir == "." {
			title = filepath.Base(filepath.Dir(lib.Directory))
		}
		discTitles[clip.name] = title
	}
	stats.fileTotal, stats.filesCounted = len(files), true
	if progress != nil {
		progress(lib.Name, "")
	}
	root, err := os.OpenRoot(lib.Directory)
	if err != nil {
		return errLibraryUnavailable
	}
	defer root.Close()
	if hasAudio {
		audio, err = s.startAudioScan(ctx, lib, root)
		if err != nil {
			return err
		}
		if err := audio.loadCues(ctx, cueFiles, files); err != nil {
			return err
		}
	}
	for index, rel := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := strings.TrimSuffix(rel, filepath.Ext(rel))
		stats.fileIndex = index + 1
		if progress != nil {
			progress(lib.Name, filepath.Base(base))
		}
		info, err := root.Lstat(rel)
		if err != nil || !info.Mode().IsRegular() {
			stats.walkErrors++
			cause := "file_type_changed"
			if err != nil {
				cause = errorKind(err)
			}
			stats.logger.Warn("scan_stat", "library_id", lib.ID, "cause", cause)
			return scanReadError(rel, err)
		}
		format := fileFormat(rel)
		if transport := transportFormats[format]; transport != "" {
			if transportStream(root, rel) {
				format = transport
			}
			if len(lib.Formats) > 0 && !slices.Contains(lib.Formats, format) {
				continue
			}
		}
		if audio != nil && isAudioFormat(format) {
			audio.add(ctx, lib, rel, info, sidecars)
			continue
		}
		b := Book{Library: lib.ID, Path: filepath.ToSlash(rel), Format: format, Added: info.ModTime(), root: lib.Directory}
		b.Title = filepath.Base(base)
		if title, ok := discTitles[rel]; ok {
			b.Title = title
			b.Format = "bdmv"
		}
		if format == "m3u8" {
			p, err := localHLS(root, rel, 0)
			if err != nil {
				if !errors.Is(err, errPlaylist) && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				continue
			}
			for _, part := range p.parts {
				sidecars[bookKey(lib.key, part.name)] = true
			}
			for _, child := range p.children {
				sidecars[bookKey(lib.key, child)] = true
			}
			if p.init != "" {
				sidecars[bookKey(lib.key, p.init)] = true
			}
		}
		if opdsMedia[format] != "" {
			b.DisplayName = b.Title
		}
		if format == "epub" {
			b.loadEPUB()
		}
		if format == "pdf" {
			b.loadPDF()
		}
		if format == "jpg" || format == "jpeg" {
			b.loadPhoto(root)
		}
		if format != "json" {
			for _, prefix := range b.sidecarBases() {
				f, err := root.Open(prefix + ".json")
				if err != nil {
					continue
				}
				var override Metadata
				if json.NewDecoder(io.LimitReader(f, 65536)).Decode(&override) == nil {
					if imageFormats[format] {
						if override.Region != "" {
							b.Region = override.Region
						}
						if override.Device != "" {
							b.Device = override.Device
						}
					}
					if imageFormats[format] && (override.Region != "" || override.Device != "") || override.Title != "" || override.Authors != nil || override.Publisher != "" || override.Series != "" || override.Subjects != nil ||
						override.Description != "" || override.Language != "" || override.Identifier != "" || override.Date != "" {
						sidecars[bookKey(lib.key, prefix+".json")] = true
					}
					if override.Title != "" {
						b.Title = override.Title
					}
					if override.Authors != nil {
						b.Authors = override.Authors
					}
					if override.Publisher != "" {
						b.Publisher = override.Publisher
					}
					if override.Series != "" {
						b.Series = override.Series
					}
					if override.Subjects != nil {
						b.Subjects = override.Subjects
					}
					if override.Description != "" {
						b.Description = override.Description
					}
					if override.Language != "" {
						b.Language = override.Language
					}
					if override.Identifier != "" {
						b.Identifier = override.Identifier
					}
					if override.Date != "" {
						b.Date = override.Date
					}
				}
				f.Close()
			}
		}
		if format != "json" && !imageFormats[format] {
			b.cover = b.sidecarCover(root)
			if b.cover != "" {
				sidecars[bookKey(lib.key, b.cover)] = true
			}
		}
		books[bookKey(lib.key, rel)] = b
	}
	if audio != nil {
		stats.logger.Info("audio_scan", "library_id", lib.ID, "tracks", audio.count, "changed", len(audio.changed), "removed", len(audio.remaining))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stats.logger.DebugContext(ctx, "scan_walk", "library_id", lib.ID, "files", stats.fileTotal, "candidate_books", len(books), "directories", len(directories), "duration", time.Since(started).Round(time.Microsecond))
	if progress != nil {
		progress("", "")
	}
	for id := range sidecars {
		delete(books, id)
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	// A library can be removed or replaced while its files are being read.
	current := slices.ContainsFunc(s.state.Libraries, func(now Library) bool {
		return now.ID == libraryID && now.key == lib.key && now.Kind == lib.Kind && slices.Equal(now.Formats, lib.Formats)
	})
	s.mu.Unlock()
	if !current {
		return errLibraryNotFound
	}
	indexStart := time.Now()
	plan, err := s.prepareScan(ctx, books, libraryID)
	if err != nil {
		return err
	}
	plan.directories = directories
	if err := s.commitScan(ctx, plan, books, libraryID, audio, stats.beforeCommit); err != nil {
		return err
	}
	stats.indexDuration = time.Since(indexStart).Round(time.Millisecond)
	stats.indexed = len(books)
	stats.total = len(s.books)
	return nil
}

// Called under mu after the SQLite transaction commits.
func (s *Server) publishScan(plan *scanIndex, books map[string]Book, libraryID int64) {
	if s.books == nil {
		s.books = make(map[int64]Book, len(books))
	}
	if s.home == nil {
		s.home = make(map[int64]*homeLibrary)
	}
	for _, id := range plan.removed {
		delete(s.books, id)
	}
	for _, key := range plan.changed {
		book := books[key]
		s.books[book.ID] = book
	}
	if plan.rebuild() {
		if plan.home == nil {
			delete(s.home, libraryID)
		} else {
			s.home[libraryID] = plan.home
		}
		s.adminGroups = nil
	}
	if s.directories == nil {
		s.directories = make(map[int64][]string)
	}
	s.directories[libraryID] = plan.directories
}

// Apply the movie's metadata after the representative stream's defaults.
func (b Book) sidecarBases() []string {
	base := strings.TrimSuffix(b.Path, filepath.Ext(b.Path))
	if movie := b.discSidecarBase(); movie != "" {
		return []string{base, movie}
	}
	return []string{base}
}

func (b Book) sidecarCover(root *os.Root) string {
	bases := b.sidecarBases()
	slices.Reverse(bases)
	for _, base := range bases {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			if info, err := root.Stat(base + ext); err == nil && info.Mode().IsRegular() {
				return base + ext
			}
		}
	}
	return ""
}

func (b Book) open() (*os.File, error) {
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(b.Path))
}

func (b *Book) loadPDF() {
	f, err := b.open()
	if err != nil {
		return
	}
	defer f.Close()
	cmd := exec.Command("pdfinfo", "/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	out, err := cmd.Output()
	if err != nil {
		return
	}
	hasXMP := false
	for _, line := range strings.Split(string(out), "\n") {
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		switch key {
		case "Title":
			b.Title = value
		case "Author":
			b.Authors = []string{value}
		case "Publisher":
			b.Publisher = value
		case "Metadata Stream":
			hasXMP = value == "yes"
		case "Subject":
			b.Description = value
		case "Keywords":
			b.Subjects = []string{value}
		case "CreationDate":
			b.Date = value
		case "Pages":
			b.Pages, _ = strconv.Atoi(value)
		}
	}
	// -custom replaces the normal report, which provides the page count and XMP flag.
	cmd = exec.Command("pdfinfo", "-custom", "/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	if custom, err := cmd.Output(); err == nil {
		for _, line := range strings.Split(string(custom), "\n") {
			line = strings.TrimPrefix(line, "calibre:")
			key, value, _ := strings.Cut(line, ":")
			if name := strings.TrimSpace(value); strings.EqualFold(key, "series") && name != "" {
				b.Series = name
				break
			}
		}
	}

	if b.Series == "" && hasXMP {
		cmd := exec.Command("pdfinfo", "-meta", "/proc/self/fd/3")
		cmd.ExtraFiles = []*os.File{f}
		stdout, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			b.Series = pdfXMPSeries(io.LimitReader(stdout, 1<<20))
			stdout.Close()
			_ = cmd.Wait()
		}
	}
}

func pdfXMPSeries(r io.Reader) string {
	decoder := xml.NewDecoder(r)
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if strings.EqualFold(start.Name.Local, "series") {
			var value struct {
				Text  string   `xml:",chardata"`
				Items []string `xml:"Seq>li"`
			}
			if decoder.DecodeElement(&value, &start) != nil {
				return ""
			}
			for _, item := range append([]string{value.Text}, value.Items...) {
				if name := strings.TrimSpace(item); name != "" {
					return name
				}
			}
		}
		for _, attr := range start.Attr {
			if attr.Name.Space != "xmlns" && strings.EqualFold(attr.Name.Local, "series") {
				if name := strings.TrimSpace(attr.Value); name != "" {
					return name
				}
			}
		}
	}
}

func archive(f *os.File) (*zip.Reader, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return zip.NewReader(f, info.Size())
}

func zipData(z *zip.Reader, name string, limit int64) ([]byte, error) {
	for _, entry := range z.File {
		if entry.Name != name {
			continue
		}
		if entry.UncompressedSize64 > uint64(limit) {
			return nil, errors.New("资源过大")
		}
		f, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, limit))
	}
	return nil, os.ErrNotExist
}

func (b *Book) loadEPUB() {
	f, err := b.open()
	if err != nil {
		return
	}
	defer f.Close()
	z, err := archive(f)
	if err != nil {
		return
	}
	container, err := zipData(z, "META-INF/container.xml", 1<<20)
	if err != nil {
		return
	}
	// A container can list multiple renditions. Use its first package.
	var root struct {
		Files []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if xml.Unmarshal(container, &root) != nil || len(root.Files) == 0 {
		return
	}
	packagePath := root.Files[0].Path
	data, err := zipData(z, packagePath, 2<<20)
	if err != nil {
		return
	}
	var pkg struct {
		Metadata struct {
			Title       string   `xml:"title"`
			Authors     []string `xml:"creator"`
			Publisher   string   `xml:"publisher"`
			Subjects    []string `xml:"subject"`
			Description string   `xml:"description"`
			Language    string   `xml:"language"`
			Identifier  string   `xml:"identifier"`
			Date        string   `xml:"date"`
			Meta        []struct {
				Name     string `xml:"name,attr"`
				Content  string `xml:"content,attr"`
				ID       string `xml:"id,attr"`
				Property string `xml:"property,attr"`
				Refines  string `xml:"refines,attr"`
				Text     string `xml:",chardata"`
			} `xml:"meta"`
		} `xml:"metadata"`
		Items []struct {
			ID         string `xml:"id,attr"`
			Href       string `xml:"href,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"manifest>item"`
	}
	if xml.Unmarshal(data, &pkg) != nil {
		return
	}
	if pkg.Metadata.Title != "" {
		b.Title = pkg.Metadata.Title
	}
	b.Authors, b.Publisher = pkg.Metadata.Authors, pkg.Metadata.Publisher
	b.Subjects, b.Description = pkg.Metadata.Subjects, pkg.Metadata.Description
	b.Language, b.Identifier, b.Date = pkg.Metadata.Language, pkg.Metadata.Identifier, pkg.Metadata.Date
	coverID := ""
	seriesCollections := make(map[string]bool)
	for _, meta := range pkg.Metadata.Meta {
		if meta.Name == "cover" {
			coverID = meta.Content
		}
		if meta.Name == "calibre:series" {
			b.Series = strings.TrimSpace(meta.Content)
		}
		if meta.Property == "collection-type" && strings.TrimSpace(meta.Text) == "series" {
			seriesCollections[meta.Refines] = true
		}
	}
	for _, meta := range pkg.Metadata.Meta {
		if meta.Property == "belongs-to-collection" && meta.ID != "" && seriesCollections["#"+meta.ID] {
			if name := strings.TrimSpace(meta.Text); name != "" {
				b.Series = name
				break
			}
		}
	}
	for _, item := range pkg.Items {
		u, err := url.Parse(item.Href)
		if err != nil || u.IsAbs() || u.Host != "" {
			continue
		}
		name := path.Join(path.Dir(packagePath), u.Path)
		if strings.Contains(" "+item.Properties+" ", " cover-image ") || (coverID != "" && item.ID == coverID) {
			b.epubCover = name
		}
	}
}

// serveBook 提供原文件下载、阅读器文件流和封面。
func serveBook(w http.ResponseWriter, r *http.Request, b Book) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	action := r.PathValue("action")
	if b.Format == "epub" && (action == "manifest" || action == "chapters" || action == "chapter") {
		fail(w, http.StatusGone, "EPUB 阅读器已更新，请刷新整个页面后重新打开书籍")
		return
	}
	if !slices.Contains(supportedFormats, b.Format) {
		fail(w, 404, "不支持的文件格式")
		return
	}
	if b.Format == "epub" && action == "cover" && b.epubCover == "" {
		b.loadEPUB()
	}
	if action == "cover" && b.cover == "" && !imageFormats[b.Format] {
		if root, err := os.OpenRoot(b.root); err == nil {
			b.cover = b.sidecarCover(root)
			root.Close()
		}
	}
	if action == "cover" && b.cover != "" {
		root, err := os.OpenRoot(b.root)
		if err == nil {
			defer root.Close()
			if f, err := root.Open(b.cover); err == nil {
				defer f.Close()
				if info, err := f.Stat(); err == nil && info.Mode().IsRegular() {
					if header, err := previewHeader(f); err == nil && info.Size() <= 8<<20 && detectImage(header) != "" && fitsImage(io.NewSectionReader(f, 0, info.Size()), detectImage(header), 12_000_000) {
						w.Header().Set("Content-Type", detectImage(header))
						offlineFile(w, r, b.cover, f, info)
						return
					}
				}
			}
		}
	}
	if action == "cover" && isVideo(b.Format) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	f, err := b.open()
	if err != nil {
		logFailure(w, "book_open", err)
		fail(w, 404, "无法打开书籍")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		logFailure(w, "book_stat", err)
		fail(w, 404, "无法打开书籍")
		return
	}
	if b.Format == "chm" && (action == "manifest" || action == "chapter" || action == "resource") {
		serveCHM(w, r, b, f, info)
		return
	}
	if isVideo(b.Format) {
		switch action {
		case "video":
			serveVideoInfo(w, r, b, f)
			return
		case "subtitle":
			serveSubtitle(w, r, b, f)
			return
		}
	}
	switch action {
	case "download":
		kind := "application/octet-stream"
		if isOPDSBookRequest(r) {
			kind = opdsMedia[b.Format]
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(b.Path)}))
		offlineFile(w, r, filepath.Base(b.Path), f, info)
	case "file":
		logFields(w, slog.Int64("file_bytes", info.Size()))
		if isVideo(b.Format) {
			if r.URL.Query().Has("compat") {
				if offlineRequest(r) {
					serveOfflineVideo(w, r, b)
				} else {
					serveCompatibleMP4(w, r, f, b)
				}
				return
			}
			w.Header().Set("Content-Type", media.Video[b.Format].MIME)
			offlineFile(w, r, filepath.Base(b.Path), f, info)
			return
		}
		if offlineRequest(r) && r.URL.Query().Get("office") == "pdf" && officeFormat(b.Format) {
			serveOfflineOffice(w, r, b)
			return
		}
		if offlineRequest(r) && r.URL.Query().Get("comic") == "cbz" &&
			(b.Format == "cbr" || b.Format == "cb7" || b.Format == "cbt") {
			serveOfflineComic(w, r, b)
			return
		}
		if downloadOnly(b.Format) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "attachment")
			offlineFile(w, r, filepath.Base(b.Path), f, info)
			return
		}
		if r.URL.Query().Has("preview") && previewFile(w, r, f, b.Format, info.Size()) {
			return
		}
		switch b.Format {
		case "pdf":
			w.Header().Set("Content-Type", "application/pdf")
		case "epub":
			w.Header().Set("Content-Type", "application/epub+zip")
			w.Header().Set("Content-Disposition", "attachment")
		case "chm":
			w.Header().Set("Content-Type", opdsMedia["chm"])
			w.Header().Set("Content-Disposition", "attachment")
		case "mobi", "azw", "azw3":
			w.Header().Set("Content-Type", "application/octet-stream")
		case "fb2":
			w.Header().Set("Content-Type", "application/x-fictionbook+xml")
		case "cbz":
			w.Header().Set("Content-Type", "application/vnd.comicbook+zip")
		default:
			if imageFormats[b.Format] {
				if !serveImage(w, r, f, b, info) {
					logFailure(w, "image_preview", nil)
					fail(w, 422, "图片加载失败")
				}
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		offlineFile(w, r, filepath.Base(b.Path), f, info)
	case "cover":
		if imageFormats[b.Format] && serveImage(w, r, f, b, info) {
			return
		}
		if b.Format == "pdf" {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "pdftoppm", "-f", "1", "-l", "1", "-singlefile", "-scale-to", "420", "-png", "/proc/self/fd/3")
			cmd.ExtraFiles = []*os.File{f}
			if data, err := cmd.Output(); err == nil {
				w.Header().Set("Content-Type", "image/png")
				offlineBytes(w, r, data)
				return
			} else {
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				if errors.Is(err, exec.ErrNotFound) {
					logFields(w, slog.String("stage", "pdftoppm_missing"))
				} else {
					logFailure(w, "pdf_cover", err)
				}
			}
		}
		if b.epubCover != "" {
			if z, err := archive(f); err == nil {
				if data, err := zipData(z, b.epubCover, 8<<20); err == nil {
					kind := http.DetectContentType(data)
					if detectImage(data) != "" && fitsImage(bytes.NewReader(data), kind, 12_000_000) {
						w.Header().Set("Content-Type", kind)
						offlineBytes(w, r, data)
						return
					}
				}
			}
		}
		fail(w, 404, "书籍没有封面")
	default:
		fail(w, 404, "资源不存在")
	}
}

func serveImage(w http.ResponseWriter, r *http.Request, f *os.File, b Book, info os.FileInfo) bool {
	switch b.Format {
	case "tif", "tiff", "heic", "heif", "avif", "svg":
		return serveConvertedImage(w, r, f, info)
	}
	header, err := previewHeader(f)
	if err != nil {
		return false
	}
	kind := detectImage(header)
	if kind == "" {
		return false
	}
	limit := int64(32_000_000)
	if r.PathValue("action") == "cover" {
		limit = 12_000_000
		if info.Size() > 8<<20 {
			return false
		}
	}
	if info.Size() > 32<<20 || !fitsImage(io.NewSectionReader(f, 0, info.Size()), kind, limit) {
		return false
	}
	w.Header().Set("Content-Type", kind)
	offlineFile(w, r, filepath.Base(b.Path), f, info)
	return true
}

// Bound concurrent decoders when a gallery loads many thumbnails at once.
var imageConversions = make(chan struct{}, 2)

func serveConvertedImage(w http.ResponseWriter, r *http.Request, f *os.File, info os.FileInfo) bool {
	if info.Size() > 32<<20 {
		return false
	}
	select {
	case imageConversions <- struct{}{}:
		defer func() { <-imageConversions }()
	case <-r.Context().Done():
		return false
	}
	edge := 4096
	if r.PathValue("action") == "cover" {
		edge = 420
	}
	// Render only the first image, never expose active SVG content to the browser.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "vips", "thumbnail", "/proc/self/fd/3", ".webp[strip,Q=92]", strconv.Itoa(edge), "--size", "down")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = append(os.Environ(), "VIPS_CONCURRENCY=2")
	data, err := cmd.Output()
	if err != nil {
		logFailure(w, "vips_preview", err)
		return false
	}
	if detectImage(data) != "image/webp" || !fitsImage(bytes.NewReader(data), "image/webp", int64(edge*edge)) {
		return false
	}
	w.Header().Set("Content-Type", "image/webp")
	if offlineRequest(r) {
		offlineBytes(w, r, data)
	} else {
		http.ServeContent(w, r, "preview.webp", info.ModTime(), bytes.NewReader(data))
	}
	return true
}
