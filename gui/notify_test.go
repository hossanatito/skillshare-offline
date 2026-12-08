//go:build windows

package main

import (
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/queue"
)

func TestFinishedNote(t *testing.T) {
	lessons := []queue.LessonView{{HasVideo: true}, {HasVideo: true}, {HasVideo: true}, {HasVideo: false}}
	for _, c := range []struct {
		name        string
		job         queue.JobView
		title, body string
	}{
		{"all saved",
			queue.JobView{State: queue.JobDone, Title: "Watercolor Basics", Lessons: lessons, LessonsDone: 3},
			"Class downloaded", "Watercolor Basics: 3 lessons saved, ready to watch offline."},
		{"one lesson",
			queue.JobView{State: queue.JobDone, Title: "Hand Lettering", Lessons: lessons[:1], LessonsDone: 1},
			"Class downloaded", "Hand Lettering: 1 lesson saved, ready to watch offline."},
		{"some failed",
			queue.JobView{State: queue.JobDone, Title: "Procreate", Lessons: lessons, LessonsDone: 2, LessonsFailed: 1, ResourcesFailed: 1},
			"Class downloaded, with problems", "Procreate: 2 lessons saved, 2 files failed."},
		{"stopped",
			queue.JobView{State: queue.JobCancelled, Title: "Character Design", Lessons: lessons, LessonsDone: 1},
			"Download stopped", "Character Design: 1 of 3 lessons saved."},
		{"never loaded",
			queue.JobView{State: queue.JobFailed, URL: "https://www.skillshare.com/en/classes/7", Error: "class not found"},
			"A class couldn't be downloaded", "https://www.skillshare.com/en/classes/7: class not found"},
	} {
		title, body := finishedNote(c.job)
		if title != c.title || body != c.body {
			t.Errorf("%s: got %q / %q, want %q / %q", c.name, title, body, c.title, c.body)
		}
	}
}

func TestStartCommandQuotesThePath(t *testing.T) {
	got := startCommand(`C:\Program Files\Skillshare Offline\skillshare-dl-gui.exe`)
	want := `"C:\Program Files\Skillshare Offline\skillshare-dl-gui.exe" --minimized`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
