//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
)

// logDir returns the folder of the app's log:
// %LOCALAPPDATA%\skillshare-offline\logs.
func logDir() (string, error) {
	base, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "skillshare-offline", "logs"), nil
}

// openLog sends what the app logs to gui.log and keeps the previous
// launch's log as gui.old.log. A program without a console has nowhere else
// to say what a download did on someone else's machine.
func openLog() (*os.File, error) {
	dir, err := logDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path, old := filepath.Join(dir, "gui.log"), filepath.Join(dir, "gui.old.log")
	if _, err := os.Stat(path); err == nil {
		// The rename comes to nothing when another copy of the app holds the
		// log open. That copy is the running one, which this launch asks to
		// show its window; both may write to the same log until then.
		_ = os.Remove(old)
		_ = os.Rename(path, old)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		return nil, err
	}
	log.SetOutput(f)
	log.SetFlags(log.Ldate | log.Ltime)
	return f, nil
}
