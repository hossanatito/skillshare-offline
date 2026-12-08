//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// eventReveal asks the page to show one class: the one whose notification
// was clicked. It carries the class' ID.
const eventReveal = "reveal"

// notifier is Wails' notification service behind a guard. Windows has to
// register the app before it can show a notification; if it won't, the app
// starts all the same, without notifications, and the log says why.
type notifier struct {
	service *notifications.NotificationService
	ok      atomic.Bool
}

func newNotifier() *notifier {
	return &notifier{service: notifications.New()}
}

// ServiceName names the service for Wails.
func (n *notifier) ServiceName() string { return "notifications" }

// ServiceStartup registers the app with Windows for notifications.
func (n *notifier) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if err := n.service.ServiceStartup(ctx, options); err != nil {
		log.Printf("Notifications are off: Windows didn't register the app for them: %v", err)
		return nil
	}
	n.ok.Store(true)
	return nil
}

// ServiceShutdown lets the notification service tidy up.
func (n *notifier) ServiceShutdown() error {
	if !n.ok.Load() {
		return nil
	}
	return n.service.ServiceShutdown()
}

// onClick calls back with the ID of the class whose notification was clicked.
func (n *notifier) onClick(callback func(id string)) {
	n.service.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error != nil {
			log.Printf("A notification answered with an error: %v", result.Error)
			return
		}
		callback(result.Response.ID)
	})
}

// send shows a notification about a class.
func (n *notifier) send(id, title, body string) error {
	if !n.ok.Load() {
		return nil
	}
	return n.service.SendNotification(notifications.NotificationOptions{ID: id, Title: title, Body: body})
}

// finished is told when a class' run is over, and says so in a notification
// unless the user is looking at the window anyway, has turned them off, or
// is quitting the app.
func (s *Service) finished(job queue.JobView) {
	s.mu.Lock()
	on := s.settings.Notify
	s.mu.Unlock()
	if !on || s.notes == nil || s.window == nil || s.closing.Load() {
		return
	}
	if s.window.IsVisible() && s.window.IsFocused() {
		return
	}
	title, body := finishedNote(job)
	if err := s.notes.send(job.ID, title, body); err != nil {
		s.logLine(app.LevelWarn, "Could not show a notification: "+err.Error())
	}
}

// reveal brings the window up on the class whose notification was clicked.
func (s *Service) reveal(id string) {
	s.showWindow()
	s.emit(eventReveal, id)
}

// finishedNote is what the notification for a finished run says.
func finishedNote(job queue.JobView) (title, body string) {
	name := job.Title
	if name == "" {
		name = job.URL
	}
	lessons := 0
	for _, l := range job.Lessons {
		if l.HasVideo {
			lessons++
		}
	}
	switch {
	case job.State == queue.JobFailed:
		return "A class couldn't be downloaded", fmt.Sprintf("%s: %s", name, job.Error)
	case job.State == queue.JobCancelled:
		return "Download stopped", fmt.Sprintf("%s: %d of %s saved.", name, job.LessonsDone, plural(lessons, "lesson"))
	case job.LessonsFailed > 0 || job.ResourcesFailed > 0:
		return "Class downloaded, with problems", fmt.Sprintf("%s: %s saved, %s failed.", name,
			plural(job.LessonsDone, "lesson"), plural(job.LessonsFailed+job.ResourcesFailed, "file"))
	default:
		return "Class downloaded", fmt.Sprintf("%s: %s saved, ready to watch offline.", name, plural(job.LessonsDone, "lesson"))
	}
}

// plural is a count with its word: "1 lesson", "3 lessons", "2 classes".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "s") {
		return fmt.Sprintf("%d %ses", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
