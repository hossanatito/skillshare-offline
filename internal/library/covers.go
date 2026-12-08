package library

import (
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// CoverPrefix is where the page finds the picture of a class in the list of
// classes: CoverPrefix + the class ID.
const CoverPrefix = "/covers/"

// CoverURL is the address of a class' picture. The time the file was
// written goes along, so that a new picture isn't hidden by an old one the
// page kept.
func CoverURL(classID int, written time.Time) string {
	return CoverPrefix + strconv.Itoa(classID) + "?v=" + strconv.FormatInt(written.Unix(), 10)
}

// CoverHandler serves CoverPrefix: find says where the picture of a class
// is, or "" when there is none. Only pictures are served. Every other
// request goes to next.
func CoverHandler(find func(classID int) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, CoverPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, CoverPrefix))
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		path := find(id)
		if path == "" {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		kind := http.DetectContentType(head[:n])
		if !strings.HasPrefix(kind, "image/") {
			http.NotFound(w, r)
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", kind)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "max-age=86400")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})
}

// Picture reports whether path is a picture file that can be served, and
// when it was written.
func Picture(path string) (time.Time, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return time.Time{}, false
	}
	return fi.ModTime(), true
}
