//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/desktop"
	"github.com/hossanatito/skillshare-offline/internal/library"
	"github.com/hossanatito/skillshare-offline/internal/license"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/settings"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
	"github.com/hossanatito/skillshare-offline/internal/throttle"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Service is what the page can call: every exported method becomes a
// function in the generated bindings (frontend/bindings). It is the only way
// the page gets at the app, so this is where the line is held between what
// the window may know (the path of the cookies file) and what it may not
// (the cookies in it).
type Service struct {
	app    *application.App
	window *application.WebviewWindow

	appDir    string            // where the program is; an ffmpeg beside it is used
	queue     *queue.Queue      // the classes to download
	notes     *notifier         // shows Windows notifications; nil in tests
	progress  *library.Progress // how far each lesson of the library was watched
	limiter   *throttle.Limiter // the speed limit all downloads share
	license   *license.Manager  // the activation; nil only in tests
	closing   atomic.Bool       // the app is quitting: what stops now is no news
	pageReady atomic.Bool       // the page asked for its first picture, so it listens now
	dirty     atomic.Bool       // the page's picture of the app is out of date
	// historyFile is where the list of classes is kept between starts, and ""
	// when nothing is kept (in a test, which has nothing of the user's).
	historyFile  string
	historyDirty atomic.Bool // the kept list of classes is out of date

	mu              sync.Mutex
	settings        settings.Settings
	settingsProblem string // why the settings file couldn't be read, if it couldn't
	update          *desktop.Release
	logLines        []logLine // waiting to be shown in the page
	windowErrors    []string  // what the page failed at, newest last
}

// newService reads the settings and makes the list of classes, with the
// classes in it that the last run left.
func newService() *Service {
	s := &Service{license: newLicense()}
	if exe, err := os.Executable(); err == nil {
		s.appDir = filepath.Dir(exe)
	}

	loaded, err := settings.Load()
	s.mu.Lock()
	s.settings = loaded
	s.mu.Unlock()
	if err != nil {
		// The defaults are in use; say so where someone looking for the cause
		// of a surprise can find it.
		s.settingsProblem = err.Error()
		s.logLine(app.LevelWarn, err.Error()+". The defaults are in use until the settings are saved.")
	}

	s.limiter = throttle.New(loaded.SpeedLimit)
	s.queue = s.newQueue()
	s.queue.SetSchedule(loaded.Window())
	s.openProgress()
	if path, err := settings.HistoryPath(); err == nil {
		s.historyFile = path
		s.restoreHistory()
	} else {
		s.logLine(app.LevelWarn, "The list of classes can't be kept between starts: "+err.Error())
	}
	return s
}

// attach gives the service the app and the main window.
func (s *Service) attach(app *application.App, window *application.WebviewWindow) {
	s.app, s.window = app, window
}

// Version returns the version this build was stamped with.
func (s *Service) Version() string { return version }

// Add puts a class in the list and reads its details, which takes a moment.
// When they can't be read the class stays in the list with what went wrong,
// and the error is returned all the same.
func (s *Service) Add(url string) (queue.JobView, error) {
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	return s.queue.Add(ctx, url)
}

// AddMany puts every class address in text in the list: a few at a time,
// in the order they come. It says what became of each.
func (s *Service) AddMany(text string) ([]queue.AddResult, error) {
	n := len(queue.Addresses(text))
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout*time.Duration(1+n/3))
	defer cancel()
	return s.queue.AddMany(ctx, text)
}

// CheckNew reads classes again to find lessons added since they were saved.
// What it finds is ticked, ready to download.
func (s *Service) CheckNew(ids []string) []queue.CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout*time.Duration(1+len(ids)/3))
	defer cancel()
	return s.queue.CheckNew(ctx, ids...)
}

// CheckAll looks for new lessons in every class that isn't busy.
func (s *Service) CheckAll() []queue.CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout*time.Duration(1+len(s.queue.Views())/3))
	defer cancel()
	return s.queue.CheckAll(ctx)
}

// TestSignIn asks Skillshare for a video of a class in the list, the way a
// download does, and says whether the cookies were accepted.
func (s *Service) TestSignIn() (string, error) {
	cookies, err := s.cookies()
	if err != nil {
		return "", redact.Error(err)
	}
	classID := 0
	for _, v := range s.queue.Views() {
		if v.ClassID != 0 {
			classID = v.ClassID
			break
		}
	}
	if classID == 0 {
		return "", errors.New("add a class first: the test asks Skillshare for one of its videos")
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	if err := skillshare.NewClient(cookies).CheckSignIn(ctx, classID); err != nil {
		if errors.Is(err, skillshare.ErrNotSignedIn) {
			return "", err
		}
		return "", redact.Error(fmt.Errorf("couldn't tell: %w", err))
	}
	return "Skillshare accepted the sign-in.", nil
}

// Configure changes what a job downloads. It works on a job that isn't
// loading, queued or running.
func (s *Service) Configure(id string, sel queue.Selection) (queue.JobView, error) {
	return s.queue.Configure(id, sel)
}

// Start puts jobs in line. One that is done, stopped or failed runs again
// for the lessons that are not saved yet.
func (s *Service) Start(ids []string) error { return s.queue.Start(ids...) }

// StartNow starts jobs whatever the download hours say.
func (s *Service) StartNow(ids []string) error { return s.queue.StartNow(ids...) }

// Pause stops jobs so that they carry on later where they stopped: a
// running one keeps the pieces it has.
func (s *Service) Pause(ids []string) error { return s.queue.Pause(ids...) }

// PauseAll pauses everything that is queued or downloading.
func (s *Service) PauseAll() { s.queue.PauseAll() }

// ResumeAll starts every paused class again.
func (s *Service) ResumeAll() { s.queue.ResumeAll() }

// Cancel stops jobs. A running one finishes the pieces it is on, leaving
// nothing half-written behind.
func (s *Service) Cancel(ids []string) error { return s.queue.Cancel(ids...) }

// Remove takes jobs out of the list. The files that were downloaded stay.
func (s *Service) Remove(ids []string) error {
	before := s.queue.Views()
	err := s.queue.Remove(ids...)
	s.forgetGone(before)
	return err
}

// ClearHistory takes every class off the list. The files that were downloaded
// stay. A class that is queued or downloading has to be cancelled first, and
// stays on the list until it is.
func (s *Service) ClearHistory() error {
	before := s.queue.Views()
	err := s.queue.Clear()
	s.forgetGone(before)
	return err
}

// forgetGone removes the pictures kept for the classes of before that are
// no longer in the list.
func (s *Service) forgetGone(before []queue.JobView) {
	still := map[int]bool{}
	for _, v := range s.queue.Views() {
		still[v.ClassID] = true
	}
	for _, v := range before {
		if v.ClassID != 0 && !still[v.ClassID] {
			forgetThumbnail(v.ClassID)
		}
	}
}

// SetCollapsed says whether the window shows a class without its lessons. It
// is kept with the list, so that the next start shows the window as it was
// left.
func (s *Service) SetCollapsed(id string, collapsed bool) error {
	return s.queue.SetCollapsed(id, collapsed)
}

// OpenFolder shows the folder of a job's class in Explorer.
func (s *Service) OpenFolder(id string) error {
	for _, view := range s.queue.Views() {
		if view.ID != id {
			continue
		}
		if _, err := os.Stat(view.Dir); err != nil {
			return errors.New("nothing was saved for this class yet")
		}
		return s.app.Browser.OpenFile(view.Dir)
	}
	return queue.ErrNotFound
}

// PickCookiesFile asks for the cookies.txt that signs requests in and
// remembers it. A file without Skillshare cookies is refused.
func (s *Service) PickCookiesFile() error {
	path, err := s.pickFile("Choose the cookies.txt you exported", "cookies.txt", "*.txt")
	if err != nil || path == "" {
		return err
	}
	if _, err := app.LoadCookies(path); err != nil {
		return fmt.Errorf("%s is no cookies file: %w", filepath.Base(path), err)
	}
	return s.changeSettings(func(st *settings.Settings) { st.CookieFile = path })
}

// PickOutputDir asks where classes should be saved. Classes already in the
// list keep the folder they were given.
func (s *Service) PickOutputDir() error {
	path, err := s.app.Dialog.OpenFile().
		SetTitle("Choose where to save classes").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		AttachToWindow(s.window).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return err
	}
	return s.changeSettings(func(st *settings.Settings) { st.OutputDir = path })
}

// PickFFmpeg asks for the ffmpeg.exe that saves videos.
func (s *Service) PickFFmpeg() error {
	path, err := s.pickFile("Choose ffmpeg.exe", "ffmpeg.exe", "*.exe")
	if err != nil || path == "" {
		return err
	}
	if !strings.EqualFold(filepath.Base(path), "ffmpeg.exe") {
		return fmt.Errorf("%s is not ffmpeg.exe; it is in the bin folder of the ffmpeg download", filepath.Base(path))
	}
	return s.changeSettings(func(st *settings.Settings) { st.FFmpegPath = path })
}

// pickFile shows an open dialog for one file and returns its path, or "" when
// it was dismissed.
func (s *Service) pickFile(title, filename, pattern string) (string, error) {
	return s.app.Dialog.OpenFile().
		SetTitle(title).
		AddFilter(filename, pattern).
		CanChooseDirectories(false).
		AttachToWindow(s.window).
		PromptForSingleSelection()
}

// SaveSettings stores new settings. They apply to what happens from now on:
// a class that is already in the list keeps its folder and its quality.
func (s *Service) SaveSettings(st settings.Settings) error {
	if st.CookieFile != "" {
		if _, err := app.LoadCookies(st.CookieFile); err != nil {
			return fmt.Errorf("%s is no cookies file: %w", filepath.Base(st.CookieFile), err)
		}
	}
	if st.FFmpegPath != "" {
		if _, err := desktop.FindFFmpeg(st.FFmpegPath, s.appDir); err != nil {
			return err
		}
	}
	return s.changeSettings(func(cur *settings.Settings) { *cur = st })
}

// changeSettings changes the settings, checks them and saves them.
func (s *Service) changeSettings(change func(*settings.Settings)) error {
	s.mu.Lock()
	old := s.settings
	st := old
	change(&st)
	s.mu.Unlock()

	if err := st.Validate(); err != nil {
		return err
	}
	if st.StartWithWindows != old.StartWithWindows {
		if err := setStartWithWindows(st.StartWithWindows); err != nil {
			return err
		}
	}
	if err := st.Save(); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings, s.settingsProblem = st, ""
	s.mu.Unlock()
	s.limiter.SetRate(st.SpeedLimit)
	s.queue.SetSchedule(st.Window())
	s.dirty.Store(true)
	return nil
}

// OpenExternal opens a web address in the default browser. The page only
// offers links to ffmpeg's and the releases' pages, and only web addresses
// pass.
func (s *Service) OpenExternal(url string) error {
	if !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("%q is not a web address this app opens", url)
	}
	return s.app.Browser.OpenURL(url)
}

// OpenLogFolder shows the folder with the app's log in Explorer.
func (s *Service) OpenLogFolder() error {
	dir, err := logDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return s.app.Browser.OpenFile(dir)
}

// WindowFailed records an error the page ran into. The page can't say so
// anywhere else: a windowed program has no console, and a page that failed
// to draw something looks merely stale.
func (s *Service) WindowFailed(message string) {
	s.logLine(app.LevelError, "The window ran into an error: "+message)
	s.mu.Lock()
	s.windowErrors = append(s.windowErrors, message)
	s.mu.Unlock()
}

// whatTheWindowFailedAt lists what the page reported through WindowFailed.
func (s *Service) whatTheWindowFailedAt() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.windowErrors)
}

// Quit stops what is downloading, waiting for it to leave nothing
// half-written behind, and closes the app.
func (s *Service) Quit() {
	s.window.Hide()
	s.shutdown()
	s.app.Quit()
}

// shutdown cancels every job and waits for the running download to stop, for
// at most half a minute.
func (s *Service) shutdown() {
	s.closing.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.queue.Shutdown(ctx); err != nil {
		s.logLine(app.LevelWarn, "A download didn't stop in time; the app is closing anyway")
	}
	// With nothing on its way any more, the list is as the next start finds it.
	s.saveHistory()
}

// showWindow brings the window back, also when it is hidden in the tray, and
// brings the page up to date.
func (s *Service) showWindow() {
	if s.window == nil {
		return
	}
	s.dirty.Store(true)
	s.window.Restore()
	s.window.Show()
	s.window.Focus()
}

// canClose reports whether the window may close for good. With something on
// its way and close-to-tray on, it may not.
func (s *Service) canClose() bool {
	s.mu.Lock()
	toTray := s.settings.CloseToTray
	s.mu.Unlock()
	if !toTray || !s.queue.Busy() {
		return true
	}
	s.logLine(app.LevelInfo, "The window was closed while classes are on their way; the app carries on in the tray")
	return false
}

// hideWhileBusy is what becomes of the window being asked to close. When the
// window may not close for good, the close is cancelled and the window is
// hidden instead: the app carries on in the tray until it is quit from
// there, or the window is opened again. When it may, the list of classes is
// kept on the way out: closing the last window ends the app without its
// shutdown hook running (see main.go).
func hideWhileBusy(svc *Service, window *application.WebviewWindow, event *application.WindowEvent) {
	if svc.canClose() {
		svc.saveHistory()
		return
	}
	event.Cancel()
	window.Hide()
}
