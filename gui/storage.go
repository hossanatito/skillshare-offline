//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/fsutil"
	"github.com/hossanatito/skillshare-offline/internal/library"
	"github.com/hossanatito/skillshare-offline/internal/queue"
)

// StorageFolder is one class folder, as the Storage page shows it.
type StorageFolder struct {
	library.FolderSize
	// JobID is the class in the list that saves into this folder, or "".
	JobID string `json:"jobId,omitempty"`
	// Busy says that class is being read or downloaded, so its files
	// can't be deleted now.
	Busy bool `json:"busy,omitempty"`
	// Cover is the address of the class' picture, or "".
	Cover string `json:"cover,omitempty"`
}

// Storage is what the Storage page shows.
type Storage struct {
	OutputDir string          `json:"outputDir"`
	Folders   []StorageFolder `json:"folders"`
	// Total adds up the folders.
	Total int64 `json:"total"`
	// Free is what can still be written on the drive, or -1 when unknown.
	Free int64 `json:"free"`
}

// Storage measures the class folders in the output folder, and the space
// left on its drive.
func (s *Service) Storage() (Storage, error) {
	dir := s.outputDir()
	folders, err := library.Sizes(dir)
	if err != nil {
		return Storage{}, err
	}
	out := Storage{OutputDir: dir, Folders: []StorageFolder{}, Free: -1}
	if free, err := fsutil.FreeSpace(dir); err == nil {
		out.Free = int64(free)
	}
	views := s.queue.Views()
	pictures := covers(views)
	for _, f := range folders {
		row := StorageFolder{FolderSize: f}
		if v, ok := jobIn(views, filepath.Join(dir, f.Folder)); ok {
			row.JobID, row.Busy, row.Cover = v.ID, busy(v), pictures[v.ID]
		}
		if _, ok := library.Picture(filepath.Join(dir, f.Folder, app.CoverFile)); ok && row.Cover == "" {
			row.Cover = library.MediaURL(f.Folder, app.CoverFile)
		}
		out.Total += f.Bytes
		out.Folders = append(out.Folders, row)
	}
	return out, nil
}

// DeleteClassFiles deletes a class folder in the output folder, and takes
// the class off the list. A class that is being read or downloaded has to
// be cancelled first.
func (s *Service) DeleteClassFiles(folder string) error {
	dir := s.outputDir()
	views := s.queue.Views()
	v, inList := jobIn(views, filepath.Join(dir, folder))
	if inList && busy(v) {
		return fmt.Errorf("%s is downloading; cancel it first", v.Title)
	}
	if err := library.Delete(dir, folder); err != nil {
		return err
	}
	if inList {
		_ = s.queue.Remove(v.ID)
		s.forgetGone(views)
	}
	return nil
}

// jobIn finds the class in the list that saves into dir. Windows doesn't
// tell letters' case apart in paths, and neither does this.
func jobIn(views []queue.JobView, dir string) (queue.JobView, bool) {
	for _, v := range views {
		if v.Dir != "" && strings.EqualFold(filepath.Clean(v.Dir), filepath.Clean(dir)) {
			return v, true
		}
	}
	return queue.JobView{}, false
}

// busy says a class is on its way: its files are being written.
func busy(v queue.JobView) bool {
	switch v.State {
	case queue.JobLoading, queue.JobQueued, queue.JobRunning:
		return true
	}
	return v.Checking
}
