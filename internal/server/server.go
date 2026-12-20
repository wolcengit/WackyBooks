package server

// 本文件定义应用状态、共享响应工具、API 路由和服务启动逻辑。
import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wackybooks/internal/webui"
)

const appVersion = "0.0.29"

// Library 表示一项书库配置；内部 key 用于稳定识别其中的书籍文件。
type Library struct {
	ID              int64
	Name, Directory string
	Kind            string
	Formats         []string
	key             string
}

// Reading 保存读者最近一次打开位置和累计阅读时长。
type Reading struct {
	Position   int
	Opened     time.Time
	DurationMS int64
	Progress   *int
}

// ReaderData 是当前读者可见的收藏清单和阅读记录。
type ReaderData struct {
	Reading       map[int64]Reading
	Lists         map[string][]int64
	FavoriteDates map[string]map[int64]*time.Time
}

// Session 是保存在服务内存中的已认证会话。
type Session struct {
	device   string
	seen     time.Time
	Username string
	Admin    bool
	Source   string
	Expires  time.Time
	readerID string
}

// State 保存需要与 SQLite 配置表同步的应用设置。
type State struct {
	BooksPerPage int
	PageSizes    pageSizes
	Password     string
	Libraries    []Library
	LDAP         LDAPConfig
	OIDC         OIDCConfig
	Users        map[string]User
}

func (s State) pageSize() int {
	if s.BooksPerPage <= 0 {
		return defaultDisplaySettings().BooksPerPage
	}
	return s.BooksPerPage
}

// Server 汇总 API 处理所需的状态、存储连接、会话和扫描索引。
type Server struct {
	deviceCipher                 cipher.AEAD
	aiWorker                     aiWorker
	mu                           sync.Mutex
	scanMu                       sync.Mutex
	catalogMu                    sync.Mutex // 书库配置、书目修订和扫描发布，先于 writeMu 获取。
	writeMu                      sync.Mutex // 数据库写入者先获取此锁，再获取 mu。
	taskMu                       sync.Mutex
	state                        State
	db                           *sql.DB
	sessions                     map[string]Session
	oidcFlows                    map[string]oidcFlow
	handoffs                     map[string]mobileGrant
	playback                     map[string]playbackGrant
	books                        map[int64]Book
	home                         map[int64]*homeLibrary
	adminGroups                  map[string][]groupSummary
	directories                  map[int64][]string
	tasks                        []BackgroundTask
	taskRevision, completedScans uint64
	taskID                       int64
}

type BackgroundTask struct {
	ID                                              int64
	LibraryID                                       int64
	cancel                                          context.CancelFunc
	Type                                            string
	Library                                         string
	CurrentLibrary                                  string
	CurrentBook                                     string
	FileIndex                                       int
	FileTotal                                       int
	FilesCounted                                    bool
	RemovedBooks, RemovedDirectories, RemovedTracks int
	Status                                          string
	Error                                           string
	Created                                         time.Time
	Started                                         *time.Time
	Finished                                        *time.Time
}

func token() string     { return hex.EncodeToString(randBytes()) }
func randBytes() []byte { b := make([]byte, 32); rand.Read(b); return b }
func passwordHash(password, salt string) string {
	key := pbkdf(password, salt)
	return salt + ":" + hex.EncodeToString(key)
}
func pbkdf(password, salt string) []byte {
	key, err := pbkdf2Key(password, []byte(salt))
	if err != nil {
		panic(err)
	}
	return key
}
func checkPassword(password, stored string) bool {
	salt, _, ok := strings.Cut(stored, ":")
	return ok && subtle.ConstantTimeCompare([]byte(stored), []byte(passwordHash(password, salt))) == 1
}

// update 先在副本上应用设置，再提交数据库事务，避免失败时污染内存状态。
func (s *Server) update(w http.ResponseWriter, change func(*State) error) bool {
	next := s.state
	next.Libraries = slices.Clone(next.Libraries)
	next.Users = maps.Clone(next.Users)
	for id, user := range next.Users {
		user.LibraryIDs = slices.Clone(user.LibraryIDs)
		next.Users[id] = user
	}
	if err := change(&next); err != nil {
		fail(w, 400, err.Error())
		return false
	}
	tx, err := s.db.Begin()
	if err == nil {
		defer tx.Rollback()
		err = writeSettings(tx, next)
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		storageError(w, err)
		return false
	}
	s.state = next
	return true
}

func storageError(w http.ResponseWriter, err error) {
	logFailure(w, "storage", err)
	fail(w, 500, "无法读取或保存数据")
}

func reply(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(data); err != nil {
		if response, ok := w.(*statusResponseWriter); ok && response.writeErr == nil {
			response.encodeFailed = true
			logFailure(w, "encode_response", err)
		}
	}
}
func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(dst); err != nil {
		fail(w, 400, "请求数据无效")
		return false
	}
	return true
}
func cookie(w http.ResponseWriter, r *http.Request, value string, age int, secure bool) {
	http.SetCookie(w, &http.Cookie{Name: "wacky_session", Value: value, Path: "/", HttpOnly: true, Secure: r.TLS != nil || secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

var requestSequence atomic.Uint64

type statusResponseWriter struct {
	http.ResponseWriter
	status       int
	bytes        int64
	fields       []slog.Attr
	writeErr     error
	encodeFailed bool
	failure      bool
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	if status >= 200 || status == http.StatusSwitchingProtocols {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(data)
	if err != nil && w.writeErr == nil {
		w.writeErr = err
	}
	w.bytes += int64(n)
	return n, err
}

// api 统一执行来源校验、会话认证、管理员权限检查和接口分发。
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	requestID := strconv.FormatUint(requestSequence.Add(1), 10)
	role := "anonymous"
	operation := "unmatched"
	var lockWait time.Duration
	response := &statusResponseWriter{ResponseWriter: w}
	w = response
	w.Header().Set("X-Request-ID", requestID)
	switch r.URL.Path {
	case "/api/ai/config", "/api/ai/test", "/api/ai/jobs", "/api/ai/review", "/api/ai/aliases", "/api/ai/history":
		operation = r.URL.Path
	case "/api/devices", "/api/offline/item", "/api/annotations", "/api/annotations/export", "/api/offline/time", "/api/android/apk", "/api/progress", "/api/session", "/api/login", "/api/logout", "/api/password", "/api/opds/keys", "/api/opds/keys/copy",
		"/api/oidc/login", "/api/oidc/callback", "/api/oidc", "/api/oidc/test",
		"/api/ldap", "/api/ldap/test", "/api/users", "/api/users/access",
		"/api/library", "/api/library/scan", "/api/library/check", "/api/library/groups", "/api/directories", "/api/scan/status",
		"/api/catalog", "/api/search", "/api/tasks", "/api/list", "/api/tags", "/api/reading", "/api/settings",
		"/api/audio", "/api/audio/file", "/api/audio/cover", "/api/audio/progress":
		operation = r.URL.Path
	default:
		if strings.HasPrefix(r.URL.Path, "/api/book/") {
			operation = "/api/book/"
			switch action := r.PathValue("action"); action {
			case "file", "download", "cover", "video", "subtitle", "manifest", "chapters", "chapter", "resource":
				operation += action
			}
		}
	}
	bookID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	defer func() {
		response.logRequest(r, operation, role, bookID, lockWait, time.Since(started))
	}()
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(w, 403, "请求来源无效")
		return
	}
	waitStarted := time.Now()
	switch r.Method + " " + r.URL.Path {
	case "POST /api/ai/review", "POST /api/ai/history", "POST /api/library", "DELETE /api/library",
		"POST /api/library/groups", "DELETE /api/library/groups":
		s.catalogMu.Lock()
		defer s.catalogMu.Unlock()
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /api/ai/review", "POST /api/ai/history", "DELETE /api/ai/history", "DELETE /api/ai/aliases":
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	case "POST /api/offline/item", "POST /api/annotations", "POST /api/offline/time", "POST /api/login", "GET /api/oidc/callback",
		"POST /api/password", "POST /api/opds/keys", "POST /api/opds/keys/copy", "DELETE /api/opds/keys", "POST /api/ldap", "POST /api/oidc",
		"POST /api/users", "POST /api/users/access", "POST /api/settings",
		"POST /api/library", "DELETE /api/library", "POST /api/library/groups", "DELETE /api/library/groups",
		"POST /api/list", "POST /api/tags", "POST /api/reading", "POST /api/audio/progress":
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	s.mu.Lock()
	lockWait = time.Since(waitStarted)
	defer s.mu.Unlock()
	c, _ := r.Cookie("wacky_session")
	var session Session
	if c != nil {
		session = s.sessions[c.Value]
	}
	if c == nil && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		session = s.playbackSession(r)
	}
	authenticated := time.Now().Before(session.Expires)
	if authenticated {
		if c != nil {
			if session.device == "" || strings.Contains(r.UserAgent(), "; wv") {
				session.device = deviceLabel(r.UserAgent())
			}
			session.seen = time.Now()
			s.sessions[c.Value] = session
		}
		role = "reader"
		if session.Admin {
			role = "admin"
		}
	}
	if r.Method == "GET" && r.URL.Path == "/api/session" {
		info := map[string]any{"authenticated": authenticated, "setup": s.state.Password == "",
			"ldapEnabled": s.state.LDAP.Enabled, "oidcEnabled": s.state.OIDC.Enabled, "mobileOIDC": true,
			"username": session.Username, "source": session.Source, "admin": authenticated && session.Admin}
		if authenticated {
			info["version"] = appVersion
			info["readerExtras"] = true
			info["annotationLibrary"] = true
			info["annotationExport"] = true
			info["offlineSync"] = 2
			info["offlineLists"] = true
			info["offlineOffice"] = officePreviewCommand() != ""
			if webui.AndroidAPK != "" {
				info["androidAPK"] = webui.AndroidAPK
				info["androidUpdate"] = webui.AndroidUpdate()
			}
			info["readerKey"] = progressKey(session)
			if os.Getenv("WACKY_PROGRESS_SYNC") != "0" {
				info["progressProtocol"] = 1
				info["nativeAudio"] = os.Getenv("WACKY_NATIVE_AUDIO") != "0"
				info["audioQueueSnapshot"] = true
			}
		}
		reply(w, info)
		return
	}
	if r.URL.Path == "/api/oidc/redeem" && r.Method == "POST" {
		s.redeemMobileLogin(w, r)
		return
	}
	if r.URL.Path == "/api/oidc/login" && r.Method == http.MethodGet {
		s.oidcLogin(w, r)
		return
	}
	if r.URL.Path == "/api/oidc/callback" && r.Method == http.MethodGet {
		s.oidcCallback(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/login" {
		s.login(w, r)
		return
	}
	if !authenticated {
		fail(w, 401, "请先登录")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/ai/") {
		if !session.Admin {
			fail(w, 403, "此操作需要管理员权限")
			return
		}
		s.governance(w, r, session.Username)
		return
	}
	switch r.URL.Path {
	case "/api/library", "/api/library/scan", "/api/library/check", "/api/library/groups", "/api/directories", "/api/tasks", "/api/ldap", "/api/ldap/test", "/api/oidc", "/api/oidc/test", "/api/users", "/api/users/access", "/api/settings":
		if !session.Admin {
			fail(w, 403, "此操作需要管理员权限")
			return
		}
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/opds/keys", "POST /api/opds/keys", "DELETE /api/opds/keys":
		s.opdsKeys(w, r, session)
	case "POST /api/opds/keys/copy":
		s.copyDeviceKey(w, r, session)
	case "POST /api/audio/ticket":
		if c == nil || os.Getenv("WACKY_NATIVE_AUDIO") == "0" {
			fail(w, 403, "原生播放未启用")
			return
		}
		s.issuePlayback(w, c.Value)
	case "POST /api/logout":
		delete(s.sessions, c.Value)
		cookie(w, r, "", -1, false)
		reply(w, true)
	case "GET /api/ldap", "POST /api/ldap", "POST /api/ldap/test":
		s.ldapSettings(w, r)
	case "GET /api/oidc", "POST /api/oidc", "POST /api/oidc/test":
		s.oidcSettings(w, r)
	case "GET /api/directories":
		browseDirectories(w, r)
	case "GET /api/users", "POST /api/users", "POST /api/users/access":
		s.userManagement(w, r)
	case "POST /api/password":
		if session.Source == "ldap" {
			fail(w, 403, "请在 LDAP 目录中管理账户密码")
			return
		}
		if session.Source == "oidc" {
			fail(w, 403, "请在单点登录服务中管理账户密码")
			return
		}
		var in struct{ Current, Password string }
		if !decode(w, r, &in) {
			return
		}
		credential := s.state.Password
		builtin := session.Admin && session.readerID == ""
		if !builtin {
			user := s.state.Users[session.readerID]
			if user.Source != "local" {
				fail(w, 403, "请在 LDAP 目录中管理账户密码")
				return
			}
			credential = user.PasswordHash
		}
		if len(in.Current) > 72 || !checkPassword(in.Current, credential) {
			fail(w, 400, "当前密码错误")
			return
		}
		if len(in.Password) < 8 || len(in.Password) > 72 {
			fail(w, 400, "新密码需要 8 至 72 字节")
			return
		}
		if s.update(w, func(next *State) error {
			hash := passwordHash(in.Password, token())
			if builtin {
				next.Password = hash
			} else {
				user := next.Users[session.readerID]
				user.PasswordHash = hash
				next.Users[session.readerID] = user
			}
			return nil
		}) {
			for id, other := range s.sessions {
				if id != c.Value && other.Admin == session.Admin && other.readerID == session.readerID {
					delete(s.sessions, id)
				}
			}
			reply(w, true)
		}
	case "GET /api/audio", "GET /api/audio/file", "HEAD /api/audio/file", "GET /api/audio/cover", "HEAD /api/audio/cover":
		s.mu.Unlock()
		defer s.mu.Lock()
		s.audio(w, r, session)
	case "GET /api/devices", "POST /api/devices":
		if c == nil {
			fail(w, 403, "请重新登录")
			return
		}
		s.devices(w, r, session, c.Value)
	case "GET /api/offline/item", "POST /api/offline/item":
		s.offlineItem(w, r, session)
	case "GET /api/annotations", "POST /api/annotations":
		s.annotations(w, r, session)
	case "GET /api/annotations/export":
		s.mu.Unlock()
		defer s.mu.Lock()
		s.exportAnnotations(w, r, session)
	case "POST /api/offline/time":
		s.offlineTime(w, r, session)
	case "GET /api/android/apk", "HEAD /api/android/apk":
		s.mu.Unlock()
		defer s.mu.Lock()
		webui.ServeAndroidAPK(w, r)
	case "GET /api/progress":
		s.readProgress(w, r, session)
	case "GET /api/catalog":
		s.catalog(w, r, session)
	case "GET /api/scan/status":
		if session.Admin && r.URL.Query().Has("libraries") {
			reply(w, s.activeScans())
		} else {
			reply(w, s.scanInProgress())
		}
	case "GET /api/search":
		if r.Context().Err() != nil {
			return
		}
		s.searchBooks(w, r, session)
	case "POST /api/library", "DELETE /api/library":
		s.library(w, r)
	case "POST /api/library/scan":
		s.queueLibraryTask(w, r, "重扫书库")
	case "POST /api/library/check":
		s.queueLibraryTask(w, r, availabilityTask)
	case "GET /api/library/groups":
		s.libraryGroups(w, r, session)
	case "POST /api/library/groups", "DELETE /api/library/groups":
		s.renameGroup(w, r, session.Username)
	case "GET /api/tasks":
		s.backgroundTasks(w, r)
	case "POST /api/tasks":
		s.cancelScan(w, r)
	case "GET /api/settings", "POST /api/settings":
		s.systemSettings(w, r)
	case "POST /api/tags":
		s.changeTag(w, r, session)
	case "POST /api/list":
		s.changeList(w, r, session)
	case "POST /api/reading", "POST /api/audio/progress":
		if r.URL.Query().Has("sync") {
			s.writeProgress(w, r, session)
		} else if r.URL.Path == "/api/reading" {
			s.saveReading(w, r, session)
		} else {
			s.audio(w, r, session)
		}
	default:
		if (r.Method == "GET" || r.Method == "HEAD") && strings.HasPrefix(r.URL.Path, "/api/book/") {
			id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
			book, ok := s.accessibleBook(session, id)
			if !ok {
				fail(w, 404, "书籍不存在")
				return
			}
			s.mu.Unlock()
			defer s.mu.Lock()
			logFields(w, slog.Int64("library_id", book.Library), slog.String("format", book.Format))
			serveBook(w, r, book)
			return
		}
		fail(w, 404, "接口不存在")
	}
}

func logStartupStage(stage string, started time.Time, fields ...any) {
	args := []any{"stage", stage, "duration", time.Since(started).Round(time.Millisecond)}
	slog.Info("startup_stage", append(args, fields...)...)
}

// Run initializes storage and serves the API and embedded frontend.
func Run(addr, dir string) error {
	started := time.Now()
	slog.Info("startup_begin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create_data_dir: %s", errorKind(err))
	}
	db, err := openStorage(dir)
	if err != nil {
		return fmt.Errorf("open_storage: %s", errorKind(err))
	}
	defer db.Close()
	logStartupStage("open_storage", started)

	stage := time.Now()
	state, err := loadSettings(db)
	if err != nil {
		return fmt.Errorf("load_settings: %s", errorKind(err))
	}
	logStartupStage("load_settings", stage)
	deviceCipher, err := loadDeviceCipher(dir)
	if err != nil {
		return fmt.Errorf("load_device_cipher: %s", errorKind(err))
	}
	s := &Server{db: db, deviceCipher: deviceCipher, state: state, sessions: map[string]Session{}, oidcFlows: map[string]oidcFlow{}}
	if err := s.restoreBookIndex(); err != nil {
		return fmt.Errorf("restore_index: %s", errorKind(err))
	}
	stage = time.Now()
	if err := s.startAI(); err != nil {
		return fmt.Errorf("restore_ai: %s", errorKind(err))
	}
	logStartupStage("restore_ai", stage)

	mux := http.NewServeMux()
	s.registerOPDS(mux)
	s.registerMCP(mux)
	mux.HandleFunc("/api/book/{id}/{action}", s.api)
	mux.HandleFunc("/api/", s.api)
	mux.Handle("/", webui.Handler())

	slog.Info("startup", "addr", addr, "libraries", len(state.Libraries), "indexed_books", len(s.books), "duration", time.Since(started).Round(time.Millisecond))
	httpServer := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return httpServer.ListenAndServe()
}

func bookKey(library, path string) string {
	sum := sha256.Sum256([]byte(library + "\x00" + path))
	return hex.EncodeToString(sum[:16])
}
