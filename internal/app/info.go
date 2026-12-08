package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/fsutil"
)

// Files every class folder can hold besides the videos.
const (
	// InfoFile describes the class, so it can be shown without going online.
	InfoFile = "class.json"
	// CoverFile is the class' picture.
	CoverFile = "cover.jpg"
	// PlaylistFile lists the saved videos in order for any media player.
	PlaylistFile = "playlist.m3u8"
)

// maxCoverBytes caps the cover picture.
const maxCoverBytes = 10 << 20

// ClassInfo is what InfoFile holds.
type ClassInfo struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Teacher  string `json:"teacher,omitempty"`
	Duration string `json:"duration,omitempty"`
	// URL is the class page on Skillshare.
	URL string `json:"url,omitempty"`
	// Cover is the picture's file name inside the folder, or empty.
	Cover   string       `json:"cover,omitempty"`
	Lessons []LessonInfo `json:"lessons"`
	// Saved is when the file was last written.
	Saved time.Time `json:"saved"`
}

// LessonInfo is one lesson in a ClassInfo.
type LessonInfo struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	Duration string `json:"duration,omitempty"`
	Seconds  int    `json:"seconds,omitempty"`
	// File is the video's file name inside the folder. It may not be saved
	// (yet): check before using it.
	File     string `json:"file"`
	HasVideo bool   `json:"hasVideo"`
}

// Info returns what InfoFile says about the class.
func (c *Class) Info() ClassInfo {
	info := ClassInfo{
		ID:       c.ID,
		Title:    c.Title,
		Teacher:  c.Teacher,
		Duration: c.Duration,
		URL:      c.courseURL,
		Lessons:  make([]LessonInfo, 0, len(c.Lessons)),
	}
	if fileExists(filepath.Join(c.Dir, CoverFile)) {
		info.Cover = CoverFile
	}
	for _, l := range c.Lessons {
		info.Lessons = append(info.Lessons, LessonInfo{
			Number:   l.Number,
			Title:    l.Title,
			Duration: l.Duration,
			Seconds:  l.Seconds,
			File:     l.File,
			HasVideo: l.HasVideo,
		})
	}
	return info
}

// writeInfo saves InfoFile in the class folder.
func (c *Class) writeInfo() error {
	info := c.Info()
	info.Saved = time.Now().UTC().Truncate(time.Second)
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.CopyToFileAtomic(filepath.Join(c.Dir, InfoFile), bytes.NewReader(append(data, '\n')))
}

// ReadClassInfo reads InfoFile from a class folder.
func ReadClassInfo(dir string) (*ClassInfo, error) {
	data, err := os.ReadFile(filepath.Join(dir, InfoFile))
	if err != nil {
		return nil, err
	}
	var info ClassInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("%s: %w", InfoFile, err)
	}
	return &info, nil
}

// saveCover downloads the class picture once. The picture is a nicety: it
// is fetched without cookies, and a failure only leaves it out.
func (c *Class) saveCover(ctx context.Context) error {
	return savePicture(ctx, c.imageURL, filepath.Join(c.Dir, CoverFile))
}

// SaveThumbnail saves a small picture of the class to path, once: the list
// of classes shows it before anything of the class is saved. A class
// without a picture saves nothing.
func (c *Class) SaveThumbnail(ctx context.Context, path string) error {
	return savePicture(ctx, c.thumbURL, path)
}

// savePicture downloads the picture at url to path, unless path is there.
func savePicture(ctx context.Context, url, path string) error {
	if url == "" || fileExists(path) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := resourceHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if t := resp.Header.Get("Content-Type"); t != "" && !strings.HasPrefix(t, "image/") {
		return fmt.Errorf("not a picture: %s", t)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxCoverBytes {
		return fmt.Errorf("picture is larger than %d bytes", maxCoverBytes)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.CopyToFileAtomic(path, bytes.NewReader(data))
}

// writePlaylist saves PlaylistFile listing the lessons whose videos are in
// the folder, in class order. With no videos there is no playlist.
func (c *Class) writePlaylist() error {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	n := 0
	for _, l := range c.Lessons {
		if !fileExists(filepath.Join(c.Dir, l.File)) {
			continue
		}
		seconds := l.Seconds
		if seconds <= 0 {
			seconds = -1 // unknown, as the format says
		}
		title := strings.Join(strings.Fields(fmt.Sprintf("%d. %s", l.Number, l.Title)), " ")
		fmt.Fprintf(&b, "#EXTINF:%d,%s\n%s\n", seconds, title, l.File)
		n++
	}
	path := filepath.Join(c.Dir, PlaylistFile)
	if n == 0 {
		os.Remove(path)
		return nil
	}
	return fsutil.CopyToFileAtomic(path, strings.NewReader(b.String()))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
