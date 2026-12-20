package server

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAudioMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TABLE audio_playback; DROP TABLE audio_tracks; DROP TABLE audio_covers; ALTER TABLE libraries DROP COLUMN kind;
 INSERT INTO libraries(public_key,name,directory,formats,sequence) VALUES('old','原库','/old','txt,pdf',1),('all','全部','/all','',2); PRAGMA user_version=11;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	if state.Libraries[0].Kind != "mixed" || !slices.Equal(state.Libraries[0].Formats, []string{"pdf", "txt"}) || slices.Contains(state.Libraries[1].Formats, "mp3") {
		t.Fatal(state.Libraries)
	}
	var v int
	if err = db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != 23 {
		t.Fatal(v, err)
	}
}

func TestAudioLibrary(t *testing.T) {
	dir := t.TempDir()
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,formats,sequence) VALUES(1,'mixed','混合',?,'txt,json,mp3,png,m4b',0)`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO readers(id,public_key) VALUES(1,'reader');INSERT INTO users(id,username,source,password_hash,disabled) VALUES(1,'reader','local','',0);INSERT INTO grants(reader_id,library_id) VALUES(1,1);`); err != nil {
		t.Fatal(err)
	}
	state, err := loadSettings(db)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour)
	s := &Server{db: db, state: state, sessions: map[string]Session{"admin": {Admin: true, Expires: expiry}, "reader": {readerID: "reader", Expires: expiry}, "other": {readerID: "other", Expires: expiry}}}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() {
		t.Helper()
		if err := s.scanScope(1, &scanStats{logger: slog.Default()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	write("三体.txt", "text")
	write("三体.MP3", "ID3")
	write("三体.MP3.json", `{"Artist":"测试","Album":"天文","Genre":"科幻"}`)
	write("长篇.m4b", "broken")
	if err := os.Truncate(filepath.Join(dir, "三体.MP3"), 1<<30); err != nil {
		t.Fatal(err)
	}
	cover, err := os.Create(filepath.Join(dir, "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(cover, image.NewRGBA(image.Rect(0, 0, 40, 40))); err != nil {
		t.Fatal(err)
	}
	cover.Close()
	scan()
	if len(s.books) != 1 {
		t.Fatalf("audio or sidecars leaked into books: %+v", s.books)
	}
	call := func(user, action, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/audio"+action, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "wacky_session", Value: user})
		if strings.HasPrefix(action, "/file") {
			req.Header.Set("Range", "bytes=1073741814-1073741823")
		}
		w := httptest.NewRecorder()
		s.api(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d: %s", action, w.Code, w.Body)
		}
		return w
	}
	list := func(user, query string) []audioItem {
		t.Helper()
		var result struct{ Items []audioItem }
		if err := json.Unmarshal(call(user, "?"+query, "", 200).Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Items
	}
	call("reader", "?kind=audiobook&view=tracks", "", 400)
	call("reader", "?kind=audiobook&view=collections&ids=1", "", 400)
	call("reader", "?kind=music&view=tracks&format=m4b", "", 400)
	tracks := "kind=music&view=tracks"
	items := list("reader", tracks)
	if len(items) != 1 || items[0].Artist != "测试" || items[0].Title != "三体" || !items[0].Cover || len(list("other", tracks)) != 0 {
		t.Fatal(items)
	}
	id := strconv.FormatInt(items[0].ID, 10)
	var snapshot struct {
		IDs   []int64
		Index int
	}
	if err = json.Unmarshal(call("reader", "?"+tracks+"&snapshot=1&locate="+id, "", 200).Body.Bytes(), &snapshot); err != nil ||
		!slices.Equal(snapshot.IDs, []int64{items[0].ID}) || snapshot.Index != 0 {
		t.Fatal(err, snapshot)
	}
	var slots struct{ Items []*audioItem }
	if err = json.Unmarshal(call("reader", "?"+tracks+"&ids=999999,"+id, "", 200).Body.Bytes(), &slots); err != nil ||
		len(slots.Items) != 2 || slots.Items[0] != nil || slots.Items[1] == nil || slots.Items[1].ID != items[0].ID {
		t.Fatal(err, slots)
	}
	if got := call("other", "?"+tracks+"&ids="+id, "", 200).Body.String(); !strings.Contains(got, `"items":[null]`) {
		t.Fatal(got)
	}
	call("other", "?"+tracks+"&snapshot=1", "", 404)
	call("reader", "?"+tracks+"&ids=0", "", 400)

	for _, view := range []string{"album", "genre", "artist", "folder"} {
		if !strings.Contains(call("reader", "?kind=music&view="+view, "", 200).Body.String(), `"Count":1`) {
			t.Fatal(view)
		}
	}
	call("", "/file?id="+id, "", 401)
	call("other", "/file?id="+id, "", 404)
	call("other", "/file?id="+id+"&info=1", "", 404)
	call("other", "/file?id="+id+"&compat=mp3&start=0", "", 404)
	for _, query := range []string{"compat=wav&start=0", "compat=mp3&start=-1", "compat=flac&start=NaN", "compat=mp3&start=Inf"} {
		call("reader", "/file?id="+id+"&"+query, "", 400)
	}
	call("reader", "?"+tracks+"&format=mp4", "", 400)
	if len(list("reader", tracks+"&format=mp3")) != 1 || len(list("reader", tracks+"&format=wv")) != 0 {
		t.Fatal("format filter")
	}
	download := call("reader", "/file?id="+id+"&download&compat=flac&start=0", "", 206)
	if download.Body.Len() != 10 || !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(download.Header())
	}
	call("other", "/cover?id="+id, "", 404)
	w := call("reader", "/file?id="+id, "", 206)
	if w.Body.Len() != 10 || w.Header().Get("Content-Type") != "audio/mpeg" || w.Header().Get("Content-Range") != "bytes 1073741814-1073741823/1073741824" {
		t.Fatal(w.Header(), w.Body.Len())
	}
	if got := call("reader", "/cover?id="+id, "", 200).Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatal(got)
	}
	progress := "/progress?id=" + id
	body := `{"Position":23.5,"Duration":90}`
	call("other", progress, body, 404)
	call("reader", progress, `{"Position":91,"Duration":90}`, 400)
	call("reader", progress, body, 200)
	if len(list("admin", "kind=music&view=recent")) != 0 || len(list("reader", "kind=music&view=recent")) != 1 {
		t.Fatal("progress not isolated")
	}
	if _, err := db.Exec(`CREATE TRIGGER prevent_updates BEFORE UPDATE ON audio_tracks BEGIN SELECT RAISE(ABORT,'unexpected update');END;`); err != nil {
		t.Fatal(err)
	}
	scan()
	if _, err := db.Exec("DROP TRIGGER prevent_updates"); err != nil {
		t.Fatal(err)
	}
	write("三体.MP3.json", `{"Title":"更新标题","Artist":"新歌手"}`)
	scan()
	items = list("reader", tracks+"&q=更新")
	if len(items) != 1 || items[0].Position != 23.5 || items[0].Title != "更新标题" {
		t.Fatal(items)
	}
	if err := os.Remove(filepath.Join(dir, "三体.MP3")); err != nil {
		t.Fatal(err)
	}
	scan()
	call("reader", "/file?id="+id, "", 404)
	for i := 1; i <= 56; i++ {
		write(fmt.Sprintf("第%d首.mp3", i), "no-tags")
	}
	scan()
	items = list("reader", tracks+"&limit=1000")
	if len(items) != 50 || items[1].Title != "第2首" || items[49].Title != "第50首" {
		t.Fatal(len(items))
	}
	tail := list("reader", tracks+"&offset=50")
	if len(tail) != 6 || tail[0].Title != "第51首" {
		t.Fatal(tail)
	}
	located := list("reader", tracks+"&limit=1&locate="+strconv.FormatInt(tail[4].ID, 10))
	if len(located) != 1 || located[0].Title != "第55首" {
		t.Fatal(located)
	}
}

func BenchmarkAudioCatalog(b *testing.B) {
	db, err := openStorage(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'bench','bench','/bench',0);
 WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<100000)
 INSERT INTO audio_tracks(library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork)
 SELECT 1,i||'.mp3','','music','track '||i,'artist '||(i%1000),'album '||(i/10),'genre','.',1,i%10,i,'track '||i,i,'','' FROM n;`)
	if err != nil {
		b.Fatal(err)
	}
	s := Server{db: db}
	for _, query := range []string{"new&limit=12", "recent&limit=12", "album", "artist", "tracks", "tracks&offset=99950", "tracks&limit=1"} {
		b.Run(query, func(b *testing.B) {
			req := httptest.NewRequest("GET", "/api/audio?kind=music&view="+query, nil)
			for b.Loop() {
				w := httptest.NewRecorder()
				s.audioList(w, req, Session{Admin: true})
				if w.Code != 200 || w.Body.Len() > 32768 {
					b.Fatal(w.Code, w.Body.Len())
				}
				b.ReportMetric(float64(w.Body.Len()), "bytes/response")
			}
		})
	}
}

func TestAudioNames(t *testing.T) {
	for name, text := range map[string]string{"Big5": "繁體中文測試", "GB18030": "简体中文测试"} {
		raw, err := txtEncodings[name].NewEncoder().Bytes([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		var latin strings.Builder
		for _, b := range raw {
			latin.WriteRune(rune(b))
		}
		for _, s := range []string{string(raw), latin.String(), text, "Björk"} {
			if got := audioText(s); got != text && !(s == "Björk" && got == s) {
				t.Errorf("%s: %q became %q", name, s, got)
			}
		}
	}
	if audioSortKey("第二碟/第二首") >= audioSortKey("第十碟/第十二首") || normalizeOrdinal("第一百零三首") != "第103首" {
		t.Fatal("track order")
	}
}

func TestAudioPageTotals(t *testing.T) {
	db, err := openStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO libraries(id,public_key,name,directory,sequence) VALUES(1,'music','music','/music',0);
 INSERT INTO readers(id,public_key) VALUES(1,'reader');
 INSERT INTO audio_tracks(id,library_id,path,stamp,kind,title,artist,album,genre,folder,disc,track,sort_key,search_text,modified,cover,artwork)
 SELECT i,1,i||'.mp3','','music','track','artist',i,'genre','.',1,i,i,'track',i,'','' FROM (SELECT 1 i UNION ALL SELECT 2 UNION ALL SELECT 3);
 INSERT INTO audio_playback(reader_id,track_id,position,duration,updated) VALUES(1,1,5,10,1),(1,2,7,10,2),(1,3,10,10,3);`)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{db: db}
	for view, want := range map[string]int{"new": 3, "recent": 2, "tracks": 3, "album": 3} {
		w := httptest.NewRecorder()
		s.audioList(w, httptest.NewRequest("GET", "/api/audio?kind=music&limit=1&offset=1&view="+view, nil), Session{Admin: true, readerID: "reader"})
		var result struct {
			Total  int
			Items  []audioItem
			Groups []audioGroup
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Total != want || len(result.Items)+len(result.Groups) != 1 {
			t.Fatal(view, w.Body.String())
		}
	}
}
