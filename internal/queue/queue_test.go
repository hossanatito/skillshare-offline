package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
)

const (
	urlA = "https://www.skillshare.com/en/classes/watercolor-basics/42"
	urlB = "https://www.skillshare.com/en/classes/drawing-from-scratch/43"
)

var testQualities = []cloudflare.Resolution{
	{Name: "1080p", Resolution: "1920x1080", Bandwidth: 5_000_000},
	{Name: "720p", Resolution: "1280x720", Bandwidth: 2_500_000},
	{Name: "360p", Resolution: "640x360", Bandwidth: 800_000},
}

// fakeRun is one call the queue made to Deps.Run, and what it returned.
type fakeRun struct {
	ctx   context.Context
	class *app.Class
	opts  app.Options
	rep   app.Reporter

	result app.Result
	err    error
}

// selected says whether the run was asked for lesson n.
func (r *fakeRun) selected(n int) bool {
	return len(r.opts.Lessons) == 0 || contains(r.opts.Lessons, n)
}

// finishAll is what a run without problems does: every selected lesson ends
// up saved, the ones that were already are counted as such.
func (r *fakeRun) finishAll() {
	for i, lesson := range r.class.Lessons {
		if !r.selected(i + 1) {
			continue
		}
		u := app.LessonUpdate{Number: i + 1, File: filepath.Join(r.class.Dir, lesson.File)}
		if lesson.Exists {
			u.State = app.LessonExists
		} else {
			u.State, u.Resolution = app.LessonDone, "1280x720"
		}
		r.rep.Lesson(u)
		r.result.VideosDone++
		r.result.VideosTotal++
	}
}

// harness is a queue wired to fakes that need no network.
type harness struct {
	t *testing.T
	q *Queue

	mu        sync.Mutex
	clock     time.Time
	loadCalls []string      // where each load looked
	loadGate  chan struct{} // when set, each load waits for it to close
	runs      []*fakeRun
	classes   map[string]*app.Class
	loadErr   error
	defaults  Defaults
	runBody   func(r *fakeRun) // what a run does; nil finishes at once
	checkErr  error
	logLines  []string
	changes   int
	finished  []JobView // what Hooks.Finished was given, in order
}

func newHarness(t *testing.T) *harness {
	h := &harness{
		t:       t,
		classes: map[string]*app.Class{},
		clock:   time.Unix(1_700_000_000, 0),
		defaults: Defaults{
			OutputDir:        "out",
			Quality:          "720p",
			FFmpeg:           `C:\tools\ffmpeg.exe`,
			ParallelVideos:   2,
			ParallelSegments: 4,
		},
	}
	h.q = New(Deps{
		Load: func(_ context.Context, url, outputDir string) (*app.Class, []cloudflare.Resolution, error) {
			h.mu.Lock()
			gate := h.loadGate
			h.mu.Unlock()
			if gate != nil {
				<-gate
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			h.loadCalls = append(h.loadCalls, url+" into "+outputDir)
			return h.classes[url], testQualities, h.loadErr
		},
		Run: func(ctx context.Context, class *app.Class, o app.Options, r app.Reporter) (app.Result, error) {
			run := &fakeRun{ctx: ctx, class: class, opts: o, rep: r}
			h.mu.Lock()
			h.runs = append(h.runs, run)
			body := h.runBody
			h.mu.Unlock()
			if body == nil {
				run.finishAll()
			} else {
				body(run)
			}
			return run.result, run.err
		},
		Defaults: func() Defaults {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.defaults
		},
		Check: func(_ Defaults, _ app.Options) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.checkErr
		},
	}, Hooks{
		Changed: func() {
			h.mu.Lock()
			h.changes++
			h.mu.Unlock()
		},
		Log: func(_ app.Level, msg string) {
			h.mu.Lock()
			h.logLines = append(h.logLines, msg)
			h.mu.Unlock()
		},
		Finished: func(v JobView) {
			h.mu.Lock()
			h.finished = append(h.finished, v)
			h.mu.Unlock()
		},
	})
	h.q.now = func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.clock
	}
	return h
}

// class is a class with n lessons, all with a video; the ones in existing
// are already downloaded.
func class(id int, title string, n int, existing ...int) *app.Class {
	c := &app.Class{
		ID:        id,
		Title:     title,
		Teacher:   "Ada Lovelace",
		NumVideos: n,
		Duration:  "1h 2m",
		Dir:       filepath.Join("out", fmt.Sprintf("[%d] %s", id, title)),
	}
	for i := 1; i <= n; i++ {
		c.Lessons = append(c.Lessons, app.Lesson{
			Number:   i,
			Title:    fmt.Sprintf("Lesson %d", i),
			Duration: "10:00",
			HasVideo: true,
			File:     fmt.Sprintf("%02d. Lesson %d.mp4", i, i),
			Exists:   slices.Contains(existing, i),
		})
	}
	return c
}

func (h *harness) setBody(body func(r *fakeRun)) {
	h.mu.Lock()
	h.runBody = body
	h.mu.Unlock()
}

func (h *harness) failLoading(err error) {
	h.mu.Lock()
	h.loadErr = err
	h.mu.Unlock()
}

// slowLoading makes every load wait until the returned channel is closed.
func (h *harness) slowLoading() (release chan struct{}) {
	release = make(chan struct{})
	h.mu.Lock()
	h.loadGate = release
	h.mu.Unlock()
	h.closeAtEnd(release)
	return release
}

func (h *harness) failChecking(err error) {
	h.mu.Lock()
	h.checkErr = err
	h.mu.Unlock()
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	h.clock = h.clock.Add(d)
	h.mu.Unlock()
}

func (h *harness) loads() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.loadCalls)
}

func (h *harness) runList() []*fakeRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.runs)
}

func (h *harness) logs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.logLines)
}

func (h *harness) changeCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changes
}

// add puts a class in the queue and checks that its details were read.
func (h *harness) add(url string) JobView {
	h.t.Helper()
	view, err := h.q.Add(context.Background(), url)
	if err != nil {
		h.t.Fatalf("Add(%s): %v", url, err)
	}
	return view
}

// waitFor polls the jobs until cond holds.
func (h *harness) waitFor(cond func(views []JobView) bool) []JobView {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		views := h.q.Views()
		if cond(views) {
			return views
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("gave up waiting; the jobs are %+v", views)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// waitForStates polls until the jobs are in those states, in the order they
// were added.
func (h *harness) waitForStates(want ...JobState) []JobView {
	h.t.Helper()
	return h.waitFor(func(views []JobView) bool {
		if len(views) != len(want) {
			return false
		}
		for i, v := range views {
			if v.State != want[i] {
				return false
			}
		}
		return true
	})
}

// wait fails the test if ch doesn't close in time.
func (h *harness) wait(what string, ch <-chan struct{}) {
	h.t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		h.t.Fatalf("gave up waiting for %s", what)
	}
}

// block makes the run of class id wait until release is closed; started is
// closed when that run begins. Release is closed when the test ends, whatever
// happens.
func (h *harness) block(id int) (started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	h.mu.Lock()
	inner := h.runBody
	h.mu.Unlock()
	h.setBody(func(r *fakeRun) {
		if r.class.ID == id {
			close(started)
			<-release
		}
		if inner == nil {
			r.finishAll()
		} else {
			inner(r)
		}
	})
	h.closeAtEnd(release)
	return started, release
}

// closeAtEnd closes ch when the test ends, unless it was closed by then.
func (h *harness) closeAtEnd(ch chan struct{}) {
	h.t.Cleanup(func() {
		select {
		case <-ch:
		default:
			close(ch)
		}
	})
}

// stepper lets a test lead a run step by step. A run's body loops over
// commands with "for do := range commands { do(r) }"; step sends one and
// returns once the run has done it. Closing commands ends the run.
func (h *harness) stepper() (commands chan func(r *fakeRun), step func(do func(r *fakeRun))) {
	commands = make(chan func(r *fakeRun))
	h.t.Cleanup(func() { close(commands) })
	step = func(do func(r *fakeRun)) {
		done := make(chan struct{})
		commands <- func(r *fakeRun) {
			do(r)
			close(done)
		}
		h.wait("the run to do a step", done)
	}
	return commands, step
}

// blockUntilCancelled is like block for a run that stops the way app.Run does
// when its context is cancelled: the lesson it is on goes back to pending and
// the context's error is returned. stopped is closed once that happened.
func (h *harness) blockUntilCancelled(id int) (started, stopped chan struct{}) {
	started, stopped = make(chan struct{}), make(chan struct{})
	h.setBody(func(r *fakeRun) {
		if r.class.ID != id {
			r.finishAll()
			return
		}
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonDownloading})
		close(started)
		<-r.ctx.Done()
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonPending})
		r.err = r.ctx.Err()
		close(stopped)
	})
	return started, stopped
}

func states(views []JobView) []JobState {
	out := make([]JobState, len(views))
	for i, v := range views {
		out[i] = v.State
	}
	return out
}

func selections(v JobView) []bool {
	out := make([]bool, len(v.Lessons))
	for i, l := range v.Lessons {
		out[i] = l.Selected
	}
	return out
}

func lessonStates(v JobView) []string {
	out := make([]string, len(v.Lessons))
	for i, l := range v.Lessons {
		out[i] = l.State
	}
	return out
}

func TestAddLoadsTheClass(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3, 2)

	view := h.add(urlA)

	if view.ID != "1" || view.URL != urlA || view.State != JobReady || view.Error != "" {
		t.Errorf("view = %+v", view)
	}
	if view.ClassID != 42 || view.Title != "Watercolor Basics" || view.Teacher != "Ada Lovelace" ||
		view.NumVideos != 3 || view.Duration != "1h 2m" || view.Dir != filepath.Join("out", "[42] Watercolor Basics") {
		t.Errorf("class details = %+v", view)
	}
	// Lesson 2 is already there, so it is left out.
	if got, want := selections(view), []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}
	if got, want := lessonStates(view), []string{"pending", "exists", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	if got := view.Lessons[0].Title; got != "Lesson 1" {
		t.Errorf("first lesson = %q", got)
	}
	if got, want := view.Selection.Lessons, []int{1, 3}; !slices.Equal(got, want) {
		t.Errorf("selection = %v, want %v", got, want)
	}
	if view.Selection.Quality != "720p" || view.Selection.SkipVideos || view.Selection.SkipResources {
		t.Errorf("selection = %+v, want the settings' quality and everything downloaded", view.Selection)
	}
	// The counts are over the selected lessons.
	if view.LessonsDone != 1 || view.LessonsFailed != 0 || view.LessonsRemaining != 2 {
		t.Errorf("done %d, failed %d, remaining %d; want 1, 0, 2", view.LessonsDone, view.LessonsFailed, view.LessonsRemaining)
	}
	// The qualities the class offers, best first.
	if len(view.Qualities) != 3 || view.Qualities[0] != (QualityView{Name: "1080p", Resolution: "1920x1080", Bandwidth: 5_000_000}) {
		t.Errorf("qualities = %+v", view.Qualities)
	}
	if view.Lessons[0].BytesTotal != -1 {
		t.Errorf("BytesTotal before a run = %d, want -1 (unknown)", view.Lessons[0].BytesTotal)
	}
	if h.q.Busy() {
		t.Error("a job that waits to be started is not busy")
	}
	// The class was looked for in the output folder of the settings.
	if len(h.loads()) != 1 || h.loads()[0] != urlA+" into out" {
		t.Errorf("loads = %v, want [%s into out]", h.loads(), urlA)
	}
	// The window hears of the job before its details are known, and again
	// once they are.
	if h.changeCount() != 2 {
		t.Errorf("Changed was called %d times, want 2", h.changeCount())
	}
}

func TestAddLeavesOutLessonsWithoutVideo(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlA].Lessons[1].HasVideo = false

	view := h.add(urlA)

	if got, want := selections(view), []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}
	if got, want := lessonStates(view), []string{"pending", "novideo", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	if got, want := view.Selection.Lessons, []int{1, 3}; !slices.Equal(got, want) {
		t.Errorf("selection = %v, want %v", got, want)
	}
}

func TestAddRejectsBadURLsAndDuplicates(t *testing.T) {
	h := newHarness(t)

	_, err := h.q.Add(context.Background(), "  https://example.com/  ")
	if err == nil || !strings.Contains(err.Error(), "invalid course URL") {
		t.Errorf("Add with a URL that is not a class page gave %v", err)
	}
	if views := h.q.Views(); len(views) != 0 {
		t.Errorf("a URL that is not a class page left a job behind: %+v", views)
	}

	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.add(urlA)

	// The same class under another name is the same class.
	_, err = h.q.Add(context.Background(), "https://www.skillshare.com/en/classes/another-name/42")
	if !errors.Is(err, ErrDuplicate) {
		t.Errorf("adding the class again gave %v, want ErrDuplicate", err)
	}
	if views := h.q.Views(); len(views) != 1 {
		t.Errorf("%d jobs, want 1", len(views))
	}
}

func TestAddKeepsTheJobWhenLoadingFails(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.failLoading(errors.New("class not found (ID: 42)"))

	view, err := h.q.Add(context.Background(), urlA)
	if err == nil {
		t.Fatal("Add should say what went wrong")
	}
	if view.State != JobFailed || view.Error != "class not found (ID: 42)" || view.URL != urlA {
		t.Errorf("view = %+v", view)
	}
	// The window gets empty lists rather than nothing, which it would trip over.
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"lessons":[]`, `"resources":[]`, `"qualities":[]`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("a job without a class goes out as %s, without %s", data, want)
		}
	}

	// Starting it tries again.
	h.failLoading(nil)
	if err := h.q.Start(view.ID); err != nil {
		t.Fatal(err)
	}
	got := h.waitForStates(JobDone)[0]
	if len(got.Lessons) != 3 || got.Error != "" {
		t.Errorf("after the retry: %+v", got)
	}
	if len(h.runList()) != 1 {
		t.Errorf("%d runs, want 1", len(h.runList()))
	}
}

func TestAddTakesTheSettingsAtLoadTime(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)

	// A new default quality applies to the next class, not to one already loaded.
	h.mu.Lock()
	h.defaults = Defaults{OutputDir: "elsewhere", Quality: "480p", FFmpeg: `C:\tools\ffmpeg.exe`, ParallelVideos: 1, ParallelSegments: 2}
	h.mu.Unlock()
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	b := h.add(urlB)

	if a.Selection.Quality != "720p" || b.Selection.Quality != "480p" {
		t.Errorf("qualities = %q and %q, want 720p and 480p", a.Selection.Quality, b.Selection.Quality)
	}
	if len(h.loads()) != 2 || h.loads()[1] != urlB+" into elsewhere" {
		t.Errorf("loads = %v, want the second to be [%s into elsewhere]", h.loads(), urlB)
	}

	// The numbers of the settings at start time are what the run gets.
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone, JobReady)
	runs := h.runList()
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	o := runs[0].opts
	if o.ParallelVideos != 1 || o.ParallelSegments != 2 || o.FFmpeg != `C:\tools\ffmpeg.exe` || o.Quality != "720p" {
		t.Errorf("run options = %+v", o)
	}
}

func TestConfigureChangesWhatIsDownloaded(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3, 2)
	a := h.add(urlA)

	view, err := h.q.Configure(a.ID, Selection{Quality: "1080p", SkipResources: true, Lessons: []int{3}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := selections(view), []bool{false, false, true}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}
	if sel := view.Selection; sel.Quality != "1080p" || !sel.SkipResources || sel.SkipVideos || !slices.Equal(sel.Lessons, []int{3}) {
		t.Errorf("selection = %+v", sel)
	}
	if view.LessonsDone != 1 || view.LessonsRemaining != 1 {
		t.Errorf("done %d, remaining %d; want 1 (the one that is already there) and 1", view.LessonsDone, view.LessonsRemaining)
	}

	// No list means every lesson.
	view, err = h.q.Configure(a.ID, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := selections(view), []bool{true, true, true}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}
	if view.LessonsDone != 1 || view.LessonsRemaining != 2 {
		t.Errorf("done %d, remaining %d; want 1 and 2", view.LessonsDone, view.LessonsRemaining)
	}

	// What can't be set.
	for name, tc := range map[string]struct {
		id   string
		sel  Selection
		want error
	}{
		"no lesson":      {a.ID, Selection{Lessons: []int{}}, ErrNoLessons},
		"not in class":   {a.ID, Selection{Lessons: []int{4}}, nil},
		"number 0":       {a.ID, Selection{Lessons: []int{0}}, nil},
		"unknown id":     {"9", Selection{}, ErrNotFound},
		"unknown name":   {a.ID, Selection{Quality: "ultra"}, nil},
		"above the best": {a.ID, Selection{Quality: "4k"}, nil},
	} {
		_, err := h.q.Configure(tc.id, tc.sel)
		switch {
		case tc.want == nil && err == nil:
			t.Errorf("%s: expected an error", name)
		case tc.want != nil && !errors.Is(err, tc.want):
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
		if tc.want != nil {
			continue
		}
		// A refused change changes nothing.
		if got, want := selections(h.q.Views()[0]), []bool{true, true, true}; !slices.Equal(got, want) {
			t.Errorf("%s: selected = %v, want %v", name, got, want)
		}
	}

	// A running job can't be changed.
	started, release := h.block(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)
	if _, err := h.q.Configure(a.ID, Selection{Lessons: []int{1}}); !errors.Is(err, ErrRunning) {
		t.Errorf("configuring a running job gave %v, want ErrRunning", err)
	}
	close(release)
	h.waitForStates(JobDone)
}

// Without ffmpeg no video can be saved, so a class is asked for its resources
// alone: no lesson ticked and the videos left out.
func TestConfigureGetsTheResourcesAlone(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3, 2)
	h.setBody(func(*fakeRun) {}) // resources only: no lesson is reported
	a := h.add(urlA)

	view, err := h.q.Configure(a.ID, Selection{Lessons: []int{}, SkipVideos: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := selections(view), []bool{false, false, false}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	done := h.waitForStates(JobDone)[0]
	if done.LessonsRemaining != 0 {
		t.Errorf("%d lessons are still to do after a run that asked for none", done.LessonsRemaining)
	}
	runs := h.runList()
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	if o := runs[0].opts; !o.SkipVideos || len(o.Lessons) != 0 {
		t.Errorf("the run was asked for videos: %+v", o)
	}
}

func TestConfigureNeedsTheClassDetails(t *testing.T) {
	h := newHarness(t)
	h.failLoading(errors.New("offline"))
	view, _ := h.q.Add(context.Background(), urlA)

	if _, err := h.q.Configure(view.ID, Selection{Lessons: []int{1}}); !errors.Is(err, ErrNotLoaded) {
		t.Errorf("got %v, want ErrNotLoaded", err)
	}
}

func TestALoadingJobCanBeRemoved(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	release := h.slowLoading()

	added := make(chan struct{})
	go func() {
		_, _ = h.q.Add(context.Background(), urlA)
		close(added)
	}()
	v := h.waitFor(func(views []JobView) bool { return len(views) == 1 && views[0].State == JobLoading })[0]
	if v.Title != "" || len(v.Lessons) != 0 {
		t.Errorf("a job whose details are being read shows a class already: %+v", v)
	}
	if v.URL != urlA {
		t.Errorf("the job doesn't say which class it is for: %+v", v)
	}
	if !h.q.Busy() {
		t.Error("a job that is loading is busy")
	}

	if err := h.q.Remove(v.ID); err != nil {
		t.Fatalf("removing a job that is still loading gave %v", err)
	}
	if views := h.q.Views(); len(views) != 0 {
		t.Errorf("%d jobs left, want none", len(views))
	}
	if h.q.Busy() {
		t.Error("nothing is on its way, so the queue is not busy")
	}

	// The details still arrive, but the class stays out of the list.
	close(release)
	h.wait("Add to return", added)
	if views := h.q.Views(); len(views) != 0 {
		t.Errorf("%d jobs came back with the details, want none", len(views))
	}
	if _, err := h.q.Configure(v.ID, Selection{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("configuring the removed job gave %v, want ErrNotFound", err)
	}
}

func TestRemoveKeepsRunningJobs(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	started, release := h.block(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)

	if err := h.q.Remove(a.ID); !errors.Is(err, ErrRunning) {
		t.Errorf("removing a running job gave %v, want ErrRunning", err)
	}
	if err := h.q.Remove("9"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing an unknown job gave %v, want ErrNotFound", err)
	}
	if views := h.q.Views(); len(views) != 1 {
		t.Errorf("%d jobs, want 1", len(views))
	}

	close(release)
	h.waitForStates(JobDone)
	if err := h.q.Remove(a.ID); err != nil {
		t.Errorf("removing a finished job gave %v", err)
	}
	if views := h.q.Views(); len(views) != 0 {
		t.Errorf("%d jobs left, want none", len(views))
	}

	// With the job gone the class can be added again.
	h.add(urlA)
	if views := h.q.Views(); len(views) != 1 {
		t.Errorf("%d jobs, want 1", len(views))
	}
}

func TestStartReportsAnUnknownJobAndStartsTheOthers(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)

	err := h.q.Start("9", a.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
	if got := states(h.waitForStates(JobDone)); !slices.Equal(got, []JobState{JobDone}) {
		t.Errorf("states = %v, want [done]", got)
	}
	if h.q.Busy() {
		t.Error("a finished job is not busy")
	}
	if err := h.q.Start(a.ID); err != nil {
		t.Errorf("starting a finished job again gave %v", err)
	}
	// Nothing is left to do, so it is over at once, with the same lessons.
	got := h.waitForStates(JobDone)[0]
	if got.LessonsDone != 3 || got.LessonsRemaining != 0 {
		t.Errorf("done %d, remaining %d; want 3 and 0", got.LessonsDone, got.LessonsRemaining)
	}
}

func TestFinishedIsToldOnceARunIsOver(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a := h.add(urlA)
	b := h.add(urlB)

	h.mu.Lock()
	if len(h.finished) != 0 {
		t.Errorf("reading a class told Finished %d times, want none", len(h.finished))
	}
	h.mu.Unlock()

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone, JobReady)
	h.failChecking(errors.New("ffmpeg is missing"))
	if err := h.q.Start(b.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone, JobFailed)

	// Finished is told just after the state changes; give it the moment.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		h.mu.Lock()
		n := len(h.finished)
		h.mu.Unlock()
		if n >= 2 {
			break
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.finished) != 2 {
		t.Fatalf("Finished was told %d times, want 2", len(h.finished))
	}
	if got := h.finished[0]; got.ID != a.ID || got.State != JobDone || got.Title != "Watercolor Basics" || got.LessonsDone != 3 {
		t.Errorf("first = %s %s %q with %d done, want %s done \"Watercolor Basics\" with 3", got.ID, got.State, got.Title, got.LessonsDone, a.ID)
	}
	if got := h.finished[1]; got.ID != b.ID || got.State != JobFailed || got.Error == "" {
		t.Errorf("second = %s %s %q, want %s failed with the error", got.ID, got.State, got.Error, b.ID)
	}
}
