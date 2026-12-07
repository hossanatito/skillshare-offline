//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/fsutil"
	"github.com/hossanatito/skillshare-offline/internal/queue"
)

// historyEvery is how often the list of classes is written out while anything
// in it changes. A download changes it many times a second; the file is kept
// a few seconds behind at most, so that a crash costs little.
const historyEvery = 2 * time.Second

// keepHistory keeps the list of classes for the next start, from its own
// goroutine: now and then while anything in it changed, whatever the window
// does. The list as it is when the app closes is written by shutdown.
func (s *Service) keepHistory(stop <-chan struct{}) {
	tick := time.NewTicker(historyEvery)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if s.historyDirty.Swap(false) {
			s.saveHistory()
		}
	}
}

// restoreHistory puts back the classes that were in the list when the app
// last ran.
func (s *Service) restoreHistory() {
	if s.historyFile == "" {
		// A service made by a test has nothing of the user's to read.
		return
	}
	saved, err := readHistory(s.historyFile)
	if err != nil {
		// The list starts empty; the file goes once there is something to keep.
		s.logLine(app.LevelWarn, err.Error()+". The list starts empty.")
	}
	if err := s.queue.Restore(saved); err != nil {
		s.logLine(app.LevelWarn, "The list of classes could not be put back: "+err.Error())
	}
}

// saveHistory keeps the list of classes as it is now, for the next start.
func (s *Service) saveHistory() {
	if s.historyFile == "" {
		// A service made by a test keeps nothing in the user's files.
		return
	}
	if err := writeHistory(s.historyFile, s.queue.Saved()); err != nil {
		s.logLine(app.LevelWarn, "The list of classes could not be kept for the next start: "+err.Error())
	}
}

// readHistory reads the list of classes that was kept. A missing file is an
// empty list: the app kept nothing yet.
func readHistory(path string) (queue.Saved, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return queue.Saved{}, nil
	}
	if err != nil {
		return queue.Saved{}, fmt.Errorf("the file with the list of classes could not be read: %w", err)
	}
	var saved queue.Saved
	if err := json.Unmarshal(data, &saved); err != nil {
		return queue.Saved{}, fmt.Errorf("the file with the list of classes is not valid (%s): %w", path, err)
	}
	return saved, nil
}

// writeHistory keeps the list of classes, replacing the file only once the
// new one is complete.
func writeHistory(path string, saved queue.Saved) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("keeping the list of classes: %w", err)
	}
	err = fsutil.WriteAtomic(path, func(tmp string) error {
		return os.WriteFile(tmp, append(data, '\n'), 0o600)
	})
	if err != nil {
		return fmt.Errorf("keeping the list of classes: %w", err)
	}
	return nil
}
