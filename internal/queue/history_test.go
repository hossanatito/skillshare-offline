package queue

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
)

// urlC is a third class, for a list with more than two.
const urlC = "https://www.skillshare.com/en/classes/hand-lettering/44"

// kept is what a queue keeps of its list, as the file has it.
func kept(t *testing.T, q *Queue) Saved {
	t.Helper()
	data, err := json.Marshal(q.Saved())
	if err != nil {
		t.Fatal(err)
	}
	var saved Saved
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("what was kept is no list: %v", err)
	}
	return saved
}

func TestRestorePutsTheListBack(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3, 2)
	a := h.add(urlA)
	if err := h.q.SetCollapsed(a.ID, true); err != nil {
		t.Fatal(err)
	}
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	b := h.add(urlB)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	before := h.waitForStates(JobDone, JobDone)

	// The next start: a queue that has nothing yet.
	next := newHarness(t)
	if err := next.q.Restore(kept(t, h.q)); err != nil {
		t.Fatal(err)
	}
	after := next.q.Views()
	if !reflect.DeepEqual(after, before) {
		t.Errorf("the list came back as\n%+v\nwant\n%+v", after, before)
	}
	// The numbers start over, and a class that is back can't be added again.
	next.classes[urlC] = class(44, "Hand Lettering", 1)
	if got := next.add(urlC).ID; got != "3" {
		t.Errorf("the third class got the ID %q, want 3", got)
	}
	if _, err := next.q.Add(context.Background(), urlA); !errors.Is(err, ErrDuplicate) {
		t.Errorf("adding a class that is back gave %v, want ErrDuplicate", err)
	}
}

func TestRestoreOfWhatWasOnItsWay(t *testing.T) {
	saved := Saved{Jobs: []JobView{
		{ID: "1", URL: urlA, State: JobRunning, ClassID: 42, Title: "Watercolor Basics", Dir: "out"},
		{ID: "2", URL: urlB, State: JobQueued},
		{ID: "3", URL: urlC, State: JobLoading},
		// No class page, and one that is in the list already.
		{ID: "4", URL: "https://example.com/", State: JobDone},
		{ID: "5", URL: "https://www.skillshare.com/en/classes/another-name/42", State: JobDone},
	}}
	running := &saved.Jobs[0]
	running.Lessons = []LessonView{
		{Number: 1, Title: "One", HasVideo: true, State: "done", Resolution: "1280x720"},
		{Number: 2, Title: "Two", HasVideo: true, State: "downloading", BytesDone: 50, BytesTotal: 100, Phase: "video"},
		{Number: 3, Title: "Three", HasVideo: true, State: "pending"},
		{Number: 4, Title: "Four", HasVideo: true, State: "something else"},
	}
	running.Resources = []ResourceView{
		{Name: "Project Guide", State: "done"},
		{Name: "brushes.zip", State: "downloading"},
		{Name: "notes.pdf", State: "failed", Error: "404 Not Found"},
	}

	h := newHarness(t)
	if err := h.q.Restore(saved); err != nil {
		t.Fatal(err)
	}
	views := h.q.Views()
	if len(views) != 3 {
		t.Fatalf("%d classes came back, want 3: %+v", len(views), views)
	}
	// What was on its way comes back paused, to carry on from its pieces.
	if got, want := states(views), []JobState{JobPaused, JobPaused, JobFailed}; !slices.Equal(got, want) {
		t.Errorf("states = %v, want %v", got, want)
	}
	// The class that was on its way shows what was known of it, settled.
	if got, want := lessonStates(views[0]), []string{"done", "pending", "pending", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	if l := views[0].Lessons[0]; l.Resolution != "1280x720" {
		t.Errorf("the saved resolution of the first lesson = %q, want it kept", l.Resolution)
	}
	if l := views[0].Lessons[1]; l.BytesDone != 0 || l.BytesTotal != -1 || l.Phase != "" {
		t.Errorf("the lesson that was downloading came back with progress: %+v", l)
	}
	if got, want := views[0].Title, "Watercolor Basics"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got, want := views[0].Resources, []ResourceView{{Name: "Project Guide", State: "done"}, {Name: "notes.pdf", State: "failed", Error: "404 Not Found"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("resources = %+v, want %+v", got, want)
	}
	// A class whose details were being read has nothing to show but its
	// address, and says why it needs reading again.
	third := views[2]
	if third.URL != urlC || third.Title != "" || len(third.Lessons) != 0 || third.Error == "" {
		t.Errorf("the class that was loading came back as %+v", third)
	}
	// Starting it reads the details.
	h.classes[urlC] = class(44, "Hand Lettering", 1)
	if err := h.q.Start(third.ID); err != nil {
		t.Fatal(err)
	}
	if got := h.waitForStates(JobPaused, JobPaused, JobDone)[2]; got.Title != "Hand Lettering" {
		t.Errorf("after starting it: %+v", got)
	}
}

func TestARestoredClassIsReadAgainBeforeItDownloads(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	// What the user picked for the class.
	if _, err := h.q.Configure(a.ID, Selection{Quality: "1080p", Lessons: []int{1, 3}}); err != nil {
		t.Fatal(err)
	}
	saved := kept(t, h.q)

	next := newHarness(t)
	fresh := class(42, "Watercolor Basics", 3)
	next.classes[urlA] = fresh
	// The settings moved on since: another folder and another quality.
	next.mu.Lock()
	next.defaults = Defaults{OutputDir: "elsewhere", Quality: "480p", ParallelVideos: 2, ParallelSegments: 4}
	next.mu.Unlock()
	if err := next.q.Restore(saved); err != nil {
		t.Fatal(err)
	}
	next.mu.Lock()
	shown := next.q.jobs[0].Class
	next.mu.Unlock()
	if shown == nil || shown.Title != "Watercolor Basics" {
		t.Fatalf("the class is not shown before its details were read: %+v", shown)
	}
	view := next.q.Views()[0]
	if got, want := selections(view), []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("selected = %v, want %v", got, want)
	}

	if err := next.q.Start(view.ID); err != nil {
		t.Fatal(err)
	}
	next.waitForStates(JobDone)
	// Read again, into the folder the class was given.
	if got, want := next.loads(), []string{urlA + " into out"}; !slices.Equal(got, want) {
		t.Errorf("loads = %v, want %v", got, want)
	}
	runs := next.runList()
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	if runs[0].class != fresh {
		t.Errorf("the run got the class as it was kept, not as it was read again")
	}
	if o := runs[0].opts; o.Quality != "1080p" || !slices.Equal(o.Lessons, []int{1, 3}) {
		t.Errorf("run options = %+v, want the 1080p and lessons 1 and 3 that were picked", o)
	}

	// When the details can't be read, the class stays as it was known, and
	// the next start reads again.
	offline := newHarness(t)
	offline.failLoading(errors.New("offline"))
	if err := offline.q.Restore(saved); err != nil {
		t.Fatal(err)
	}
	if err := offline.q.Start("1"); err != nil {
		t.Fatal(err)
	}
	failed := offline.waitForStates(JobFailed)[0]
	if failed.Title != "Watercolor Basics" || failed.Error != "offline" {
		t.Errorf("a class whose details can't be read shows as %+v", failed)
	}
	offline.mu.Lock()
	triesAgain := offline.q.jobs[0].restored
	offline.mu.Unlock()
	if !triesAgain {
		t.Error("the class is taken for read although reading it failed")
	}
	offline.classes[urlA] = fresh
	offline.failLoading(nil)
	if err := offline.q.Start("1"); err != nil {
		t.Fatal(err)
	}
	offline.waitForStates(JobDone)
}

func TestClearKeepsBusyJobs(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	h.classes[urlC] = class(44, "Hand Lettering", 1)
	a, b := h.add(urlA), h.add(urlB)
	started, release := h.block(42)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)
	before := h.changeCount()

	// A class on its way and one in line stay.
	if err := h.q.Clear(); !errors.Is(err, ErrRunning) {
		t.Errorf("Clear with classes on their way gave %v, want ErrRunning", err)
	}
	if got, want := states(h.q.Views()), []JobState{JobRunning, JobQueued}; !slices.Equal(got, want) {
		t.Errorf("states = %v, want %v", got, want)
	}
	if h.changeCount() != before {
		t.Errorf("Changed was called %d times for a list that stayed the same", h.changeCount()-before)
	}

	// One that waits to be started goes while the others are on their way.
	h.add(urlC)
	if err := h.q.Clear(); !errors.Is(err, ErrRunning) {
		t.Errorf("Clear with a class on its way gave %v, want ErrRunning", err)
	}
	if got, want := states(h.q.Views()), []JobState{JobRunning, JobQueued}; !slices.Equal(got, want) {
		t.Errorf("states = %v, want %v", got, want)
	}

	close(release)
	h.waitForStates(JobDone, JobDone)
	if err := h.q.Clear(); err != nil {
		t.Errorf("Clear with nothing on its way gave %v", err)
	}
	if views := h.q.Views(); len(views) != 0 {
		t.Errorf("%d classes left, want none: %+v", len(views), views)
	}
	// Nothing left is nothing to say.
	if err := h.q.Clear(); err != nil {
		t.Errorf("Clear of an empty list gave %v", err)
	}
	// With the list empty the classes can be added again.
	h.add(urlA)
	if views := h.q.Views(); len(views) != 1 {
		t.Errorf("%d classes, want 1", len(views))
	}
}

func TestSetCollapsed(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	before := h.changeCount()

	if err := h.q.SetCollapsed(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if !h.q.Views()[0].Collapsed {
		t.Error("the class is not shown as collapsed")
	}
	if h.changeCount() != before+1 {
		t.Errorf("Changed was called %d times, want once", h.changeCount()-before)
	}
	// Saying it again is no change.
	if err := h.q.SetCollapsed(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if h.changeCount() != before+1 {
		t.Errorf("Changed was called %d times for a class that stayed as it was", h.changeCount()-before)
	}
	if err := h.q.SetCollapsed(a.ID, false); err != nil {
		t.Fatal(err)
	}
	if h.q.Views()[0].Collapsed {
		t.Error("the class is still shown as collapsed")
	}
	if err := h.q.SetCollapsed("9", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown class gave %v, want ErrNotFound", err)
	}
}
