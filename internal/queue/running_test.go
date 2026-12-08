package queue

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
)

func TestJobsRunOneAtATimeInTheOrderTheyWereAdded(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a, b := h.add(urlA), h.add(urlB)
	startedA, releaseA := h.block(42)
	startedB, releaseB := h.block(43)

	if err := h.q.Start(b.ID, a.ID); err != nil {
		t.Fatal(err)
	}

	// A was added first, so it goes first.
	h.wait("the first run to begin", startedA)
	h.waitFor(func(views []JobView) bool {
		return states(views) != nil && slices.Equal(states(views), []JobState{JobRunning, JobQueued})
	})
	if runs := h.runList(); len(runs) != 1 || runs[0].class.ID != 42 {
		t.Errorf("%d runs began, the first for class %v; want 1, for class 42", len(runs), classIDs(runs))
	}
	if !h.q.Busy() {
		t.Error("jobs on their way are busy")
	}

	close(releaseA)
	h.wait("the second run to begin", startedB)
	// A is through before B begins.
	views := h.q.Views()
	if a, b := views[0], views[1]; a.State != JobDone || a.LessonsDone != 2 || b.State != JobRunning {
		t.Errorf("while B runs: A is %s with %d done, B is %s; want done with 2, running", a.State, a.LessonsDone, b.State)
	}
	runs := h.runList()
	if len(runs) != 2 || runs[1].class.ID != 43 {
		t.Fatalf("%d runs began, for classes %v; want 2, the second for class 43", len(runs), classIDs(runs))
	}
	// B runs with what was selected for it.
	if o := runs[1].opts; !slices.Equal(o.Lessons, []int{1, 2}) || o.Quality != "720p" || o.SkipVideos || o.SkipResources {
		t.Errorf("options of the second run = %+v", o)
	}

	close(releaseB)
	h.waitForStates(JobDone, JobDone)
	if h.q.Busy() {
		t.Error("nothing is on its way, so the queue is not busy")
	}
}

// classIDs lists the classes of the runs, for messages.
func classIDs(runs []*fakeRun) []int {
	ids := make([]int, len(runs))
	for i, r := range runs {
		ids[i] = r.class.ID
	}
	return ids
}

func TestACancelledQueuedJobIsSkipped(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a, b := h.add(urlA), h.add(urlB)
	startedA, releaseA := h.block(42)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the first run to begin", startedA)

	if err := h.q.Cancel(b.ID); err != nil {
		t.Fatal(err)
	}
	if got := states(h.q.Views()); !slices.Equal(got, []JobState{JobRunning, JobCancelled}) {
		t.Errorf("states = %v, want [running cancelled]", got)
	}

	close(releaseA)
	h.waitForStates(JobDone, JobCancelled)
	for _, id := range classIDs(h.runList()) {
		if id == 43 {
			t.Fatal("the cancelled job was run")
		}
	}
	if h.q.Busy() {
		t.Error("nothing is on their way, so the queue is not busy")
	}

	// Starting it again puts it back in line.
	if err := h.q.Start(b.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone, JobDone)
	if got := classIDs(h.runList()); !slices.Equal(got, []int{42, 43}) {
		t.Errorf("runs were for classes %v, want [42 43]", got)
	}
}

func TestCancelRunningJobHandsOverToTheNext(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a, b := h.add(urlA), h.add(urlB)
	startedA, stoppedA := make(chan struct{}), make(chan struct{})
	startedB, releaseB := make(chan struct{}), make(chan struct{})
	// holdA keeps A's run from winding down after the cancel until the test
	// has seen the job while it is still being cancelled.
	holdA := make(chan struct{})
	h.setBody(func(r *fakeRun) {
		if r.class.ID != 42 {
			close(startedB)
			<-releaseB
			r.finishAll()
			return
		}
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonDownloading})
		close(startedA)
		<-r.ctx.Done()
		<-holdA
		// What app.Run reports for a lesson it had to abandon.
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonPending})
		r.err = r.ctx.Err()
		close(stoppedA)
	})
	h.closeAtEnd(releaseB)
	h.closeAtEnd(holdA)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to be on lesson 1", startedA)

	h.q.Cancel(a.ID)
	// Until the run has stopped, the job says so.
	if v := h.q.Views()[0]; v.State != JobRunning || !v.Cancelling {
		t.Errorf("after Cancel: %+v", v)
	}
	if got, want := lessonStates(h.q.Views()[0]), []string{"downloading", "pending", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	close(holdA)

	// A's run returned before B's began.
	h.wait("the next job to start", startedB)
	select {
	case <-stoppedA:
	default:
		t.Fatal("B started while A's run was still going")
	}
	views := h.q.Views()
	if got := states(views); !slices.Equal(got, []JobState{JobCancelled, JobRunning}) {
		t.Errorf("states = %v, want [cancelled running]", got)
	}
	// A is back where it was before the run, ready to be started again.
	if v := views[0]; v.Cancelling || v.Error != "" || v.LessonsDone != 0 || v.LessonsFailed != 0 || v.LessonsRemaining != 3 {
		t.Errorf("the cancelled job = %+v", v)
	}
	if got, want := lessonStates(views[0]), []string{"pending", "pending", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}

	close(releaseB)
	h.waitForStates(JobCancelled, JobDone)
}

func TestCancelAllStopsEveryJob(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a, b := h.add(urlA), h.add(urlB)
	started, _ := h.blockUntilCancelled(42)
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)

	h.q.CancelAll()

	h.waitForStates(JobCancelled, JobCancelled)
	if got := classIDs(h.runList()); !slices.Equal(got, []int{42}) {
		t.Errorf("runs were for classes %v, want only [42]", got)
	}
	if h.q.Busy() {
		t.Error("nothing is on their way, so the queue is not busy")
	}
}

func TestStartAgainRunsOnlyWhatIsLeft(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	startedAgain, release := make(chan struct{}), make(chan struct{})
	var runs int32
	h.setBody(func(r *fakeRun) {
		if atomic.AddInt32(&runs, 1) == 1 {
			// The first run saved lesson 1 and failed lesson 2; lesson 3 never got its turn.
			r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonDone, File: filepath.Join(r.class.Dir, "01. Lesson 1.mp4"), Resolution: "1280x720"})
			r.rep.Lesson(app.LessonUpdate{Number: 2, State: app.LessonFailed, Err: errors.New("segment 3: 503 Service Unavailable")})
			r.rep.Lesson(app.LessonUpdate{Number: 3, State: app.LessonDownloading})
			return
		}
		close(startedAgain)
		<-release
		r.finishAll()
	})
	h.closeAtEnd(release)

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v := h.waitForStates(JobDone)[0]
	if v.LessonsDone != 1 || v.LessonsFailed != 1 || v.LessonsRemaining != 1 {
		t.Errorf("done %d, failed %d, remaining %d; want 1, 1, 1", v.LessonsDone, v.LessonsFailed, v.LessonsRemaining)
	}
	// The lesson that was on when the run ended is not left as downloading.
	if got, want := lessonStates(v), []string{"done", "failed", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	if l := v.Lessons[1]; l.Error != "segment 3: 503 Service Unavailable" {
		t.Errorf("failed lesson = %+v", l)
	}
	if l := v.Lessons[0]; l.Resolution != "1280x720" || l.File != "01. Lesson 1.mp4" {
		t.Errorf("saved lesson = %+v", l)
	}

	// Starting again keeps lesson 1 as it is and gives the others another go.
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the second run to begin", startedAgain)
	v = h.q.Views()[0]
	if v.State != JobRunning || v.LessonsDone != 1 || v.LessonsFailed != 0 || v.LessonsRemaining != 2 {
		t.Errorf("during the second run: %+v", v)
	}
	if got, want := lessonStates(v), []string{"done", "pending", "pending"}; !slices.Equal(got, want) {
		t.Errorf("lesson states = %v, want %v", got, want)
	}
	if l := v.Lessons[1]; l.Error != "" {
		t.Errorf("the old error is still shown: %q", l.Error)
	}

	close(release)
	v = h.waitForStates(JobDone)[0]
	if v.LessonsDone != 3 || v.LessonsFailed != 0 || v.LessonsRemaining != 0 {
		t.Errorf("done %d, failed %d, remaining %d; want 3, 0, 0", v.LessonsDone, v.LessonsFailed, v.LessonsRemaining)
	}
	// Both runs were asked for the same selection.
	for i, run := range h.runList() {
		if got := run.opts.Lessons; !slices.Equal(got, []int{1, 2, 3}) {
			t.Errorf("run %d was asked for %v, want [1 2 3]", i+1, got)
		}
	}
}

func TestAFailedRunCanBeStartedAgain(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	var runs int32
	h.setBody(func(r *fakeRun) {
		if atomic.AddInt32(&runs, 1) > 1 {
			r.finishAll()
			return
		}
		r.err = errors.New(`mkdir "out/[42] Watercolor Basics": access denied`)
	})

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v := h.waitForStates(JobFailed)[0]
	if v.Error != `mkdir "out/[42] Watercolor Basics": access denied` || v.LessonsDone != 0 {
		t.Errorf("after the failed run: %+v", v)
	}

	// Starting again gives it another go and clears the error.
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitForStates(JobDone)[0]
	if v.Error != "" || v.LessonsDone != 3 {
		t.Errorf("after the second run: %+v", v)
	}
	if got := atomic.LoadInt32(&runs); got != 2 {
		t.Errorf("%d runs, want 2", got)
	}
}

func TestAJobIsNotRunWhenItCannotWork(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	h.failChecking(errors.New("ffmpeg was not found; it is needed to save videos"))

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v := h.waitForStates(JobFailed)[0]
	if v.State != JobFailed || v.Error != "ffmpeg was not found; it is needed to save videos" {
		t.Errorf("view = %+v", v)
	}
	if runs := h.runList(); len(runs) != 0 {
		t.Errorf("%d runs began, want none", len(runs))
	}

	// With that solved, it starts.
	h.failChecking(nil)
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitForStates(JobDone)
	if runs := h.runList(); len(runs) != 1 {
		t.Errorf("%d runs began, want 1", len(runs))
	}
}

func TestShutdownWaitsForTheDownloadToStop(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	h.classes[urlB] = class(43, "Drawing From Scratch", 2)
	a, b := h.add(urlA), h.add(urlB)
	started, stopped := make(chan struct{}), make(chan struct{})
	h.setBody(func(r *fakeRun) {
		close(started)
		<-r.ctx.Done()
		time.Sleep(100 * time.Millisecond) // stopping the pieces it is on takes a moment
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonPending})
		r.err = r.ctx.Err()
		close(stopped)
	})
	if err := h.q.Start(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.q.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case <-stopped:
	default:
		t.Fatal("Shutdown returned before the run did")
	}
	// Both are paused, so that the next start can carry on from them.
	if got := states(h.q.Views()); !slices.Equal(got, []JobState{JobPaused, JobPaused}) {
		t.Errorf("states = %v, want [paused paused]", got)
	}
	if got := classIDs(h.runList()); !slices.Equal(got, []int{42}) {
		t.Errorf("runs were for classes %v, want only [42]", got)
	}
	if h.q.Busy() {
		t.Error("a queue that is shut down is not busy")
	}
	if len(h.q.Progress()) != 0 {
		t.Errorf("progress after Shutdown = %+v", h.q.Progress())
	}

	// It takes no more work, and shutting down again is harmless.
	if _, err := h.q.Add(ctx, urlA); !errors.Is(err, ErrClosed) {
		t.Errorf("Add after Shutdown gave %v, want ErrClosed", err)
	}
	if err := h.q.Start(a.ID); !errors.Is(err, ErrClosed) {
		t.Errorf("Start after Shutdown gave %v, want ErrClosed", err)
	}
	if err := h.q.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown twice gave %v", err)
	}
}

func TestShutdownGivesUpWhenTheDownloadDoesNotStopInTime(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	started := make(chan struct{})
	h.setBody(func(r *fakeRun) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		r.err = r.ctx.Err()
	})
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to begin", started)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := h.q.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown gave %v, want %v", err, context.DeadlineExceeded)
	}
	// The run is still going, and ends as paused once it has.
	if !h.q.Busy() {
		t.Error("the run is still going, so the queue is busy")
	}
	h.waitForStates(JobPaused)
}

func TestProgressReportsBytesSpeedAndTimeLeft(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	ready := make(chan struct{})
	steps, step := h.stepper()
	h.setBody(func(r *fakeRun) {
		// Lessons 1 and 2 download at once; lesson 3 waits its turn.
		for _, n := range []int{1, 2} {
			r.rep.Lesson(app.LessonUpdate{Number: n, State: app.LessonDownloading})
		}
		r.rep.Progress(app.Progress{Number: 1, Phase: "video", BytesTotal: 1000})
		r.rep.Progress(app.Progress{Number: 2, Phase: "audio", BytesTotal: 500})
		close(ready)
		for do := range steps {
			do(r)
		}
	})

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to report its first numbers", ready)
	progress := func() JobProgress {
		t.Helper()
		list := h.q.Progress()
		if len(list) != 1 || list[0].ID != a.ID {
			t.Fatalf("progress = %+v, want only job %s", list, a.ID)
		}
		return list[0]
	}

	// Lesson 3 has no size yet and counts as the average of the others.
	p := progress()
	if p.BytesDone != 0 || p.BytesTotal != 2250 || p.Speed != 0 || p.ETA != -1 {
		t.Errorf("at the start: %+v; want 0 of 2250 bytes, no speed, no time left", p)
	}
	want := []LessonProgress{
		{Number: 1, Phase: "video", BytesTotal: 1000},
		{Number: 2, Phase: "audio", BytesTotal: 500},
	}
	if !slices.Equal(p.Lessons, want) {
		t.Errorf("lessons = %+v, want %+v", p.Lessons, want)
	}

	h.advance(4 * time.Second)
	step(func(r *fakeRun) {
		r.rep.Progress(app.Progress{Number: 1, Phase: "video", BytesDone: 400, BytesTotal: 1000})
		r.rep.Progress(app.Progress{Number: 2, Phase: "audio", BytesDone: 100, BytesTotal: 500})
	})
	// 500 bytes in 4 seconds is 125 a second; 1750 are left, so 14 seconds.
	p = progress()
	if p.BytesDone != 500 || p.BytesTotal != 2250 || p.Speed != 125 || p.ETA != 14 {
		t.Errorf("after 4 seconds: %+v; want 500 of 2250 bytes, 125 a second, 14 left", p)
	}

	// While nothing arrives the speed winds down, and with it the estimate.
	last := p.Speed
	for range 5 {
		h.advance(4 * time.Second)
		if p = progress(); p.Speed > last {
			t.Fatalf("speed rose to %v while nothing arrived, from %v", p.Speed, last)
		}
		last = p.Speed
	}
	if p.Speed != 0 || p.ETA != -1 {
		t.Errorf("after 20 idle seconds: speed %v, %d seconds left; want 0 and none", p.Speed, p.ETA)
	}
	if p.BytesDone != 500 {
		t.Errorf("bytes went to %d while nothing arrived", p.BytesDone)
	}

	// Lessons 1 and 2 are saved and lesson 3 starts: its size is known now.
	h.advance(4 * time.Second)
	step(func(r *fakeRun) {
		r.rep.Progress(app.Progress{Number: 1, Phase: "video", BytesDone: 1000, BytesTotal: 1000})
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonDone, Resolution: "1280x720"})
		r.rep.Progress(app.Progress{Number: 2, Phase: "audio", BytesDone: 500, BytesTotal: 500})
		r.rep.Lesson(app.LessonUpdate{Number: 2, State: app.LessonDone, Resolution: "1280x720"})
		r.rep.Lesson(app.LessonUpdate{Number: 3, State: app.LessonDownloading})
		r.rep.Progress(app.Progress{Number: 3, Phase: "video", BytesTotal: 600})
	})
	p = progress()
	// The 1000 bytes since the last reading arrived inside the 12 seconds the
	// speed is measured over: about 83 a second, which leaves about 7 for 600.
	if p.BytesDone != 1500 || p.BytesTotal != 2100 || math.Abs(p.Speed-1000.0/12) > 0.001 || p.ETA != 7 {
		t.Errorf("after lessons 1 and 2: %+v; want 1500 of 2100 bytes, 83 a second, 7 left", p)
	}
	if want := []LessonProgress{{Number: 3, Phase: "video", BytesTotal: 600}}; !slices.Equal(p.Lessons, want) {
		t.Errorf("lessons = %+v, want %+v", p.Lessons, want)
	}
	// The job's list shows the same numbers, and the saved lesson how it was saved.
	v := h.q.Views()[0]
	if l := v.Lessons[0]; l.State != "done" || l.Resolution != "1280x720" || l.BytesDone != 1000 {
		t.Errorf("lesson 1 = %+v", l)
	}
	if l := v.Lessons[2]; l.State != "downloading" || l.BytesTotal != 600 {
		t.Errorf("lesson 3 = %+v", l)
	}
	// Reading the progress changes nothing the window would hear about.
	changes := h.changeCount()
	progress()
	progress()
	if h.changeCount() != changes {
		t.Errorf("Changed was called %d times for two progress reads", h.changeCount()-changes)
	}
}

func TestProgressWithoutSizes(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 3)
	a := h.add(urlA)
	ready := make(chan struct{})
	steps, step := h.stepper()
	h.setBody(func(r *fakeRun) {
		// A stream that doesn't say how big it is.
		r.rep.Lesson(app.LessonUpdate{Number: 1, State: app.LessonDownloading})
		r.rep.Progress(app.Progress{Number: 1, Phase: "video", BytesDone: 100, BytesTotal: -1})
		close(ready)
		for do := range steps {
			do(r)
		}
	})

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	h.wait("the run to report", ready)
	// The speed is measured from one reading to the next.
	if p := h.q.Progress()[0]; p.Speed != 0 {
		t.Errorf("speed = %v before a second reading, want 0", p.Speed)
	}
	h.advance(time.Second)
	step(func(r *fakeRun) {
		r.rep.Progress(app.Progress{Number: 1, Phase: "video", BytesDone: 200, BytesTotal: -1})
	})
	list := h.q.Progress()
	if len(list) != 1 {
		t.Fatalf("progress = %+v, want one job", list)
	}
	p := list[0]
	// 100 bytes a second arrive, but how long it takes stays unknown.
	if p.BytesDone != 0 || p.BytesTotal != -1 || p.Speed != 100 || p.ETA != -1 {
		t.Errorf("progress = %+v; want no totals, 100 a second, no time left", p)
	}
	want := []LessonProgress{{Number: 1, Phase: "video", BytesDone: 200, BytesTotal: -1}}
	if !slices.Equal(p.Lessons, want) {
		t.Errorf("lessons = %+v, want %+v", p.Lessons, want)
	}
}

func TestLogsAndResourcesArePassedOn(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	a := h.add(urlA)
	h.setBody(func(r *fakeRun) {
		r.rep.Log(app.LevelInfo, "Fetching resources...")
		r.rep.Resource(app.ResourceUpdate{Name: "Project Guide", Size: "48.2 KB", State: app.ResourceDownloading})
		r.rep.Log(app.LevelDebug, "Project Guide: 48.2 KB")
		r.rep.Resource(app.ResourceUpdate{Name: "Project Guide", Size: "48.2 KB", State: app.ResourceDone})
		r.rep.Resource(app.ResourceUpdate{Name: "brushes.zip", Size: "2.3 MB", State: app.ResourceFailed, Err: errors.New("404 Not Found")})
		r.finishAll()
	})

	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v := h.waitForStates(JobDone)[0]
	want := []ResourceView{
		{Name: "Project Guide", Size: "48.2 KB", State: "done"},
		{Name: "brushes.zip", Size: "2.3 MB", State: "failed", Error: "404 Not Found"},
	}
	if !slices.Equal(v.Resources, want) {
		t.Errorf("resources = %+v, want %+v", v.Resources, want)
	}
	if v.ResourcesFailed != 1 {
		t.Errorf("%d resources failed, want 1", v.ResourcesFailed)
	}
	if got, want := h.logs(), []string{"Fetching resources...", "Project Guide: 48.2 KB"}; !slices.Equal(got, want) {
		t.Errorf("logs = %v, want %v", got, want)
	}

	// The next run lists its resources afresh.
	h.setBody(func(r *fakeRun) {
		r.rep.Resource(app.ResourceUpdate{Name: "brushes.zip", Size: "2.3 MB", State: app.ResourceDone})
		r.finishAll()
	})
	if err := h.q.Start(a.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitForStates(JobDone)[0]
	if want := []ResourceView{{Name: "brushes.zip", Size: "2.3 MB", State: "done"}}; !slices.Equal(v.Resources, want) {
		t.Errorf("resources = %+v, want %+v", v.Resources, want)
	}
	if v.ResourcesFailed != 0 {
		t.Errorf("%d resources failed, want none", v.ResourcesFailed)
	}
}
