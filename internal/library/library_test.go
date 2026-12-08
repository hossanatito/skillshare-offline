package library

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeInfo(t *testing.T, dir string, info app.ClassInfo) {
	t.Helper()
	data, _ := json.Marshal(info)
	write(t, filepath.Join(dir, app.InfoFile), string(data))
}

// library makes an output folder with a class saved by this version, one saved
// by an older version, and things that are not classes.
func library(t *testing.T) string {
	t.Helper()
	out := t.TempDir()

	newer := filepath.Join(out, "[42] Watercolor Basics")
	writeInfo(t, newer, app.ClassInfo{
		ID: 42, Title: "Watercolor Basics", Teacher: "Ada", Cover: "cover.jpg",
		Lessons: []app.LessonInfo{
			{Number: 1, Title: "Welcome", File: "01. Welcome.mp4", Seconds: 600, HasVideo: true},
			{Number: 2, Title: "Washes", File: "02. Washes.mp4", HasVideo: true},
			{Number: 3, Title: "Reading", File: "03. Reading.mp4"},
			{Number: 4, Title: "Escape", File: "../secret.mp4", HasVideo: true},
		},
	})
	write(t, filepath.Join(newer, "01. Welcome.mp4"), "video one")
	write(t, filepath.Join(newer, "01. Welcome.en.vtt"), "WEBVTT\n")
	write(t, filepath.Join(newer, "01. Welcome.es.vtt"), "WEBVTT\n")
	write(t, filepath.Join(newer, "cover.jpg"), "jpeg")
	write(t, filepath.Join(newer, "resources", "notes.pdf"), "pdf")

	older := filepath.Join(out, "[7] Old Class")
	write(t, filepath.Join(older, "02. Second.mp4"), "two")
	write(t, filepath.Join(older, "10. Tenth.mp4"), "ten")
	write(t, filepath.Join(older, "02. Second.vtt"), "WEBVTT\n")
	write(t, filepath.Join(older, "03. Half.part.mp4"), "partial")

	write(t, filepath.Join(out, "[9] Nothing Yet", "class.json"), `{"id":9,"title":"Nothing Yet","lessons":[]}`)
	write(t, filepath.Join(out, "loose.mp4"), "not in a class folder")
	write(t, filepath.Join(out, "secret.mp4"), "outside any class")

	// The newer class was saved later.
	old := time.Now().Add(-time.Hour)
	for _, f := range []string{"02. Second.mp4", "10. Tenth.mp4"} {
		os.Chtimes(filepath.Join(older, f), old, old)
	}
	return out
}

func TestScan(t *testing.T) {
	out := library(t)
	classes, err := Scan(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(classes) != 2 {
		t.Fatalf("got %d classes: %+v", len(classes), classes)
	}

	c := classes[0]
	if c.Folder != "[42] Watercolor Basics" || c.ID != 42 || c.Teacher != "Ada" || c.Cover != "cover.jpg" || !c.Resources {
		t.Errorf("newer class = %+v", c)
	}
	if len(c.Lessons) != 1 || c.Lessons[0].File != "01. Welcome.mp4" || c.Lessons[0].Seconds != 600 {
		t.Errorf("lessons = %+v", c.Lessons)
	}
	if c.Missing != 2 {
		t.Errorf("missing = %d, want 2 (Washes, and the one with a bad name)", c.Missing)
	}
	subs := c.Lessons[0].Subtitles
	if len(subs) != 2 || subs[0].Language != "en" || subs[1].File != "01. Welcome.es.vtt" {
		t.Errorf("subtitles = %+v", subs)
	}

	o := classes[1]
	if o.ID != 7 || o.Title != "Old Class" || o.Cover != "" || o.Resources {
		t.Errorf("older class = %+v", o)
	}
	if len(o.Lessons) != 2 || o.Lessons[0].Number != 2 || o.Lessons[0].Title != "Second" || o.Lessons[1].Number != 10 {
		t.Errorf("older lessons = %+v", o.Lessons)
	}
	if len(o.Lessons[0].Subtitles) != 1 || o.Lessons[0].Subtitles[0].Language != "" {
		t.Errorf("older subtitles = %+v", o.Lessons[0].Subtitles)
	}
}

func TestScanMissingFolder(t *testing.T) {
	classes, err := Scan(filepath.Join(t.TempDir(), "nope"))
	if err != nil || classes == nil || len(classes) != 0 {
		t.Errorf("got %v, %v; want an empty library", classes, err)
	}
}

func TestResolveOnlyServesLibraryFiles(t *testing.T) {
	out := library(t)
	good := []struct{ folder, file string }{
		{"[42] Watercolor Basics", "01. Welcome.mp4"},
		{"[42] Watercolor Basics", "01. Welcome.en.vtt"},
		{"[42] Watercolor Basics", "cover.jpg"},
	}
	for _, g := range good {
		if _, err := Resolve(out, g.folder, g.file); err != nil {
			t.Errorf("Resolve(%q, %q) = %v", g.folder, g.file, err)
		}
	}
	bad := []struct{ folder, file string }{
		{"[42] Watercolor Basics", "../secret.mp4"},
		{"..", "secret.mp4"},
		{".", "secret.mp4"},
		{"", "loose.mp4"},
		{"[42] Watercolor Basics", "class.json"},
		{"[42] Watercolor Basics", "resources"},
		{"[42] Watercolor Basics/resources", "notes.pdf"},
		{"[42] Watercolor Basics", "02. Washes.mp4"}, // not there
		{"[42] Watercolor Basics", `..\secret.mp4`},
		{"[42] Watercolor Basics", "C:secret.mp4"},
		{"[42] Watercolor Basics", "01. Welcome.mp4\x00"},
		{"loose.mp4", "x.mp4"},
	}
	for _, b := range bad {
		if p, err := Resolve(out, b.folder, b.file); err == nil {
			t.Errorf("Resolve(%q, %q) = %q; want refused", b.folder, b.file, p)
		}
	}
	if _, err := Resolve("", "[42] Watercolor Basics", "cover.jpg"); err == nil {
		t.Error("an empty output folder was accepted")
	}
}

func TestResolveRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need extra rights on Windows")
	}
	out := library(t)
	dir := filepath.Join(out, "[42] Watercolor Basics")
	if err := os.Symlink(filepath.Join(out, "secret.mp4"), filepath.Join(dir, "linked.mp4")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(out, filepath.Join(out, "[1] Linked")); err != nil {
		t.Skip(err)
	}
	if _, err := Resolve(out, "[42] Watercolor Basics", "linked.mp4"); err == nil {
		t.Error("a linked file was served")
	}
	if _, err := Resolve(out, "[1] Linked", "secret.mp4"); err == nil {
		t.Error("a linked folder was served")
	}
}

func TestHandler(t *testing.T) {
	out := library(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") })
	srv := httptest.NewServer(Handler(func() string { return out }, next))
	defer srv.Close()

	get := func(path string, header ...string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	if _, body := get("/index.html"); body != "page" {
		t.Errorf("other paths should go to the page, got %q", body)
	}
	resp, body := get(MediaURL("[42] Watercolor Basics", "01. Welcome.mp4"))
	if resp.StatusCode != 200 || body != "video one" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Errorf("video: %d %q %q", resp.StatusCode, body, resp.Header.Get("Content-Type"))
	}
	resp, body = get(MediaURL("[42] Watercolor Basics", "01. Welcome.mp4"), "Range", "bytes=6-")
	if resp.StatusCode != http.StatusPartialContent || body != "one" {
		t.Errorf("range: %d %q", resp.StatusCode, body)
	}
	resp, _ = get(MediaURL("[42] Watercolor Basics", "01. Welcome.en.vtt"))
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/vtt") {
		t.Errorf("subtitles served as %q", resp.Header.Get("Content-Type"))
	}
	for _, path := range []string{
		"/media/%5B42%5D%20Watercolor%20Basics/..%2Fsecret.mp4",
		"/media/..%2F/secret.mp4",
		"/media/../secret.mp4",
		"/media/%5B42%5D%20Watercolor%20Basics/resources/notes.pdf",
		"/media/%5B42%5D%20Watercolor%20Basics/class.json",
		"/media/secret.mp4",
	} {
		if resp, body := get(path); resp.StatusCode != 404 || strings.Contains(body, "outside") {
			t.Errorf("%s: %d %q; want 404", path, resp.StatusCode, body)
		}
	}
}

func TestProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app", "watch.json")
	p, err := OpenProgress(path)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := p.Set("[42] A", "01. One.mp4", 125.5, 600); err != nil || w.Position != 125.5 || w.Watched {
		t.Errorf("set = %+v, %v", w, err)
	}
	if w, _ := p.Set("[42] A", "02. Two.mp4", 590, 600); !w.Watched || w.Position != 0 {
		t.Errorf("near the end = %+v; want watched, from the start next time", w)
	}
	if w, _ := p.Set("[42] A", "03. Short.mp4", 0, 8); w.Watched {
		t.Error("an 8-second lesson counts as watched at its start")
	}
	if w, _ := p.Set("[42] A", "03. Short.mp4", 7.7, 8); !w.Watched {
		t.Error("an 8-second lesson is not watched near its end")
	}
	if _, err := p.Set("..", "x.mp4", 1, 2); err == nil {
		t.Error("a bad folder name was kept")
	}

	again, err := OpenProgress(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Get("[42] A", "01. One.mp4").Position != 125.5 || !again.Get("[42] A", "02. Two.mp4").Watched {
		t.Error("progress did not survive a restart")
	}

	classes := []Class{{Folder: "[42] A", Lessons: []Lesson{{File: "01. One.mp4"}, {File: "02. Two.mp4"}, {File: "04. Four.mp4"}}}}
	again.Apply(classes)
	l := classes[0].Lessons
	if l[0].Position != 125.5 || l[0].Watched || !l[1].Watched || l[2].Position != 0 {
		t.Errorf("applied = %+v", l)
	}

	if err := again.SetWatched("[42] A", "02. Two.mp4", false); err != nil || again.Get("[42] A", "02. Two.mp4").Watched {
		t.Errorf("unwatch: %v", err)
	}
}

func TestDamagedProgressStartsOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.json")
	write(t, path, "{nope")
	p, err := OpenProgress(path)
	if err == nil {
		t.Error("a damaged file was not reported")
	}
	if _, err := p.Set("[1] A", "a.mp4", 3, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Error("the damaged file was not set aside")
	}
}
