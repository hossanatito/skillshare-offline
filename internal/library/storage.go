package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hossanatito/skillshare-offline/internal/app"
)

// FolderSize is how much disk one class folder takes.
type FolderSize struct {
	Folder string `json:"folder"`
	// Title is the class' title from class.json, or the folder's name.
	Title   string `json:"title"`
	ClassID int    `json:"classId"`
	// Bytes adds up the files in the folder and below it, as Explorer's
	// "Size" does.
	Bytes  int64 `json:"bytes"`
	Videos int   `json:"videos"`
}

// ErrNotAClass is returned for a folder that doesn't look like a class
// folder: it is never measured as one, nor deleted.
var ErrNotAClass = errors.New("that folder isn't a class folder")

// isClassFolder reports whether dir is a folder a download made: named
// "[id] Title", or holding class.json.
func isClassFolder(dir string) bool {
	if classFolderRe.MatchString(filepath.Base(dir)) {
		return true
	}
	fi, err := os.Lstat(filepath.Join(dir, app.InfoFile))
	return err == nil && fi.Mode().IsRegular()
}

// Sizes measures every class folder in outputDir, the largest first. Other
// folders and files there are left out. A missing outputDir has none.
func Sizes(outputDir string) ([]FolderSize, error) {
	entries, err := os.ReadDir(outputDir)
	if os.IsNotExist(err) {
		return []FolderSize{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []FolderSize{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(outputDir, e.Name())
		if !isClassFolder(dir) {
			continue
		}
		out = append(out, measure(dir))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out, nil
}

// measure adds up a class folder. Links are not followed.
func measure(dir string) FolderSize {
	f := FolderSize{Folder: filepath.Base(dir), Title: filepath.Base(dir)}
	if m := classFolderRe.FindStringSubmatch(f.Folder); m != nil {
		f.Title = m[2]
		f.ClassID = atoi(m[1])
	}
	if info, err := app.ReadClassInfo(dir); err == nil {
		if info.Title != "" {
			f.Title = info.Title
		}
		if info.ID != 0 {
			f.ClassID = info.ID
		}
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			f.Bytes += fi.Size()
		}
		if filepath.Dir(path) == dir && videoExts[strings.ToLower(filepath.Ext(path))] && !strings.Contains(d.Name(), ".part.") {
			f.Videos++
		}
		return nil
	})
	return f
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' || n > 1e9 {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// Delete removes a class folder of outputDir and everything in it. It
// only takes a folder directly inside outputDir that looks like a class
// folder (see Sizes), never a link.
func Delete(outputDir, folder string) error {
	dir, err := ClassDir(outputDir, folder)
	if err != nil {
		return err
	}
	if !isClassFolder(dir) {
		return ErrNotAClass
	}
	return os.RemoveAll(dir)
}
