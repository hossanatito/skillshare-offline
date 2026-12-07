package library

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// MediaPrefix is where the page finds a class' files:
// MediaPrefix + folder + "/" + file, each part escaped as a URL path segment.
const MediaPrefix = "/media/"

// servable are the kinds of file the player may load, with the type each is
// served as. Anything else in a class folder is not served.
var servable = map[string]string{
	".mp4":  "video/mp4",
	".vtt":  "text/vtt; charset=utf-8",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
}

// ErrNotServable is returned for a name that does not lead to a file the
// player may load.
var ErrNotServable = errors.New("not a file of the library")

// Resolve returns the path of file in the class folder of outputDir. It only
// accepts a folder directly inside outputDir and a file directly inside that
// folder, of a kind the player loads: never a path, a link or anything else.
func Resolve(outputDir, folder, file string) (string, error) {
	if !plainName(file) {
		return "", ErrNotServable
	}
	if _, ok := servable[strings.ToLower(filepath.Ext(file))]; !ok {
		return "", ErrNotServable
	}
	dir, err := ClassDir(outputDir, folder)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, file)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", ErrNotServable
	}
	return path, nil
}

// plainName reports whether name is a single, ordinary file name: not empty,
// not "." or "..", with no separator, drive, stream or control character.
func plainName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return false
		}
	}
	return filepath.Base(name) == name && !filepath.IsAbs(name) && filepath.VolumeName(name) == ""
}

// Handler serves MediaPrefix from the output folder outputDir returns, and
// passes every other request to next. Videos are served with support for
// ranges, so the player can seek.
func Handler(outputDir func() string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, MediaPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rest := strings.TrimPrefix(r.URL.EscapedPath(), MediaPrefix)
		parts := strings.Split(rest, "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		folder, err1 := url.PathUnescape(parts[0])
		file, err2 := url.PathUnescape(parts[1])
		if err1 != nil || err2 != nil {
			http.NotFound(w, r)
			return
		}
		path, err := Resolve(outputDir(), folder, file)
		if err != nil {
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
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", servable[strings.ToLower(filepath.Ext(file))])
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})
}

// MediaURL is the address the page loads file of a class folder from.
func MediaURL(folder, file string) string {
	return MediaPrefix + url.PathEscape(folder) + "/" + url.PathEscape(file)
}

// ClassDir returns the path of a class folder inside outputDir, if folder
// names one.
func ClassDir(outputDir, folder string) (string, error) {
	if outputDir == "" || !plainName(folder) {
		return "", ErrNotServable
	}
	dir := filepath.Join(outputDir, folder)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", ErrNotServable
	}
	return dir, nil
}
