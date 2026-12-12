package server

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTXTEncoding(t *testing.T) {
	for _, tc := range []struct{ name, bom, text string }{
		{"UTF-16LE", "", "这是中文简体测试"}, {"UTF-16BE", "", "這是繁體中文測試"},
		{"UTF-8", "", "简体與繁體"}, {"UTF-8", "\xef\xbb\xbf", "你好"},
		{"GB18030", "", "第一章 这是一本简体中文小说，世界你好。"},
		{"Big5", "", "第一章 這是一本繁體中文小說，世界你好。"},
		{"UTF-16LE", "\xff\xfe", "中文繁體"}, {"UTF-16BE", "\xfe\xff", "简体中文"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := txtEncodings[tc.name].NewEncoder().String(tc.text)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.CreateTemp(t.TempDir(), "book")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			n, err := f.WriteString(tc.bom + raw)
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			if err := serveTXT(w, httptest.NewRequest("GET", "/file", nil), f, int64(n)); err != nil || w.Body.String() != tc.text || w.Header().Get("X-Text-Encoding") != tc.name {
				t.Fatal(err, w.Header(), w.Body)
			}
		})
	}
}

func TestTXTBoundary(t *testing.T) {
	for name, codec := range txtEncodings {
		text := "漢"
		if strings.HasPrefix(name, "UTF-16") || name == "GB18030" {
			text = "𠀀"
		}
		raw, err := codec.NewEncoder().String(text)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(t.TempDir(), "book")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(raw + raw); err != nil {
			t.Fatal(err)
		}
		offset := int64(len(raw) / 2)
		pos, err := txtBoundary(f, offset, int64(2*len(raw)), name)
		if err != nil || pos != 0 && pos != int64(len(raw)) {
			t.Fatal(name, pos, err)
		}
	}
}

func TestTXTPageJoin(t *testing.T) {
	for _, name := range []string{"GB18030", "Big5", "UTF-16LE", "UTF-16BE", "UTF-8"} {
		codec := txtEncodings[name]
		text := "漢字"
		if strings.HasPrefix(name, "UTF-16") || name == "GB18030" {
			text = "𠀀漢字"
		}
		prefix := strings.Repeat("a", textBlock-1)
		if strings.HasPrefix(name, "UTF-16") {
			prefix = prefix[:textBlock/2-1]
		}
		raw, err := codec.NewEncoder().String(prefix + text)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(t.TempDir(), "pages")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(raw); err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(3 << 20); err != nil {
			t.Fatal(err)
		}
		var joined strings.Builder
		for _, page := range []string{"0", "1"} {
			w := httptest.NewRecorder()
			if err = serveTXT(w, httptest.NewRequest("GET", "/file?encoding="+name+"&page="+page, nil), f, 3<<20); err != nil {
				t.Fatal(err)
			}
			joined.Write(w.Body.Bytes())
		}
		if strings.TrimRight(joined.String(), "\x00") != prefix+text {
			t.Fatal(name, "page join mismatch")
		}
	}
}
