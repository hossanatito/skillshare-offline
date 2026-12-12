//go:build windows

package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/desktop"
	"github.com/hossanatito/skillshare-offline/internal/license"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/hossanatito/skillshare-offline/internal/settings"
)

// The events the page listens for.
const (
	// eventState carries a State: the whole picture, when anything in it
	// changed other than download progress.
	eventState = "state"
	// eventProgress carries the changing numbers of the running downloads.
	eventProgress = "progress"
	// eventLog carries the lines that were logged since the last time.
	eventLog = "log"
)

// State is everything the window shows.
type State struct {
	Version  string            `json:"version"`
	Settings settings.Settings `json:"settings"`
	Jobs     []queue.JobView   `json:"jobs"`
	// Busy says a job is loading, queued or downloading. Closing the window
	// then hides it to the tray rather than quitting.
	Busy bool `json:"busy"`
	// Ffmpeg is the program that saves videos, or "" when there is none. Then
	// the videos can't be downloaded; the resources of a class still can.
	Ffmpeg string `json:"ffmpeg"`
	// These say what is wrong, or are empty when all is well.
	CookiesProblem string           `json:"cookiesProblem"` // the cookies file can't sign requests in
	SignInWarning  string           `json:"signInWarning"`  // the sign-in in the cookies file ran out, or soon will
	SettingsFile   string           `json:"settingsFile"`   // the settings file couldn't be read; the defaults are in use
	Update         *desktop.Release `json:"update"`         // a newer version is out
	// SignInExpires is the day the sign-in in the cookies file runs out, as
	// "20 January 2027", or "" when the file doesn't say.
	SignInExpires string `json:"signInExpires"`
	// Covers are the addresses of the classes' pictures, by job ID.
	Covers map[string]string `json:"covers"`
	// License says whether the app is activated. The page shows nothing
	// else until it is.
	License license.Status `json:"license"`
}

// State returns everything the window shows. The page asks for it when it
// starts, after it began listening for events, and is told of changes through
// "state" events.
func (s *Service) State() State {
	s.pageReady.Store(true)
	return s.snapshot()
}

// snapshot takes the picture as it is now.
func (s *Service) snapshot() State {
	s.mu.Lock()
	st := s.settings
	state := State{Version: version, Settings: st, Ffmpeg: s.ffmpeg(), SettingsFile: s.settingsProblem, Update: s.update}
	s.mu.Unlock()

	// The cookies file is a small one, and it may have been replaced since
	// the last look, so it is read again rather than remembered.
	if st.CookieFile != "" {
		if _, err := app.LoadCookies(st.CookieFile); err != nil {
			state.CookiesProblem = err.Error()
		} else {
			state.SignInWarning = app.SignInWarning(st.CookieFile, time.Now())
			if e := app.ReadSignInExpiry(st.CookieFile); e.Known {
				state.SignInExpires = e.Expires.Local().Format("2 January 2006")
			}
		}
	}
	state.Jobs = s.queue.Views()
	state.Covers = covers(state.Jobs)
	state.Busy = s.queue.Busy()
	state.License = s.licenseStatus()
	return state
}

// emit tells the page something.
func (s *Service) emit(name string, data any) {
	s.app.Event.Emit(name, data)
}

// publish tells the page what changed, from its own goroutine. A download
// reports every piece it receives; this keeps what reaches the page down to
// a few times a second, and nothing at all while the window is hidden.
func (s *Service) publish(stop <-chan struct{}) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for n := 1; ; n++ {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if !s.window.IsVisible() {
			continue
		}
		if s.dirty.Swap(false) {
			s.emit(eventState, s.snapshot())
		}
		if n%2 == 0 {
			if progress := s.queue.Progress(); len(progress) > 0 {
				s.emit(eventProgress, progress)
			}
		}
		s.flushLog()
	}
}

// checkForUpdate asks GitHub, once and a little after the window is up,
// whether a newer version is out. Not hearing back is nothing to bother
// anyone with; development builds don't ask.
func (s *Service) checkForUpdate(stop <-chan struct{}) {
	select {
	case <-stop:
		return
	case <-time.After(3 * time.Second):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := desktop.CheckUpdate(ctx, &http.Client{Timeout: 10 * time.Second}, desktop.ReleasesAPI, version)
	if err != nil {
		s.logLine(app.LevelWarn, "Could not check for a new version: "+err.Error())
		return
	}
	if release == nil {
		return
	}
	s.mu.Lock()
	s.update = release
	s.mu.Unlock()
	s.dirty.Store(true)
}

// logLine is what a run logged, on its way to the window.
type logLine struct {
	Time  string `json:"time"`  // "15:04:05"
	Level string `json:"level"` // "info", "warn", ...
	Text  string `json:"text"`
}

// keepLines is how many log lines wait for the window at most.
const keepLines = 500

// logLine records a message the way the command-line tool would have printed
// it: in the log file, and in the window's log panel.
func (s *Service) logLine(level app.Level, msg string) {
	s.queueLog(logLine{Time: time.Now().Format("15:04:05"), Level: level.String(), Text: msg})
}

// queueLog adds a line to the log file and to those the page is shown next.
func (s *Service) queueLog(line logLine) {
	log.Printf("%-5s %s", line.Level, line.Text)
	s.mu.Lock()
	s.logLines = append(s.logLines, line)
	if len(s.logLines) > keepLines {
		s.logLines = s.logLines[len(s.logLines)-keepLines:]
	}
	s.mu.Unlock()
}

// flushLog shows the page the lines that accumulated. What was logged before
// the page was up waits for it.
func (s *Service) flushLog() {
	if !s.pageReady.Load() {
		return
	}
	s.mu.Lock()
	lines := s.logLines
	s.logLines = nil
	s.mu.Unlock()
	if len(lines) > 0 {
		s.emit(eventLog, lines)
	}
}
