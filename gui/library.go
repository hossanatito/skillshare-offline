//go:build windows

package main

import (
	"errors"
	"path/filepath"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/library"
	"github.com/hossanatito/skillshare-offline/internal/settings"
)

// openProgress reads how far each lesson was watched. Without it, the
// library still plays, and forgets.
func (s *Service) openProgress() {
	path, err := settings.WatchPath()
	if err != nil {
		s.progress, _ = library.OpenProgress("")
		s.logLine(app.LevelWarn, "Watch progress can't be kept: "+err.Error())
		return
	}
	s.progress, err = library.OpenProgress(path)
	if err != nil {
		s.logLine(app.LevelWarn, err.Error())
	}
}

// outputDir is the folder classes are saved in, as the settings say now.
func (s *Service) outputDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.OutputDir
}

// Library lists the classes saved in the output folder, with how far each
// lesson was watched. The page loads their files from library.MediaPrefix.
func (s *Service) Library() ([]library.Class, error) {
	classes, err := library.Scan(s.outputDir())
	if err != nil {
		return nil, err
	}
	if s.progress != nil {
		s.progress.Apply(classes)
	}
	return classes, nil
}

// SaveProgress remembers that a lesson of duration seconds was watched up to
// position seconds. Near the end, the lesson counts as watched.
func (s *Service) SaveProgress(folder, file string, position, duration float64) (library.Watch, error) {
	if s.progress == nil {
		return library.Watch{}, errors.New("watch progress is not kept")
	}
	return s.progress.Set(folder, file, position, duration)
}

// SetWatched marks a lesson watched, or not.
func (s *Service) SetWatched(folder, file string, watched bool) error {
	if s.progress == nil {
		return errors.New("watch progress is not kept")
	}
	return s.progress.SetWatched(folder, file, watched)
}

// OpenLibraryFolder shows a saved class' folder in Explorer, or its
// resources folder when resources is true.
func (s *Service) OpenLibraryFolder(folder string, resources bool) error {
	dir, err := library.ClassDir(s.outputDir(), folder)
	if err != nil {
		return err
	}
	if resources {
		dir = filepath.Join(dir, "resources")
	}
	return s.app.Browser.OpenFile(dir)
}
