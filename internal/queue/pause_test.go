package queue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
)

// setClock sets the harness clock to a time of day, in local time.
func (h *harness) setClock(hour, minute int) {
	h.mu.Lock()
	h.clock = time.Date(2026, 3, 10, hour, minute, 0, 0, time.Local)
	h.mu.Unlock()
}

// quickSchedule makes the queue look at the clock often, for the test.
func (h *harness) quickSchedule() {
	h.q.every = 2 * time.Millisecond
}

func finishedCount(h *harness) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.finished)
}

func TestPauseStopsARunAndStartCarriesOn(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	a := h.add(urlA)
	started, stopped := h.blockUntilCancelled(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to start", started)
	if err := h.q.Pause(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to stop", stopped)
	h.waitForStates(JobPaused)
	run := h.runList()[0]
	if cause := context.Cause(run.ctx); !errors.Is(cause, cloudflare.ErrPaused) {
		t.Errorf("the run was stopped with %v, want ErrPaused", cause)
	}
	if n := finishedCount(h); n != 0 {
		t.Errorf("a paused class was reported finished %d times", n)
	}

	h.setBody(nil)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone)
	if n := len(h.runList()); n != 2 {
		t.Errorf("%d runs, want 2", n)
	}
}

func TestPauseHoldsBackAQueuedClass(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	h.classes[urlB] = class(43, "Drawing From Scratch", 1)
	a, b := h.add(urlA), h.add(urlB)
	started, release := h.block(42)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the first run", started)
	if err := h.q.Pause(b.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	h.waitForStates(JobDone, JobPaused)
	if n := len(h.runList()); n != 1 {
		t.Errorf("%d runs, want only the first class'", n)
	}
	if err := h.q.Remove(b.ID); err != nil {
		t.Errorf("removing a paused class: %v", err)
	}
}

func TestPauseAllAndResumeAll(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	h.classes[urlB] = class(43, "Drawing From Scratch", 1)
	a, b := h.add(urlA), h.add(urlB)
	started, stopped := h.blockUntilCancelled(42)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the first run", started)
	h.q.PauseAll()
	h.wait("the run to stop", stopped)
	h.waitForStates(JobPaused, JobPaused)

	h.setBody(nil)
	h.q.ResumeAll()
	h.waitForStates(JobDone, JobDone)
}

func TestCancelOfAPausedClassThrowsItsPiecesAway(t *testing.T) {
	h := newHarness(t)
	c := class(42, "Watercolor Basics", 1)
	c.Dir = t.TempDir()
	h.classes[urlA] = c
	pieces := filepath.Join(c.Dir, ".segments_01. Lesson 1.mp4")
	if err := os.MkdirAll(pieces, 0o755); err != nil {
		t.Fatal(err)
	}
	a := h.add(urlA)
	started, stopped := h.blockUntilCancelled(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run", started)
	if err := h.q.Pause(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to stop", stopped)
	h.waitForStates(JobPaused)
	if _, err := os.Stat(pieces); err != nil {
		t.Fatalf("pausing lost the pieces: %v", err)
	}
	if err := h.q.Cancel(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobCancelled)
	if _, err := os.Stat(pieces); !os.IsNotExist(err) {
		t.Errorf("the pieces are still there after cancelling: %v", err)
	}
}

func TestAClassWaitsForTheWindow(t *testing.T) {
	h := newHarness(t)
	h.quickSchedule()
	h.setClock(12, 0)
	h.q.SetSchedule(&Window{Start: time.Hour, End: 7 * time.Hour})
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	a := h.add(urlA)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	views := h.waitFor(func(v []JobView) bool { return v[0].Waiting })
	if views[0].State != JobQueued || views[0].Opens != "01:00" {
		t.Errorf("a waiting class shows %s, opens %q; want queued, 01:00", views[0].State, views[0].Opens)
	}
	time.Sleep(20 * time.Millisecond)
	if n := len(h.runList()); n != 0 {
		t.Fatalf("%d runs before the window opened", n)
	}
	if !h.q.Busy() {
		t.Error("a waiting class doesn't count as busy")
	}

	h.advance(13 * time.Hour) // 01:00 the next day
	views = h.waitForStates(JobDone)
	if views[0].Waiting || views[0].Opens != "" {
		t.Errorf("a finished class still waits: %+v", views[0])
	}
}

func TestStartNowRunsOutsideTheWindow(t *testing.T) {
	h := newHarness(t)
	h.quickSchedule()
	h.setClock(12, 0)
	h.q.SetSchedule(&Window{Start: time.Hour, End: 7 * time.Hour})
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	a := h.add(urlA)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(v []JobView) bool { return v[0].Waiting })
	if err := h.q.StartNow(a.ID); err != nil {
		t.Fatal(err)
	}
	views := h.waitForStates(JobDone)
	if views[0].StartNow {
		t.Error("a finished class keeps its start now")
	}
}

func TestTurningTheScheduleOffStartsWhatWaits(t *testing.T) {
	h := newHarness(t)
	h.quickSchedule()
	h.setClock(12, 0)
	h.q.SetSchedule(&Window{Start: time.Hour, End: 7 * time.Hour})
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	a := h.add(urlA)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(v []JobView) bool { return v[0].Waiting })
	h.q.SetSchedule(nil)
	h.waitForStates(JobDone)
}

func TestTheWindowClosingPausesTheRun(t *testing.T) {
	h := newHarness(t)
	h.quickSchedule()
	h.setClock(6, 59)
	h.q.SetSchedule(&Window{Start: time.Hour, End: 7 * time.Hour})
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	a := h.add(urlA)
	started, stopped := h.blockUntilCancelled(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run", started)
	h.setBody(nil) // what runs when the window opens again
	h.advance(2 * time.Minute)
	h.wait("the run to stop", stopped)
	views := h.waitFor(func(v []JobView) bool { return v[0].State == JobQueued && v[0].Waiting })
	if views[0].Opens != "01:00" {
		t.Errorf("it opens at %q, want 01:00", views[0].Opens)
	}
	if cause := context.Cause(h.runList()[0].ctx); !errors.Is(cause, cloudflare.ErrPaused) {
		t.Errorf("the run was stopped with %v, want ErrPaused", cause)
	}
	if n := finishedCount(h); n != 0 {
		t.Errorf("a class that waits was reported finished %d times", n)
	}

	h.advance(18 * time.Hour) // 01:01 the next day
	h.waitForStates(JobDone)
}

func TestWhatWaitsForTheWindowWaitsAgainAfterARestart(t *testing.T) {
	h := newHarness(t)
	h.quickSchedule()
	h.setClock(12, 0)
	window := &Window{Start: time.Hour, End: 7 * time.Hour}
	h.q.SetSchedule(window)
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	a := h.add(urlA)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(v []JobView) bool { return v[0].Waiting })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.q.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	next := newHarness(t)
	next.quickSchedule()
	next.setClock(12, 0)
	next.q.SetSchedule(window)
	next.classes[urlA] = class(42, "Watercolor Basics", 1)
	if err := next.q.Restore(kept(t, h.q)); err != nil {
		t.Fatal(err)
	}
	next.waitFor(func(v []JobView) bool { return v[0].State == JobQueued && v[0].Waiting })
	next.advance(13 * time.Hour)
	next.waitForStates(JobDone)
}

func TestParseWindow(t *testing.T) {
	w, err := ParseWindow("22:30", " 06:05 ")
	if err != nil {
		t.Fatal(err)
	}
	if w.Start != 22*time.Hour+30*time.Minute || w.End != 6*time.Hour+5*time.Minute {
		t.Errorf("got %v", w)
	}
	if got := w.String(); got != "22:30 to 06:05" {
		t.Errorf("String() = %q", got)
	}
	for _, bad := range []string{"", "7", "24:00", "07:60", "7:5", "ab:cd", "-1:00"} {
		if _, err := ParseWindow(bad, "07:00"); err == nil {
			t.Errorf("%q was taken as a time of day", bad)
		}
	}
}

func TestWindowOpenAndOpens(t *testing.T) {
	day := func(h, m int) time.Time { return time.Date(2026, 3, 10, h, m, 0, 0, time.Local) }
	night := Window{Start: 22 * time.Hour, End: 6 * time.Hour}
	early := Window{Start: time.Hour, End: 7 * time.Hour}
	always := Window{Start: 3 * time.Hour, End: 3 * time.Hour}
	cases := []struct {
		w     Window
		t     time.Time
		open  bool
		opens time.Time
	}{
		{early, day(0, 59), false, day(1, 0)},
		{early, day(1, 0), true, day(1, 0)},
		{early, day(6, 59), true, day(6, 59)},
		{early, day(7, 0), false, day(1, 0).AddDate(0, 0, 1)},
		{night, day(23, 0), true, day(23, 0)},
		{night, day(5, 0), true, day(5, 0)},
		{night, day(6, 0), false, day(22, 0)},
		{night, day(21, 59), false, day(22, 0)},
		{always, day(12, 0), true, day(12, 0)},
	}
	for _, c := range cases {
		if got := c.w.Open(c.t); got != c.open {
			t.Errorf("%v open at %s: %v, want %v", c.w, c.t.Format("15:04"), got, c.open)
		}
		if got := c.w.Opens(c.t); !got.Equal(c.opens) {
			t.Errorf("%v at %s opens %s, want %s", c.w, c.t.Format("15:04"), got, c.opens)
		}
	}
}
