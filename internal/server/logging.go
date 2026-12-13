package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"syscall"
	"time"
)

// Only record classifications, never raw SQL, filesystem or identity-provider errors.
func errorKind(err error) string {
	var coded interface{ Code() int }
	var errno syscall.Errno
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return "timeout"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, errLibraryUnavailable):
		return "library_unavailable"
	case errors.Is(err, errLibraryNotFound):
		return "library_removed"
	case errors.Is(err, errLDAPServiceBind):
		return "ldap_service_bind_49"
	case errors.As(err, &coded):
		return fmt.Sprintf("sqlite_%d", coded.Code())
	case errors.As(err, &errno):
		return errno.Error()
	default:
		return fmt.Sprintf("%T", err)
	}
}

// Attach only server-defined fields to the single completion event.
func logFields(w http.ResponseWriter, attrs ...slog.Attr) {
	if response, ok := w.(*statusResponseWriter); ok {
		response.fields = append(response.fields, attrs...)
	}
}

func logFailure(w http.ResponseWriter, stage string, err error) {
	if response, ok := w.(*statusResponseWriter); ok {
		response.failure = true
	}
	logFields(w, slog.String("stage", stage))
	if err != nil {
		logFields(w, slog.String("cause", errorKind(err)))
	}
}

func (w *statusResponseWriter) logRequest(r *http.Request, operation, role string, bookID int64, wait, duration time.Duration) {
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	level := slog.LevelDebug
	canceled := errors.Is(r.Context().Err(), context.Canceled)
	streaming := operation == "/api/book/download" || operation == "/api/book/file" || operation == "/opds/download"
	switch {
	case canceled:
		w.fields = append(w.fields, slog.Bool("canceled", true))
	case status >= 500 || w.encodeFailed:
		level = slog.LevelError
	case w.writeErr != nil:
		level = slog.LevelWarn
	case status == 404 && (operation == "/api/book/cover" || operation == "/opds/cover") && !w.failure:
		// Missing optional artwork is normal.
	case status >= 400 || wait >= 250*time.Millisecond || !streaming && duration >= time.Second:
		level = slog.LevelWarn
	case operation == "/api/login" || operation == "/api/oidc/callback" || operation == "/api/logout" || operation == "/api/password":
		level = slog.LevelInfo
	case role == "admin" && (r.Method == "POST" || r.Method == "DELETE"):
		switch operation {
		case "/api/library", "/api/users", "/api/users/access", "/api/settings", "/api/ldap", "/api/oidc":
			level = slog.LevelInfo
		}
	}
	logger := slog.Default()
	if !logger.Enabled(r.Context(), level) {
		return
	}
	attrs := []slog.Attr{
		slog.String("request_id", w.Header().Get("X-Request-ID")), slog.String("method", r.Method),
		slog.String("operation", operation), slog.String("role", role), slog.Int("status", status),
		slog.Int64("response_bytes", w.bytes), slog.Duration("lock_wait", wait.Round(time.Microsecond)),
		slog.Duration("duration", duration.Round(time.Microsecond)),
	}
	if bookID > 0 {
		attrs = append(attrs, slog.Int64("book_id", bookID))
	}
	if w.writeErr != nil {
		attrs = append(attrs, slog.String("write_error", errorKind(w.writeErr)))
	}
	if name := w.Header().Get("X-Text-Encoding"); name != "" {
		attrs = append(attrs, slog.String("encoding", name))
	}
	logger.LogAttrs(r.Context(), level, "api", append(attrs, w.fields...)...)
}
