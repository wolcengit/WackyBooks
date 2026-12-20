package server

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	uni "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

var txtEncodings = map[string]encoding.Encoding{
	"UTF-8": uni.UTF8, "UTF-16LE": uni.UTF16(uni.LittleEndian, uni.IgnoreBOM), "UTF-16BE": uni.UTF16(uni.BigEndian, uni.IgnoreBOM),
	"GB18030": simplifiedchinese.GB18030, "Big5": traditionalchinese.Big5,
}

// Both Chinese code pages can decode the same bytes. Prefer common prose
// and punctuation over rare characters, invalid sequences and controls.
func txtScore(sample []byte, name string) int {
	out, _, _ := transform.Bytes(txtEncodings[name].NewDecoder(), sample)
	score := 0
	for _, r := range string(out) {
		switch {
		case r == utf8.RuneError || unicode.IsControl(r) && !unicode.IsSpace(r):
			score -= 12
		case r < 128:
			continue
		case strings.ContainsRune("的一是在不了有和人这這中大为為上个個国國我以要他時时来來用们們生到作地于於出就分对對成会會可主發发年動动同工也能下過过子說说自而十后後多天那你她他好心看得都里裡去無无道将將又想小明日月山水风風开開见見着著还還书書读讀阅閱讀学學文简簡体體繁汉漢字测測试試编码編碼章第回一二三四五六七八九，。！？、：「」《》世界台湾臺灣龙龍爱愛", r):
			score += 5
		case unicode.Is(unicode.Han, r):
			score++
		default:
			score--
		}
	}
	return score
}

func detectTXT(sample []byte, requested string, partial bool) (string, int64) {
	for _, bom := range []struct{ name, mark string }{{"UTF-8", "\xef\xbb\xbf"}, {"UTF-16LE", "\xff\xfe"}, {"UTF-16BE", "\xfe\xff"}} {
		if bytes.HasPrefix(sample, []byte(bom.mark)) && (txtEncodings[requested] == nil || requested == bom.name) {
			return bom.name, int64(len(bom.mark))
		}
	}
	if txtEncodings[requested] != nil {
		return requested, 0
	}
	var zeros [2]int
	for i, b := range sample {
		if b == 0 {
			zeros[i%2]++
		}
	}
	for i, n := range zeros {
		if n > len(sample)/10 && n > 4*zeros[1-i] {
			return []string{"UTF-16BE", "UTF-16LE"}[i], 0
		}
	}
	// BOM-less Chinese UTF-16 may contain no zero bytes at all. Require
	// strong evidence before treating otherwise valid bytes as UTF-16.
	if len(sample) >= 6 && len(sample)%2 == 0 && (!utf8.Valid(sample) || bytes.IndexFunc(sample, func(r rune) bool { return r < 32 && !unicode.IsSpace(r) }) >= 0) {
		le, be := txtScore(sample, "UTF-16LE"), txtScore(sample, "UTF-16BE")
		if max(le, be) > len(sample) && max(le, be) > max(txtScore(sample, "Big5"), txtScore(sample, "GB18030")) {
			if le > be {
				return "UTF-16LE", 0
			}
			return "UTF-16BE", 0
		}
	}
	rest := sample
	for len(rest) > 0 {
		if partial && !utf8.FullRune(rest) {
			break
		}
		if r, n := utf8.DecodeRune(rest); r == utf8.RuneError && n == 1 {
			if txtScore(sample, "Big5") > txtScore(sample, "GB18030") {
				return "Big5", 0
			}
			return "GB18030", 0
		} else {
			rest = rest[n:]
		}
	}
	return "UTF-8", 0
}

// Locate a known character boundary before the page. Newlines and spaces
// cannot be trail bytes in either legacy encoding.
func txtBoundary(f *os.File, offset, size int64, name string) (int64, error) {
	if offset == 0 || offset >= size {
		return min(offset, size), nil
	}
	if name == "UTF-8" {
		return textBoundary(f, offset, size), nil
	}
	if strings.HasPrefix(name, "UTF-16") {
		var buf [2]byte
		if _, err := f.ReadAt(buf[:], offset-2); err != nil {
			return 0, err
		}
		var order binary.ByteOrder = binary.LittleEndian
		if name == "UTF-16BE" {
			order = binary.BigEndian
		}
		if order.Uint16(buf[:])&0xfc00 == 0xd800 {
			return min(size, offset+2), nil
		}
		return offset, nil
	}
	var block [4096]byte
	start := offset
	for start > 0 {
		n := min(start, int64(len(block)))
		start -= n
		if _, err := f.ReadAt(block[:n], start); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexAny(block[:n], " \r\n\t"); i >= 0 {
			start += int64(i + 1)
			break
		}
	}
	// Transform consumes only complete characters when atEOF is false.
	decoder := txtEncodings[name].NewDecoder()
	var dst [16384]byte
	for start < offset {
		src := block[:min(offset-start, int64(len(block)))]
		if _, err := f.ReadAt(src, start); err != nil {
			return 0, err
		}
		_, used, err := decoder.Transform(dst[:], src, false)
		if err != nil && err != transform.ErrShortSrc {
			return 0, err
		}
		start += int64(used)
		if used == 0 {
			break
		}
	}
	return start, nil
}

func serveTXT(w http.ResponseWriter, r *http.Request, f *os.File, size int64) error {
	sample := make([]byte, min(size, 32768))
	if _, err := f.ReadAt(sample, 0); err != nil {
		return err
	}
	params := r.URL.Query()
	name, start := detectTXT(sample, params.Get("encoding"), size > int64(len(sample)))
	end := size
	if size > 2<<20 {
		pages := (size-1)/textBlock + 1
		page, _ := strconv.ParseInt(params.Get("page"), 10, 64)
		page = max(0, min(page, pages-1))
		var err error
		if page > 0 {
			start, err = txtBoundary(f, page*textBlock, size, name)
			if err != nil {
				return err
			}
		}
		end, err = txtBoundary(f, (page+1)*textBlock, size, name)
		if err != nil {
			return err
		}
		w.Header().Set("X-Text-Pages", strconv.FormatInt(pages, 10))
		w.Header().Set("X-Text-Page", strconv.FormatInt(page, 10))
	}
	data, err := io.ReadAll(transform.NewReader(io.NewSectionReader(f, start, end-start), txtEncodings[name].NewDecoder()))
	if err != nil {
		return err
	}
	w.Header().Set("X-Text-Encoding", name)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	offlineBytes(w, r, data)
	return nil
}
