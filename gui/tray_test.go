//go:build windows

package main

import (
	"strings"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/queue"
)

func TestTrayStatus(t *testing.T) {
	job := func(state queue.JobState, waiting bool) queue.JobView {
		v := queue.JobView{State: state, Waiting: waiting}
		if waiting {
			v.Opens = "01:00"
		}
		return v
	}
	cases := []struct {
		name  string
		views []queue.JobView
		speed float64
		want  trayState
	}{
		{"empty", nil, 0, trayState{status: "Nothing downloading"}},
		{"only finished", []queue.JobView{job(queue.JobDone, false), job(queue.JobReady, false)}, 0,
			trayState{status: "Nothing downloading"}},
		{"one running", []queue.JobView{job(queue.JobRunning, false)}, 1.25 * (1 << 20),
			trayState{status: "Downloading 1 class, 1.2 MB/s", canPause: true}},
		{"running and in line", []queue.JobView{job(queue.JobRunning, false), job(queue.JobRunning, false), job(queue.JobQueued, false)}, 0,
			trayState{status: "Downloading 2 classes, 1 more in line", canPause: true}},
		{"about to start", []queue.JobView{job(queue.JobQueued, false)}, 0,
			trayState{status: "1 class about to download", canPause: true}},
		{"everything", []queue.JobView{job(queue.JobRunning, false), job(queue.JobQueued, true), job(queue.JobQueued, true), job(queue.JobPaused, false)}, 900 * 1024,
			trayState{status: "Downloading 1 class, 900 KB/s; 2 classes waiting for the download hours, from 01:00; 1 class paused",
				canPause: true, canResume: true, canStartNow: true}},
		{"only paused", []queue.JobView{job(queue.JobPaused, false), job(queue.JobPaused, false)}, 0,
			trayState{status: "2 classes paused", canResume: true}},
	}
	for _, c := range cases {
		var progress []queue.JobProgress
		if c.speed > 0 {
			progress = []queue.JobProgress{{Speed: c.speed / 2}, {Speed: c.speed / 2}}
		}
		if got := trayStatus(c.views, progress); got != c.want {
			t.Errorf("%s: got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestTrayTooltip(t *testing.T) {
	if got := (trayState{status: "2 classes paused"}).tooltip(); got != "Skillshare Offline\n2 classes paused" {
		t.Errorf("tooltip = %q", got)
	}
	long := trayState{status: strings.Repeat("é", 200)}.tooltip()
	if n := len([]rune(long)); n != 127 || !strings.HasSuffix(long, "…") {
		t.Errorf("a long tooltip has %d characters (%q), want 127 ending in …", n, long[len(long)-8:])
	}
}

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{0: "0 classes", 1: "1 class", 3: "3 classes"} {
		if got := plural(n, "class"); got != want {
			t.Errorf("plural(%d, class) = %q, want %q", n, got, want)
		}
	}
	if got := plural(2, "lesson"); got != "2 lessons" {
		t.Errorf("plural(2, lesson) = %q", got)
	}
}
