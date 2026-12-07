package app

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
)

func TestLoadClass(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	out := t.TempDir()

	class, err := LoadClass(context.Background(), client, testClassURL, out)
	if err != nil {
		t.Fatal(err)
	}
	if class.ID != 42 || class.Title != "Watercolor Basics" || class.Teacher != "Ada Lovelace" {
		t.Errorf("class = %d %q by %q", class.ID, class.Title, class.Teacher)
	}
	if class.NumVideos != 3 || class.Duration != "1h 2m" {
		t.Errorf("videos = %d, duration = %q", class.NumVideos, class.Duration)
	}
	if want := filepath.Join(out, "[42] Watercolor Basics"); class.Dir != want {
		t.Errorf("Dir = %q, want %q", class.Dir, want)
	}
	if class.webURL != testClassURL {
		t.Errorf("webURL = %q, want %q", class.webURL, testClassURL)
	}
	if !fake.requested("api.skillshare.com/classes/42") {
		t.Error("the class was not fetched from the API")
	}

	wantFiles := []string{"01. Welcome.mp4", "02. No video here.mp4", "03. Washes.mp4"}
	if len(class.Lessons) != len(wantFiles) {
		t.Fatalf("got %d lessons, want %d", len(class.Lessons), len(wantFiles))
	}
	for i, lesson := range class.Lessons {
		if lesson.Number != i+1 || lesson.File != wantFiles[i] {
			t.Errorf("lesson %d = number %d, file %q; want number %d, file %q",
				i, lesson.Number, lesson.File, i+1, wantFiles[i])
		}
		if lesson.Exists {
			t.Errorf("lesson %d reported as existing in an empty folder", lesson.Number)
		}
	}
	if l := class.Lessons[0]; !l.HasVideo || l.Duration != "10:00" {
		t.Errorf("first lesson: has video = %v, duration = %q", l.HasVideo, l.Duration)
	}
	if class.Lessons[1].HasVideo {
		t.Error("second lesson has no stream link but reports a video")
	}

	// A video saved by an earlier run is recognised.
	if err := class.Prepare(); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(class.Dir, "01. Welcome.mp4")
	if err := os.WriteFile(saved, []byte("saved"), 0o644); err != nil {
		t.Fatal(err)
	}
	class, err = LoadClass(context.Background(), client, testClassURL, out)
	if err != nil {
		t.Fatal(err)
	}
	if exists := []bool{class.Lessons[0].Exists, class.Lessons[1].Exists, class.Lessons[2].Exists}; exists[0] != true || exists[1] || exists[2] {
		t.Errorf("exists = %v, want [true false false]", exists)
	}
}

func TestLoadClassErrors(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)

	_, err := LoadClass(context.Background(), client, "https://example.com/no-class-here", t.TempDir())
	if err == nil || !strings.HasPrefix(err.Error(), "invalid course URL:") {
		t.Errorf("bad URL: err = %v, want an invalid course URL error", err)
	}

	fake.classStatus = http.StatusUnauthorized
	_, err = LoadClass(context.Background(), client, testClassURL, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Errorf("expired cookies: err = %v, want an authentication error", err)
	}
}

func TestQualitiesEndToEnd(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.add("/"+testUIDRoot+"2/manifest/video.m3u8", "#EXTM3U\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nstream_360.m3u8\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080\nstream_1080.m3u8\n")
	downloader := cloudflare.NewDownloader(cloudflare.Options{HTTPClient: &http.Client{Transport: fake.transport()}})
	defer downloader.Close()

	class := &Class{Lessons: []Lesson{
		{Number: 1, Title: "Welcome (no video)"},
		{Number: 2, Title: "Getting started", streamURL: "/sessions/2/stream"},
	}}

	qualities, err := class.Qualities(context.Background(), client, downloader)
	if err != nil {
		t.Fatal(err)
	}
	got := FormatQualities(qualities)
	i1080, i360 := strings.Index(got, "1080p"), strings.Index(got, "360p")
	if i1080 < 0 || i360 < 0 || i1080 > i360 {
		t.Errorf("want 1080p listed before 360p:\n%s", got)
	}
	if !strings.Contains(got, `"Getting started"`) {
		t.Errorf("should name the lesson it checked:\n%s", got)
	}

	only := *class
	only.Lessons = class.Lessons[:1]
	if _, err := only.Qualities(context.Background(), client, downloader); err == nil {
		t.Error("expected an error when no lesson has a video")
	}
}

func TestFormatQualities(t *testing.T) {
	out := FormatQualities(&Qualities{Lesson: "Intro", Offered: []cloudflare.Resolution{
		{Name: "1080p", Resolution: "1920x1080", Bandwidth: 5_000_000},
		{Name: "720p", Resolution: "1280x720", Bandwidth: 2_500_000},
	}})
	for _, want := range []string{`"Intro"`, "1080p", "1920x1080", "5.0 Mbps", "720p", "--quality"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(FormatQualities(&Qualities{Lesson: "X"}), "none listed") {
		t.Error("empty list not reported")
	}
}

func TestLoadCookies(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.txt")

	if _, err := LoadCookies(path); err == nil || !strings.HasPrefix(err.Error(), "failed to read cookie file:") {
		t.Errorf("missing file: err = %v, want a read error", err)
	}

	if err := os.WriteFile(path, []byte("nothing useful here"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without "=" nothing is a cookie, so the file is treated as empty.
	if _, err := LoadCookies(path); err == nil || !strings.HasPrefix(err.Error(), "no cookies found in") {
		t.Errorf("empty file: err = %v, want a no-cookies error", err)
	}

	if err := os.WriteFile(path, []byte("# Netscape HTTP Cookie File\n"+
		"www.skillshare.com\tTRUE\t/\tTRUE\t0\tsession\tsecret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cookies, err := LoadCookies(path); err != nil || cookies != "session=secret" {
		t.Errorf("cookies = %q, %v; want session=secret", cookies, err)
	}
}
