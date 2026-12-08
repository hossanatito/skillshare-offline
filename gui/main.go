//go:build windows

// Command skillshare-dl-gui is the Windows desktop app for skillshare-dl.
// It shares the download code with the command-line tool and only adds a
// window, so nothing here but the shell: the work happens in internal/.
package main

import (
	"embed"
	"log"
	"os"
	"slices"

	"github.com/hossanatito/skillshare-offline/internal/library"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Wails embeds everything in frontend/dist (built by the Taskfile) and serves
// it to the window.
//
//go:embed all:frontend/dist
var assets embed.FS

// icon is the app's icon in Windows' .ico form, as the tray shows it. The
// window's icon is the program's own, which the build adds from the same
// file as a resource.
//
//go:embed build/windows/icon.ico
var icon []byte

// version is set at build time with -ldflags "-X main.version=..."
// (see build/windows/Taskfile.yml); a plain `go build` reports "dev".
var version = "dev"

// singleInstanceID makes a second launch hand over to the running app instead
// of starting another copy that would download into the same folders.
const singleInstanceID = "com.hossanatito.skillshare-offline.gui"

func main() {
	if f, err := openLog(); err == nil {
		defer f.Close()
	} else {
		log.Printf("Can't write a log file: %v", err)
	}
	log.Printf("Skillshare Offline %s is starting", version)

	svc := newService()
	svc.notes = newNotifier()
	// Started by Windows at sign-in: the app waits in the tray.
	hidden := slices.Contains(os.Args[1:], minimizedFlag)
	if svc.settings.StartWithWindows {
		// The app may have moved since it was added; Windows should find it.
		if err := setStartWithWindows(true); err != nil {
			log.Printf("Could not renew starting with Windows: %v", err)
		}
	}
	app := application.New(application.Options{
		Name:        "Skillshare Offline",
		Description: "Skillshare Offline Downloader",
		Services: []application.Service{
			application.NewService(svc),
			application.NewService(svc.notes),
		},
		Assets: application.AssetOptions{
			// The library's player loads saved videos from /media/; the
			// handler only serves files of class folders in the output folder.
			Handler: library.CoverHandler(svc.coverFile, library.Handler(svc.outputDir, application.AssetFileServerFS(assets))),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: singleInstanceID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				log.Print("The app was started again while it runs; showing its window")
				svc.showWindow()
			},
		},
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Skillshare Offline",
		Width:     1180,
		Height:    780,
		MinWidth:  860,
		MinHeight: 560,
		URL:       "/",
		Hidden:    hidden,
	})
	svc.attach(app, window)
	svc.notes.onClick(svc.reveal)
	newTray(app, svc)

	// With classes on their way, closing the window hides it to the tray.
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		hideWhileBusy(svc, window, event)
	})

	// Closing the last window ends the app without coming through here: the
	// window library quits its message loop on its own. So the list of
	// classes is also kept when the window closes for good (see
	// hideWhileBusy); this is the way out through the tray's Quit, and when
	// Windows ends the session.
	// stopped ends the goroutines that run alongside the window before it goes.
	stopped := make(chan struct{})
	app.OnShutdown(func() {
		close(stopped)
		if svc.queue.Busy() {
			// The download takes a moment to stop; don't show a window that
			// answers nothing while it does.
			window.Hide()
		}
		svc.shutdown()
		log.Print("Closed")
	})
	go svc.publish(stopped)
	go svc.checkForUpdate(stopped)
	go svc.keepHistory(stopped)

	if err := app.Run(); err != nil {
		log.Fatalf("Could not start: %v", err)
	}
}

// newTray puts the app in the notification area, where it carries on when the
// window is closed: a click opens the window, and the menu stops everything
// or quits.
func newTray(app *application.App, svc *Service) *application.SystemTray {
	tray := app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip("Skillshare Offline")
	menu := app.NewMenu()
	menu.Add("Open Skillshare Offline").OnClick(func(*application.Context) { svc.showWindow() })
	menu.AddSeparator()
	menu.Add("Pause all downloads").OnClick(func(*application.Context) { svc.queue.PauseAll() })
	menu.Add("Resume all").OnClick(func(*application.Context) { svc.queue.ResumeAll() })
	menu.Add("Stop all downloads").OnClick(func(*application.Context) { svc.queue.CancelAll() })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { svc.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(svc.showWindow)
	return tray
}
