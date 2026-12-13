package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func captureLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var b bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, &slog.HandlerOptions{Level: level})))
	return &b
}

func TestRequestLogLevels(t *testing.T) {
	b := captureLogs(t, slog.LevelInfo)
	for _, tc := range []struct {
		op             string
		status         int
		wait, duration time.Duration
		level          string
	}{
		{"/api/tasks", 200, 0, 0, ""}, {"/api/book/cover", 404, 0, 0, ""}, {"/api/book/file", 206, 0, time.Minute, ""},
		{"/api/catalog", 200, 0, time.Second, "WARN"}, {"/api/catalog", 200, 250 * time.Millisecond, time.Second / 2, "WARN"},
		{"/api/login", 200, 0, 0, "INFO"}, {"/api/login", 401, 0, 0, "WARN"}, {"/api/catalog", 500, 0, 0, "ERROR"},
	} {
		b.Reset()
		w := &statusResponseWriter{ResponseWriter: httptest.NewRecorder(), status: tc.status}
		w.logRequest(httptest.NewRequest("GET", tc.op, nil), tc.op, "reader", 0, tc.wait, tc.duration)
		if tc.level == "" && b.Len() != 0 || tc.level != "" && !strings.Contains(b.String(), "level="+tc.level) {
			t.Errorf("%s: expected %q got %q", tc.op, tc.level, b.String())
		}
	}
}

func TestRequestLogPrivacy(t *testing.T) {
	b := captureLogs(t, slog.LevelDebug)
	s := Server{sessions: map[string]Session{"private-cookie": {Admin: true, Expires: time.Now().Add(time.Minute)}}}
	r := httptest.NewRequest("GET", "/api/catalog?view=meta&q=private-search&name=private-book", nil)
	r.AddCookie(&http.Cookie{Name: "wacky_session", Value: "private-cookie"})
	rec := httptest.NewRecorder()
	s.api(rec, r)
	id := rec.Header().Get("X-Request-ID")
	if id == "" || !strings.Contains(b.String(), "request_id="+id) || !strings.Contains(b.String(), "view=meta") {
		t.Fatal(b.String())
	}
	w := &statusResponseWriter{ResponseWriter: httptest.NewRecorder()}
	storageError(w, errors.New("private-path"))
	w.logRequest(r, "/api/catalog", "admin", 0, 0, 0)
	if strings.Contains(b.String(), "private-") || !strings.Contains(b.String(), "stage=storage") || strings.Count(b.String(), "level=ERROR") != 1 {
		t.Fatal(b.String())
	}
	b.Reset()
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w.logRequest(r.WithContext(ctx), "/api/search", "admin", 0, 0, time.Second)
	if !strings.Contains(b.String(), "canceled=true") || !strings.Contains(b.String(), "level=DEBUG") {
		t.Fatal(b.String())
	}
}
