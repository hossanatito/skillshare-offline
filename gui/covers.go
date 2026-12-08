//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/library"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/settings"
)

// coverTimeout bounds fetching one class picture.
const coverTimeout = 30 * time.Second

// thumbnailPath is where the picture of a class that has nothing saved yet
// is kept, or "" when there is nowhere to keep it.
func thumbnailPath(classID int) string {
	dir, err := settings.CoversDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, strconv.Itoa(classID)+".jpg")
}

// saveThumbnail fetches the picture of a class just read, so the list shows
// it, and offline too. It runs on its own: the class doesn't wait for it.
func (s *Service) saveThumbnail(class *app.Class) {
	path := thumbnailPath(class.ID)
	if path == "" {
		return
	}
	if _, ok := library.Picture(filepath.Join(class.Dir, app.CoverFile)); ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coverTimeout)
		defer cancel()
		if err := class.SaveThumbnail(ctx, path); err != nil {
			s.logLine(app.LevelDebug, "The picture of "+class.Title+" wasn't saved: "+redact.Error(err).Error())
			return
		}
		s.dirty.Store(true)
	}()
}

// pictureOf is the picture of a class in the list: the one in its folder,
// or else the one kept for the list. "" when it has none.
func pictureOf(v queue.JobView) (string, time.Time) {
	if v.ClassID == 0 {
		return "", time.Time{}
	}
	if v.Dir != "" {
		path := filepath.Join(v.Dir, app.CoverFile)
		if at, ok := library.Picture(path); ok {
			return path, at
		}
	}
	if path := thumbnailPath(v.ClassID); path != "" {
		if at, ok := library.Picture(path); ok {
			return path, at
		}
	}
	return "", time.Time{}
}

// coverFile finds the picture of a class in the list, for the page.
func (s *Service) coverFile(classID int) string {
	for _, v := range s.queue.Views() {
		if v.ClassID == classID {
			path, _ := pictureOf(v)
			return path
		}
	}
	return ""
}

// covers are the addresses of the pictures of the classes in the list, by
// job ID.
func covers(jobs []queue.JobView) map[string]string {
	out := map[string]string{}
	for _, v := range jobs {
		if path, at := pictureOf(v); path != "" {
			out[v.ID] = library.CoverURL(v.ClassID, at)
		}
	}
	return out
}

// forgetThumbnail removes the picture kept for a class that left the list.
func forgetThumbnail(classID int) {
	if path := thumbnailPath(classID); path != "" {
		_ = os.Remove(path)
	}
}
