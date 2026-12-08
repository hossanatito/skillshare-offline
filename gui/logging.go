//go:build windows

package main

import (
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/wailsapp/wails/v3/pkg/application"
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

// crashFile is where the Go runtime writes why the app stopped, when it
// stops on its own: a panic nothing caught, or a fatal error. A windowed
// program has no console, so without it a crash leaves no trace.
const crashFile = "crash.log"

// previousCrashFile keeps the report of the last crash, once the app starts
// again.
const previousCrashFile = "crash.previous.log"

// keepCrashes sends what the runtime says when the app dies to crash.log. A
// report a crash left behind is moved to crash.previous.log first, and its
// path returned, so that this start can say so.
func keepCrashes() (previous string) {
	dir, err := logDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(dir, crashFile)
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		old := filepath.Join(dir, previousCrashFile)
		_ = os.Remove(old)
		if os.Rename(path, old) == nil {
			previous = old
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		log.Printf("Crashes can't be recorded: %v", err)
		return previous
	}
	// The file stays open for as long as the app runs: the runtime writes
	// to it as it dies.
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		log.Printf("Crashes can't be recorded: %v", err)
	}
	f.Close() // SetCrashOutput keeps its own copy of the handle
	return previous
}

// windowLogger sends what the window library logs, its warnings and errors,
// to the app's log, which would otherwise go to a console that isn't there.
func windowLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(log.Writer(), &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// windowPanicked is called when something the window library runs panics:
// a call from the page, a menu click, an event. The library would otherwise
// quit the app, saying why only to the missing console. That call is over;
// the app carries on, and the log says what happened.
func (s *Service) windowPanicked(p *application.PanicDetails) {
	log.Printf("A panic was caught: %v\n%s", p.Error, p.FullStackTrace)
	s.logLine(app.LevelError, fmt.Sprintf("Something went wrong inside the app (%v). It carries on; the details are in the log file.", p.Error))
}
