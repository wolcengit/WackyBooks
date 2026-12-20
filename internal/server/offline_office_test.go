package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func officeTestHelper(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "office-helper")
	if err := os.WriteFile(file, []byte("#!/bin/sh\nset -eu\n"+body), 0700); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestOfficePDFContract(t *testing.T) {
	dir := t.TempDir()
	book := Book{Path: "paper.doc", Format: "doc", root: dir}
	if err := os.WriteFile(filepath.Join(dir, book.Path), []byte("office fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/book/1/file?office=pdf&offline=1", nil)
	t.Setenv("WACKY_OFFICE_CONVERTER", "")
	missing := httptest.NewRecorder()
	serveOfflineOffice(missing, req, book)
	if missing.Code != http.StatusServiceUnavailable {
		t.Fatal(missing.Code)
	}
	t.Setenv("WACKY_OFFICE_CONVERTER", officeTestHelper(t, `
[ "$2" = doc ]
[ "$(cat "$1/source.doc")" = 'office fixture' ]
[ -f "$1/profile/user/registrymodifications.xcu" ]
printf '%%PDF-1.7 fixture' > "$1/source.pdf"
`))
	first := httptest.NewRecorder()
	serveOfflineOffice(first, req, book)
	if first.Code != http.StatusAccepted {
		t.Fatal(first.Code, first.Body)
	}
	var whole *httptest.ResponseRecorder
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		whole = httptest.NewRecorder()
		serveOfflineOffice(whole, req, book)
		if whole.Code != http.StatusAccepted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if whole == nil || whole.Code != http.StatusOK || whole.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal(whole)
	}
	part := httptest.NewRecorder()
	req.Header.Set("Range", "bytes=0-4")
	req.Header.Set("If-Range", whole.Header().Get("ETag"))
	serveOfflineOffice(part, req, book)
	if part.Code != http.StatusPartialContent || part.Body.String() != "%PDF-" {
		t.Fatal(part.Code, part.Body)
	}
}

func TestOfficePDFRejectsWrongOutput(t *testing.T) {
	for _, script := range []string{
		"printf not-a-document > \"$1/source.pdf\"\n",
		"ln -s source.doc \"$1/source.pdf\"\n",
		"exit 9\n",
	} {
		var out bytes.Buffer
		if err := generateOfficePDF(context.Background(), &out, strings.NewReader("office fixture"), "doc", officeTestHelper(t, script)); err == nil || out.Len() != 0 {
			t.Fatal(script, err)
		}
	}
}

func TestOfficePDFWithLibreOffice(t *testing.T) {
	helper := os.Getenv("WACKY_TEST_OFFICE_HELPER")
	if helper == "" {
		t.Skip("set WACKY_TEST_OFFICE_HELPER for the isolated LibreOffice integration test")
	}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := generateOfficePDF(ctx, &out, strings.NewReader(`{\rtf1\ansi WackyBooks Office fixture}`), "rtf", helper); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-")) || !bytes.Contains(out.Bytes(), []byte("/Type/Page")) {
		t.Fatal("missing PDF page")
	}
}
