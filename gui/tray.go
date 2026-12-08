//go:build windows

package main

import (
	"fmt"
	"log"
	"runtime/debug"
	"os"
	"strings"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// eventView asks the page to show one of its views; eventAdd hands it text to
// add, as if it were pasted in the box.
const (
	eventView = "view"
	eventAdd  = "add"
)

// trayMenu is the menu of the app's icon in the notification area. Its first
// line says what is going on, and what can't be done right now is greyed out.
type trayMenu struct {
	tray                                  *application.SystemTray
	status, pause, resume, startNow, stop *application.MenuItem
	shown                                 trayState
}

// newTray puts the app in the notification area, where it carries on when the
// window is closed: a click opens the window, and the menu shows what is going
// on and pauses, resumes or stops everything.
func newTray(app *application.App, svc *Service) *trayMenu {
	t := &trayMenu{tray: app.SystemTray.New()}
	t.tray.SetIcon(icon)
	t.tray.SetTooltip("Skillshare Offline")
	menu := app.NewMenu()
	t.status = menu.Add("Nothing downloading").SetEnabled(false)
	menu.AddSeparator()
	menu.Add("Open Skillshare Offline").OnClick(func(*application.Context) { svc.showWindow() })
	menu.Add("Open library").OnClick(func(*application.Context) { svc.showView("library") })
	menu.Add("Open download folder").OnClick(func(*application.Context) { svc.openOutputDir() })
	menu.Add("Add copied address").OnClick(func(*application.Context) { svc.addCopied() })
	menu.AddSeparator()
	t.pause = menu.Add("Pause all downloads").OnClick(func(*application.Context) { svc.queue.PauseAll() })
	t.resume = menu.Add("Resume paused downloads").OnClick(func(*application.Context) { svc.queue.ResumeAll() })
	t.startNow = menu.Add("Start waiting downloads now").OnClick(func(*application.Context) { svc.startWaitingNow() })
	t.stop = menu.Add("Stop all downloads").OnClick(func(*application.Context) { svc.queue.CancelAll() })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { svc.Quit() })
	t.tray.SetMenu(menu)
	t.tray.OnClick(svc.showWindow)
	// The app isn't running yet, so this is set directly; follow keeps it
	// up to date from now on.
	t.shown = trayState{status: "Nothing downloading"}
	t.pause.SetEnabled(false)
	t.resume.SetEnabled(false)
	t.stop.SetEnabled(false)
	t.startNow.SetEnabled(false)
	return t
}

// follow keeps the menu and the icon's tooltip up to date, also while the
// window is hidden: that is when the tray is all there is to see.
func (t *trayMenu) follow(svc *Service, stop <-chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		t.update(svc)
	}
}

// update brings the tray up to date. Should that ever panic, the tray stays
// as it was and the log says why, rather than the app closing.
func (t *trayMenu) update(svc *Service) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("The tray couldn't be brought up to date: %v\n%s", r, debug.Stack())
		}
	}()
	t.apply(trayStatus(svc.queue.Views(), svc.queue.Progress()))
}

// apply shows st, when it differs from what is shown.
func (t *trayMenu) apply(st trayState) {
	if st == t.shown {
		return
	}
	t.shown = st
	application.InvokeSync(func() {
		t.status.SetLabel(st.status)
		t.pause.SetEnabled(st.canPause)
		t.resume.SetEnabled(st.canResume)
		t.stop.SetEnabled(st.canPause)
		t.startNow.SetEnabled(st.canStartNow)
	})
	t.tray.SetTooltip(st.tooltip())
}

// trayState is what the tray says and offers.
type trayState struct {
	status                           string
	canPause, canResume, canStartNow bool
}

// tooltip is what hovering over the icon shows. Windows cuts tooltips at
// 127 characters.
func (st trayState) tooltip() string {
	tip := "Skillshare Offline\n" + st.status
	if r := []rune(tip); len(r) > 127 {
		tip = string(r[:126]) + "…"
	}
	return tip
}

// trayStatus sums up the list of classes in a line.
func trayStatus(views []queue.JobView, progress []queue.JobProgress) trayState {
	var running, queued, waiting, paused int
	opens := ""
	for _, v := range views {
		switch {
		case v.State == queue.JobRunning:
			running++
		case v.State == queue.JobQueued && v.Waiting:
			waiting++
			if opens == "" {
				opens = v.Opens
			}
		case v.State == queue.JobQueued:
			queued++
		case v.State == queue.JobPaused:
			paused++
		}
	}
	var speed float64
	for _, p := range progress {
		speed += p.Speed
	}

	var parts []string
	if running > 0 {
		line := "Downloading " + plural(running, "class")
		if speed >= 1 {
			line += ", " + rate(speed)
		}
		if queued > 0 {
			line += fmt.Sprintf(", %d more in line", queued)
		}
		parts = append(parts, line)
	} else if queued > 0 {
		parts = append(parts, plural(queued, "class")+" about to download")
	}
	if waiting > 0 {
		line := plural(waiting, "class") + " waiting for the download hours"
		if opens != "" {
			line += ", from " + opens
		}
		parts = append(parts, line)
	}
	if paused > 0 {
		parts = append(parts, plural(paused, "class")+" paused")
	}
	st := trayState{
		status:      strings.Join(parts, "; "),
		canPause:    running+queued+waiting > 0,
		canResume:   paused > 0,
		canStartNow: waiting > 0,
	}
	if st.status == "" {
		st.status = "Nothing downloading"
	}
	return st
}

// rate is a speed for people: "850 KB/s", "1.2 MB/s".
func rate(bytesPerSecond float64) string {
	switch {
	case bytesPerSecond >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", bytesPerSecond/(1<<20))
	case bytesPerSecond >= 1<<10:
		return fmt.Sprintf("%.0f KB/s", bytesPerSecond/(1<<10))
	}
	return fmt.Sprintf("%.0f B/s", bytesPerSecond)
}

// showView brings the window back on one of its views.
func (s *Service) showView(view string) {
	s.showWindow()
	s.emit(eventView, view)
}

// openOutputDir shows the folder classes are saved in, making it first if
// nothing was saved yet.
func (s *Service) openOutputDir() {
	s.mu.Lock()
	dir := s.settings.OutputDir
	s.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.logLine(app.LevelWarn, "The download folder can't be opened: "+err.Error())
		return
	}
	if err := s.app.Browser.OpenFile(dir); err != nil {
		s.logLine(app.LevelWarn, "The download folder can't be opened: "+err.Error())
	}
}

// addCopied adds what was copied, as if it were pasted in the window's box:
// a class, several, or a teacher's profile to pick from.
func (s *Service) addCopied() {
	text, _ := s.app.Clipboard.Text()
	s.showWindow()
	s.emit(eventAdd, text)
}

// startWaitingNow starts the classes waiting for the download hours, without
// waiting.
func (s *Service) startWaitingNow() {
	var ids []string
	for _, v := range s.queue.Views() {
		if v.State == queue.JobQueued && v.Waiting {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) > 0 {
		_ = s.queue.StartNow(ids...)
	}
}
