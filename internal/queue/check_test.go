package queue

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// newLessons are the numbers of the lessons a view marks new.
func newLessons(v JobView) []int {
	var out []int
	for _, l := range v.Lessons {
		if l.New {
			out = append(out, l.Number)
		}
	}
	return out
}

func TestCheckFindsANewLessonAndDownloadsOnlyIt(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone)

	// The teacher added a fourth lesson; the first three are on disk.
	h.classes[urlA] = class(42, "Watercolor Basics", 4, 1, 2, 3)
	got := h.q.CheckNew(context.Background(), a.ID)
	if want := []CheckResult{{ID: a.ID, New: 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CheckNew = %+v, want %+v", got, want)
	}
	v := h.q.Views()[0]
	if v.State != JobDone || v.NewLessons != 1 || !reflect.DeepEqual(newLessons(v), []int{4}) {
		t.Errorf("after the check: %s, %d new, new lessons %v; want done, 1, [4]", v.State, v.NewLessons, newLessons(v))
	}
	if !reflect.DeepEqual(v.Selection.Lessons, []int{4}) {
		t.Errorf("ticked %v, want only the new lesson", v.Selection.Lessons)
	}
	if v.Lessons[0].State != "exists" {
		t.Errorf("a saved lesson shows %s, want exists", v.Lessons[0].State)
	}

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitForStates(JobDone)[0]
	runs := h.runList()
	if last := runs[len(runs)-1]; !reflect.DeepEqual(last.opts.Lessons, []int{4}) {
		t.Errorf("the run was asked for %v, want [4]", last.opts.Lessons)
	}
	if v.NewLessons != 0 || newLessons(v) != nil {
		t.Errorf("a saved lesson is still new: %v", newLessons(v))
	}
}

func TestCheckWithNothingNewKeepsWhatWasTicked(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	if _, err := h.q.Configure(a.ID, Selection{Quality: "720p", Lessons: []int{2}}); err != nil {
		t.Fatal(err)
	}
	got := h.q.CheckNew(context.Background(), a.ID)
	if got[0].New != 0 || got[0].Error != "" {
		t.Fatalf("CheckNew = %+v", got)
	}
	v := h.q.Views()[0]
	if v.State != JobReady || !reflect.DeepEqual(v.Selection, Selection{Quality: "720p", Lessons: []int{2}}) {
		t.Errorf("after the check: %s, %+v", v.State, v.Selection)
	}
	if n := len(h.loads()); n != 2 {
		t.Errorf("%d loads, want 2", n)
	}
}

func TestANewLessonStaysNewUntilItIsSaved(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	a := h.add(urlA)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.q.CheckNew(context.Background(), a.ID)
	got := h.q.CheckNew(context.Background(), a.ID)
	if got[0].New != 1 || !reflect.DeepEqual(newLessons(h.q.Views()[0]), []int{3}) {
		t.Errorf("a second look found %d new, marked %v; want 1, [3]", got[0].New, newLessons(h.q.Views()[0]))
	}

	// It is still new after a restart.
	next := newHarness(t)
	if err := next.q.Restore(kept(t, h.q)); err != nil {
		t.Fatal(err)
	}
	if v := next.q.Views()[0]; !reflect.DeepEqual(newLessons(v), []int{3}) || v.NewLessons != 1 {
		t.Errorf("after a restart the new lessons are %v", newLessons(v))
	}
}

func TestCheckLeavesBusyClassesAlone(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 1)
	h.classes[urlB] = class(43, "Drawing From Scratch", 1)
	a, b := h.add(urlA), h.add(urlB)
	started, release := h.block(42)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run", started)
	got := h.q.CheckNew(context.Background(), a.ID, "nope")
	if got[0].Error != ErrRunning.Error() || got[1].Error != ErrNotFound.Error() {
		t.Errorf("CheckNew = %+v", got)
	}
	all := h.q.CheckAll(context.Background())
	if len(all) != 1 || all[0].ID != b.ID {
		t.Errorf("CheckAll looked at %+v, want only the class that isn't running", all)
	}
	close(release)
	h.waitForStates(JobDone, JobReady)
}

func TestACheckThatFailsChangesNothingButSaysSo(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	a := h.add(urlA)
	h.failLoading(errors.New("authentication failed - check your cookies"))
	got := h.q.CheckNew(context.Background(), a.ID)
	if got[0].Error == "" {
		t.Fatal("no error")
	}
	v := h.q.Views()[0]
	if v.State != JobReady || len(v.Lessons) != 2 || v.Checking {
		t.Errorf("after a failed check: %s, %d lessons, checking %v", v.State, len(v.Lessons), v.Checking)
	}
	if v.Error != got[0].Error {
		t.Errorf("the card says %q, want %q", v.Error, got[0].Error)
	}
}

func TestACheckedClassCantBeStartedOrRemovedWhileItIsRead(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	a := h.add(urlA)
	release := h.slowLoading()
	done := make(chan []CheckResult)
	go func() { done <- h.q.CheckNew(context.Background(), a.ID) }()
	h.waitFor(func(v []JobView) bool { return v[0].Checking })
	if !h.q.Busy() {
		t.Error("a class being read isn't busy")
	}
	if err := h.q.Remove(a.ID); !errors.Is(err, ErrRunning) {
		t.Errorf("Remove while checking gave %v", err)
	}
	if _, err := h.q.Configure(a.ID, Selection{}); !errors.Is(err, ErrRunning) {
		t.Errorf("Configure while checking gave %v", err)
	}
	close(release)
	<-done
	if v := h.q.Views()[0]; v.Checking || v.State != JobReady {
		t.Errorf("after the check: %+v", v)
	}
}
