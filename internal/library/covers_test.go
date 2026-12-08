package library

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// jpeg is the start of a JPEG file, enough to be taken for one.
var jpeg = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")

func TestCoverHandler(t *testing.T) {
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.jpg")
	fake := filepath.Join(dir, "fake.jpg")
	if err := os.WriteFile(cover, jpeg, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fake, []byte("<script>alert(1)</script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := CoverHandler(func(id int) string {
		switch id {
		case 42:
			return cover
		case 43:
			return fake
		case 44:
			return filepath.Join(dir, "missing.jpg")
		}
		return ""
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))

	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	if w := get("/covers/42?v=1"); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || w.Body.Len() != len(jpeg) {
		t.Errorf("the cover: %d %q, %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	for _, path := range []string{"/covers/43", "/covers/44", "/covers/45", "/covers/abc", "/covers/-1", "/covers/../42"} {
		if w := get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
	if w := get("/index.html"); w.Code != http.StatusTeapot {
		t.Errorf("other requests aren't passed on: %d", w.Code)
	}
	if u := CoverURL(42, time.Unix(100, 0)); !strings.HasPrefix(u, "/covers/42?v=100") {
		t.Errorf("CoverURL = %q", u)
	}
	if _, ok := Picture(cover); !ok {
		t.Error("Picture(cover) = false")
	}
	if _, ok := Picture(filepath.Join(dir, "missing.jpg")); ok {
		t.Error("Picture of a missing file = true")
	}
}
