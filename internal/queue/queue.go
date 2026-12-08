// Package queue keeps the list of classes to download and runs them one
// after another. It holds their state so a window can show it and a user can
// change it; the downloads themselves are done by internal/app.
package queue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// Errors the queue's methods return.
var (
	// ErrNotFound says no job has that ID.
	ErrNotFound = errors.New("that class is no longer in the list")
	// ErrRunning says the job is loading, queued or downloading, and can't be
	// changed or removed until it is cancelled.
	ErrRunning = errors.New("that class is busy; cancel it first")
	// ErrDuplicate says the class is already in the list.
	ErrDuplicate = errors.New("that class is already in the list")
	// ErrNotLoaded says the class' details aren't known.
	ErrNotLoaded = errors.New("the class' details are not loaded")
	// ErrNoLessons says no lesson is selected. The resources alone are fine
	// when the videos are left out.
	ErrNoLessons = errors.New("tick at least one lesson")
	// ErrNoAddress says a text had no web address in it.
	ErrNoAddress = errors.New("no class address in that text")
	// ErrClosed says the queue is shutting down and takes no new work.
	ErrClosed = errors.New("the app is closing")
)

// JobState says where a job stands.
type JobState string

const (
	// JobLoading means the class' details are being read.
	JobLoading JobState = "loading"
	// JobReady means the details are known and the job waits to be started.
	JobReady JobState = "ready"
	// JobQueued means the job starts when the one before it is finished.
	JobQueued  JobState = "queued"
	JobRunning JobState = "running"
	// JobDone means the run finished. Lessons may still have failed; see
	// JobView.LessonsFailed.
	JobDone JobState = "done"
	// JobCancelled means the run was stopped before it was finished.
	JobCancelled JobState = "cancelled"
	// JobPaused means the run was stopped to be resumed later: the lesson it
	// was on keeps the pieces it had, and Start carries on from there.
	JobPaused JobState = "paused"
	// JobFailed means the class could not be loaded or the run could not
	// start; JobView.Error says why.
	JobFailed JobState = "failed"
)

// QualityView is a video quality a class offers.
type QualityView struct {
	Name       string `json:"name"` // "1080p": what to ask for
	Resolution string `json:"resolution"`
	Bandwidth  uint32 `json:"bandwidth"` // bits per second
}

// Selection is what a job should download.
type Selection struct {
	// Quality caps the video quality; "" is the best available.
	Quality string `json:"quality"`
	// SkipVideos and SkipResources leave out the videos, or the class
	// resources such as attachments and the project instructions.
	SkipVideos    bool `json:"skipVideos"`
	SkipResources bool `json:"skipResources"`
	// Lessons lists the lessons to download, by number. nil means all of them.
	Lessons []int `json:"lessons"`
}

// LessonView is one lesson of a job, for display.
type LessonView struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Duration   string `json:"duration"`
	HasVideo   bool   `json:"hasVideo"`
	File       string `json:"file"`
	Selected   bool   `json:"selected"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	// BytesDone and BytesTotal are the video's progress while it downloads.
	// BytesTotal is an estimate, or -1 while unknown.
	BytesDone  int64  `json:"bytesDone"`
	BytesTotal int64  `json:"bytesTotal"`
	Phase      string `json:"phase,omitempty"`
	// New says the lesson was added to the class after it was first read,
	// and isn't saved yet.
	New bool `json:"new,omitempty"`
}

// ResourceView is one class resource, such as an attachment, for display.
type ResourceView struct {
	Name  string `json:"name"`
	Size  string `json:"size"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// JobView is a job's state, for display.
type JobView struct {
	ID    string   `json:"id"`
	URL   string   `json:"url"`
	State JobState `json:"state"`
	// Cancelling says a running job was asked to stop and is finishing what
	// it is doing; Pausing, that it was asked to pause.
	Cancelling bool `json:"cancelling"`
	Pausing    bool `json:"pausing"`
	// Waiting says a queued job waits for the download window to open (see
	// Queue.SetSchedule), at Opens ("01:00"). StartNow says it was told to
	// start whatever the time.
	Waiting  bool   `json:"waiting"`
	Opens    string `json:"opens,omitempty"`
	StartNow bool   `json:"startNow"`
	// Checking says the class is being read again, to find lessons added
	// since it was; NewLessons is how many it found that aren't saved yet.
	Checking   bool `json:"checking"`
	NewLessons int  `json:"newLessons"`
	// Error says why the job failed, if it did.
	Error string `json:"error,omitempty"`
	// Collapsed says the window shows the class without its lessons.
	Collapsed bool `json:"collapsed"`

	// The class' details, known once it is loaded.
	ClassID   int            `json:"classId"`
	Title     string         `json:"title"`
	Teacher   string         `json:"teacher"`
	NumVideos int            `json:"numVideos"`
	Duration  string         `json:"duration"`
	Dir       string         `json:"dir"`
	Qualities []QualityView  `json:"qualities"`
	Lessons   []LessonView   `json:"lessons"`
	Resources []ResourceView `json:"resources"`
	Selection Selection      `json:"selection"`

	// LessonsDone is how many of the class' videos are saved, those from
	// earlier runs included. LessonsFailed and LessonsRemaining are over the
	// selected lessons.
	LessonsDone      int `json:"lessonsDone"`
	LessonsFailed    int `json:"lessonsFailed"`    // failed, or listed without a video
	LessonsRemaining int `json:"lessonsRemaining"` // still to be downloaded
	ResourcesFailed  int `json:"resourcesFailed"`
}

// LessonProgress is the changing part of one downloading lesson.
type LessonProgress struct {
	Number     int    `json:"number"`
	BytesDone  int64  `json:"bytesDone"`
	BytesTotal int64  `json:"bytesTotal"`
	Phase      string `json:"phase"`
}

// JobProgress is the part of a running job that changes many times a second.
type JobProgress struct {
	ID string `json:"id"`
	// BytesDone adds up the selected lessons that reported a size. BytesTotal
	// is what all the selected lessons come to, the ones without a size yet
	// counted as average; it is -1 while no lesson reported one.
	BytesDone  int64 `json:"bytesDone"`
	BytesTotal int64 `json:"bytesTotal"`
	// Speed is bytes per second over the last few seconds.
	Speed float64 `json:"speed"`
	// ETA is roughly how many seconds the job has left, or -1 while nothing
	// can be said yet.
	ETA     int64            `json:"eta"`
	Lessons []LessonProgress `json:"lessons"`
}

// Defaults are read every time a job starts, so a change in the settings
// applies to the next job.
type Defaults struct {
	OutputDir        string
	Quality          string
	FFmpeg           string
	ParallelVideos   int
	ParallelSegments int
	// SkipSubtitles leaves out the classes' subtitles.
	SkipSubtitles bool
}

// Deps is how the queue reaches the world. Load and Run are required.
type Deps struct {
	// Load reads a class' details and the video qualities it offers.
	Load func(ctx context.Context, courseURL, outputDir string) (*app.Class, []cloudflare.Resolution, error)
	// Run downloads a class and reports what happens.
	Run func(ctx context.Context, class *app.Class, o app.Options, r app.Reporter) (app.Result, error)
	// Defaults returns the current settings.
	Defaults func() Defaults
	// Check, if set, runs before each download and reports why it can't work,
	// for example because the cookies file is missing.
	Check func(d Defaults, o app.Options) error
}

// Hooks are what the queue tells its owner.
type Hooks struct {
	// Changed is called after a job was added or removed, changed state, or
	// had a lesson or resource change state. It is not called for progress.
	Changed func()
	// Log receives the messages a run logs.
	Log func(level app.Level, msg string)
	// Finished is called once a run is over (done, failed or cancelled), with
	// the job as it ended. It is not called for a run that was paused, or
	// stopped because its download window closed, nor for a class that is
	// only read or removed before it ran.
	Finished func(JobView)
}

// Job is one class in the list.
type Job struct {
	ID         string
	URL        string
	classID    int
	State      JobState
	Cancelling bool
	Error      string

	pausing      bool // asked to pause while running
	scheduleStop bool // stopped because the download window closed
	startNow     bool // runs whatever the download window says
	waiting      bool // queued, waiting for the download window
	opens        string
	checking     bool // being read again for new lessons
	// Collapsed says the window shows the class without its lessons.
	Collapsed bool
	Class     *app.Class // nil until loaded
	Qualities []cloudflare.Resolution
	Selection Selection
	// Lessons parallels Class.Lessons and holds what changes during a run.
	Lessons   []Lesson
	Resources []ResourceView
	Result    app.Result

	// restored says Class is what was known of the class when the app last
	// ran, not what was read in this run. The window shows it; nothing is
	// downloaded from it before its details were read again.
	restored bool

	samples samples
}

// Lesson is the changing part of one lesson of a job.
type Lesson struct {
	Selected   bool
	State      app.LessonState
	Error      string
	Resolution string
	Phase      string
	BytesDone  int64
	BytesTotal int64
	// New marks a lesson added since the class was first read.
	New bool
}

// Queue runs jobs one at a time. Its methods are safe to call from several
// goroutines.
type Queue struct {
	deps  Deps
	hooks Hooks
	now   func() time.Time

	mu       sync.Mutex
	jobs     []*Job
	nextID   int
	active   *Job
	stop     context.CancelCauseFunc
	pumping  bool
	worker   sync.WaitGroup
	closed   bool
	schedule *Window       // nil: downloads run at any time
	wake     chan struct{} // tells a waiting pump to look again
	every    time.Duration // how often to look at the clock for the schedule
}

// New returns a queue that does its work through deps.
func New(deps Deps, hooks Hooks) *Queue {
	if deps.Load == nil || deps.Run == nil {
		panic("queue: Deps.Load and Deps.Run are required")
	}
	if deps.Defaults == nil {
		deps.Defaults = func() Defaults { return Defaults{} }
	}
	return &Queue{deps: deps, hooks: hooks, now: time.Now, wake: make(chan struct{}, 1), every: scheduleCheck}
}

// poke tells the pump to look at the list again, if it waits.
func (q *Queue) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// startPump starts the goroutine that runs the queued jobs, unless it runs.
// The caller holds q.mu, so that Shutdown either sees the pump or runs
// after it.
func (q *Queue) startPump() {
	if q.pumping {
		q.poke()
		return
	}
	q.pumping = true
	q.worker.Add(1)
	go q.pump()
}

func (q *Queue) changed() {
	if q.hooks.Changed != nil {
		q.hooks.Changed()
	}
}

// job returns the job with that ID. The caller holds q.mu.
func (q *Queue) job(id string) *Job {
	for _, j := range q.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Add puts a class in the list and reads its details. It returns the job as
// it is once they are known. When they can't be read, the job stays in the
// list with the error, so the user can see what went wrong and try again.
func (q *Queue) Add(ctx context.Context, courseURL string) (JobView, error) {
	courseURL = strings.TrimSpace(courseURL)
	classID, err := skillshare.ParseCourseURL(courseURL)
	if err != nil {
		return JobView{}, fmt.Errorf("invalid course URL: %w", err)
	}
	q.mu.Lock()
	job, err := q.newJob(courseURL, classID)
	q.mu.Unlock()
	if err != nil {
		return JobView{}, err
	}
	q.changed()
	return q.loadNew(ctx, job)
}

// newJob puts a class in the list, to be read. The caller holds q.mu.
func (q *Queue) newJob(courseURL string, classID int) (*Job, error) {
	if q.closed {
		return nil, ErrClosed
	}
	for _, j := range q.jobs {
		if j.classID == classID {
			return nil, ErrDuplicate
		}
	}
	q.nextID++
	job := &Job{ID: strconv.Itoa(q.nextID), URL: courseURL, classID: classID, State: JobLoading}
	q.jobs = append(q.jobs, job)
	return job, nil
}

// loadNew reads the details of a class newJob put in the list.
func (q *Queue) loadNew(ctx context.Context, job *Job) (JobView, error) {
	defaults := q.deps.Defaults()
	class, qualities, err := q.deps.Load(ctx, job.URL, defaults.OutputDir)

	q.mu.Lock()
	if err != nil {
		job.State, job.Error = JobFailed, err.Error()
	} else {
		job.load(class, qualities, defaults.Quality)
		job.State = JobReady
	}
	view := job.view()
	q.mu.Unlock()
	q.changed()
	return view, err
}

// Configure changes what a job downloads. It works on a job that is not
// loading, queued or running.
func (q *Queue) Configure(id string, sel Selection) (JobView, error) {
	if _, err := cloudflare.ParseQuality(sel.Quality); err != nil {
		return JobView{}, err
	}

	q.mu.Lock()
	job := q.job(id)
	switch {
	case job == nil:
		q.mu.Unlock()
		return JobView{}, ErrNotFound
	case job.Class == nil:
		q.mu.Unlock()
		return JobView{}, ErrNotLoaded
	case job.State == JobLoading || job.State == JobQueued || job.State == JobRunning || job.checking:
		q.mu.Unlock()
		return JobView{}, ErrRunning
	}
	// No lesson at all is fine when the videos are left out: the job then
	// gets the class' resources only.
	if sel.Lessons != nil && len(sel.Lessons) == 0 && !sel.SkipVideos {
		q.mu.Unlock()
		return JobView{}, ErrNoLessons
	}
	if sel.Lessons != nil {
		for _, n := range sel.Lessons {
			if n < 1 || n > len(job.Lessons) {
				q.mu.Unlock()
				return JobView{}, fmt.Errorf("lesson %d is not in this class", n)
			}
		}
	}
	job.Selection = sel
	job.applySelection()
	view := job.view()
	q.mu.Unlock()
	q.changed()
	return view, nil
}

// Start queues jobs. A paused job carries on where it stopped; one that is
// done, cancelled or failed runs again for the selected lessons that are not
// downloaded yet.
func (q *Queue) Start(ids ...string) error {
	return q.start(false, ids)
}

// StartNow queues jobs to run whatever the download window says, and lets a
// job that waits for it go first.
func (q *Queue) StartNow(ids ...string) error {
	return q.start(true, ids)
}

func (q *Queue) start(now bool, ids []string) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrClosed
	}
	var firstErr error
	changed := false
	for _, id := range ids {
		job := q.job(id)
		if job == nil {
			if firstErr == nil {
				firstErr = ErrNotFound
			}
			continue
		}
		if job.checking {
			continue // starts once it is read; ask again then
		}
		if now && !job.startNow {
			job.startNow = true
			changed = true
		}
		switch job.State {
		case JobLoading, JobRunning:
			// already on its way
		case JobQueued:
		default:
			job.State, job.Cancelling = JobQueued, false
			changed = true
		}
	}
	if changed {
		q.startPump()
	}
	q.mu.Unlock()

	if changed {
		q.changed()
	}
	return firstErr
}

// Cancel stops jobs. A queued or paused job is dropped; a running one
// finishes the pieces it is on and stops, leaving nothing half-written
// behind.
func (q *Queue) Cancel(ids ...string) error {
	q.mu.Lock()
	var firstErr error
	changed := false
	var discard []string
	for _, id := range ids {
		job := q.job(id)
		if job == nil {
			if firstErr == nil {
				firstErr = ErrNotFound
			}
			continue
		}
		switch job.State {
		case JobQueued:
			job.State, job.waiting, job.startNow = JobCancelled, false, false
			changed = true
		case JobPaused:
			job.State = JobCancelled
			discard = append(discard, job.dir())
			changed = true
		case JobRunning:
			if q.stop != nil && job == q.active {
				q.stop(context.Canceled)
			}
			job.Cancelling, job.pausing, job.scheduleStop = true, false, false
			changed = true
		}
	}
	q.mu.Unlock()
	discardPieces(discard)
	if changed {
		q.poke()
		q.changed()
	}
	return firstErr
}

// discardPieces removes what paused runs kept in the class folders.
func discardPieces(dirs []string) {
	for _, dir := range dirs {
		if dir != "" {
			_ = app.DiscardPieces(dir)
		}
	}
}

// dir is the job's class folder, or "" when it isn't known.
func (j *Job) dir() string {
	if j.Class == nil {
		return ""
	}
	return j.Class.Dir
}

// Pause stops jobs so that they can carry on later where they stopped. A
// queued job is held back; a running one finishes the pieces it is on and
// keeps them.
func (q *Queue) Pause(ids ...string) error {
	q.mu.Lock()
	var firstErr error
	changed := false
	for _, id := range ids {
		job := q.job(id)
		if job == nil {
			if firstErr == nil {
				firstErr = ErrNotFound
			}
			continue
		}
		switch job.State {
		case JobQueued:
			job.State, job.waiting, job.startNow = JobPaused, false, false
			changed = true
		case JobRunning:
			if job.Cancelling || job.pausing {
				continue
			}
			job.pausing = true
			if q.stop != nil && job == q.active {
				q.stop(cloudflare.ErrPaused)
			}
			changed = true
		}
	}
	q.mu.Unlock()
	if changed {
		q.poke()
		q.changed()
	}
	return firstErr
}

// PauseAll pauses every queued and running job.
func (q *Queue) PauseAll() {
	_ = q.Pause(q.ids(JobQueued, JobRunning)...)
}

// ResumeAll starts every paused job again.
func (q *Queue) ResumeAll() {
	if ids := q.ids(JobPaused); len(ids) > 0 {
		_ = q.Start(ids...)
	}
}

// ids lists the jobs in any of the states.
func (q *Queue) ids(states ...JobState) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ids []string
	for _, j := range q.jobs {
		for _, s := range states {
			if j.State == s {
				ids = append(ids, j.ID)
				break
			}
		}
	}
	return ids
}

// SetSchedule sets the time of day downloads may run; nil is any time. A
// job started outside the window waits, queued, until it opens, unless it
// was started with StartNow; a run still going when the window closes is
// paused and carries on when it opens again.
func (q *Queue) SetSchedule(w *Window) {
	q.mu.Lock()
	if w != nil {
		copied := *w
		w = &copied
	}
	q.schedule = w
	q.mu.Unlock()
	q.poke()
}

// allowed reports whether a job may run at t. The caller holds q.mu.
func (q *Queue) allowed(j *Job, t time.Time) bool {
	return q.schedule == nil || j.startNow || q.schedule.Open(t)
}

// CancelAll stops every queued and running job.
func (q *Queue) CancelAll() {
	if ids := q.ids(JobQueued, JobRunning); len(ids) > 0 {
		_ = q.Cancel(ids...)
	}
}

// Remove takes jobs out of the list. The files that were downloaded stay. A
// queued or running job has to be cancelled first; one whose details are
// still being read can go, and what arrives after that is dropped.
func (q *Queue) Remove(ids ...string) error {
	q.mu.Lock()
	var firstErr error
	remove := map[string]bool{}
	for _, id := range ids {
		job := q.job(id)
		switch {
		case job == nil:
			if firstErr == nil {
				firstErr = ErrNotFound
			}
		case job.State == JobQueued || job.State == JobRunning || job.checking:
			if firstErr == nil {
				firstErr = ErrRunning
			}
		default:
			remove[id] = true
		}
	}
	var discard []string
	kept := q.jobs[:0]
	for _, j := range q.jobs {
		if !remove[j.ID] {
			kept = append(kept, j)
		} else if j.State == JobPaused {
			discard = append(discard, j.dir())
		}
	}
	q.jobs = kept
	removed := len(remove) > 0
	q.mu.Unlock()
	discardPieces(discard)
	if removed {
		q.changed()
	}
	return firstErr
}

// Views returns every job in the order it was added.
func (q *Queue) Views() []JobView {
	q.mu.Lock()
	defer q.mu.Unlock()
	views := make([]JobView, 0, len(q.jobs))
	for _, j := range q.jobs {
		views = append(views, j.view())
	}
	return views
}

// Progress returns the changing numbers of the running jobs. Reading it is
// also what the download speed is measured by, so call it regularly.
func (q *Queue) Progress() []JobProgress {
	now := q.now()
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []JobProgress
	for _, j := range q.jobs {
		if j.State == JobRunning {
			j.samples.add(now, j.bytesDone())
			out = append(out, j.progress())
		}
	}
	return out
}

// Busy reports whether any job is loading, queued or running.
func (q *Queue) Busy() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.State == JobLoading || j.State == JobQueued || j.State == JobRunning || j.checking {
			return true
		}
	}
	return false
}

// Shutdown stops every job and returns once the running download has
// stopped, or when ctx is over. What was on its way is paused, so the next
// start can carry on from it; a job waiting for the download window stays
// queued, and waits again after Restore.
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	q.closed = true
	for _, j := range q.jobs {
		if j.State == JobQueued && !j.waiting {
			j.State = JobPaused
		}
		if j.State == JobRunning && !j.Cancelling {
			j.pausing = true
		}
	}
	if q.stop != nil {
		q.stop(cloudflare.ErrPaused)
	}
	q.mu.Unlock()
	q.poke()

	stopped := make(chan struct{})
	go func() {
		q.worker.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pump runs queued jobs, one at a time, until none is left. Jobs waiting
// for the download window keep it going: it looks at the clock now and then
// until the window opens.
func (q *Queue) pump() {
	defer q.worker.Done()
	for {
		q.mu.Lock()
		if q.closed {
			// What waits for the window is kept as it is, to wait again
			// after Restore.
			q.pumping = false
			q.mu.Unlock()
			return
		}
		now := q.now()
		var job *Job
		queued, flipped := false, false
		for _, j := range q.jobs {
			wait := false
			if j.State == JobQueued {
				queued = true
				wait = !q.allowed(j, now)
				if !wait && job == nil {
					job = j
				}
			}
			opens := ""
			if wait {
				opens = clock(sinceMidnight(q.schedule.Opens(now)))
			}
			if j.waiting != wait || j.opens != opens {
				j.waiting, j.opens, flipped = wait, opens, true
			}
		}
		if job == nil {
			if !queued {
				q.pumping = false
				q.mu.Unlock()
				if flipped {
					q.changed()
				}
				return
			}
			delay := min(q.schedule.Opens(now).Sub(now), q.every)
			q.mu.Unlock()
			if flipped {
				q.changed()
			}
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-q.wake:
			}
			timer.Stop()
			continue
		}
		ctx, cancel := context.WithCancelCause(context.Background())
		q.active, q.stop = job, cancel
		job.State, job.Cancelling, job.Error = JobRunning, false, ""
		q.mu.Unlock()
		q.changed()

		q.execute(ctx, job, cancel)
	}
}

// watchWindow pauses the running job when the download window closes, until
// done is closed.
func (q *Queue) watchWindow(job *Job, cancel context.CancelCauseFunc, done <-chan struct{}) {
	tick := time.NewTicker(q.every)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		q.mu.Lock()
		stop := job.State == JobRunning && !job.Cancelling && !job.pausing && !job.scheduleStop && !q.allowed(job, q.now())
		if stop {
			job.scheduleStop = true
			cancel(cloudflare.ErrPaused)
		}
		q.mu.Unlock()
		if stop {
			q.changed()
			return
		}
	}
}

// execute runs one job and records how it went.
func (q *Queue) execute(ctx context.Context, job *Job, cancel context.CancelCauseFunc) {
	defer cancel(nil)
	watching := make(chan struct{})
	defer close(watching)
	go q.watchWindow(job, cancel, watching)

	var result app.Result
	err := q.ensureLoaded(ctx, job)
	if err == nil {
		d := q.deps.Defaults()
		opts := q.options(job, d)
		if q.deps.Check != nil {
			err = q.deps.Check(d, opts)
		}
		if err == nil {
			q.mu.Lock()
			job.beginRun()
			q.mu.Unlock()
			q.changed()
			result, err = q.deps.Run(ctx, job.Class, opts, reporter{q: q, job: job})
		}
	}

	q.mu.Lock()
	q.active, q.stop = nil, nil
	job.Result = result
	switch {
	// Stopped before it was through, even if the run didn't notice.
	case ctx.Err() != nil && (err != nil || job.undownloaded() > 0):
		switch {
		case job.Cancelling:
			job.State = JobCancelled
		case job.scheduleStop:
			job.State = JobQueued // waits for the window to open again
		case job.pausing:
			job.State = JobPaused
		default:
			job.State = JobCancelled
		}
	case err != nil:
		job.State, job.Error = JobFailed, err.Error()
	default:
		job.State = JobDone
	}
	if job.State != JobQueued {
		job.startNow = false
	}
	job.Cancelling, job.pausing, job.scheduleStop = false, false, false
	job.finishRun()
	view := job.view()
	dir := job.dir()
	q.mu.Unlock()
	if view.State == JobCancelled {
		// A pause asked for before the cancel kept pieces nobody will use.
		discardPieces([]string{dir})
	}
	q.changed()
	if q.hooks.Finished != nil && view.State != JobPaused && view.State != JobQueued {
		q.hooks.Finished(view)
	}
}

// ensureLoaded reads the class' details if they aren't known, or are known
// only from the last time the app ran.
func (q *Queue) ensureLoaded(ctx context.Context, job *Job) error {
	q.mu.Lock()
	folder := ""
	if job.Class != nil {
		if !job.restored {
			q.mu.Unlock()
			return nil
		}
		folder = job.Class.Dir
	}
	q.mu.Unlock()

	defaults := q.deps.Defaults()
	if folder != "" {
		// The class keeps the folder it was given, as one that stays in the
		// list does, whatever the settings say by now.
		defaults.OutputDir = filepath.Dir(folder)
	}
	class, qualities, err := q.deps.Load(ctx, job.URL, defaults.OutputDir)
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	picked, restored := job.Selection, job.restored
	job.load(class, qualities, defaults.Quality)
	if restored {
		// What was picked for the class stays picked.
		job.Selection, job.restored = picked, false
		job.applySelection()
	}
	return nil
}

// options is what a run of the job is told to do.
func (q *Queue) options(job *Job, d Defaults) app.Options {
	return app.Options{
		Quality:          job.Selection.Quality,
		SkipVideos:       job.Selection.SkipVideos,
		SkipResources:    job.Selection.SkipResources,
		SkipSubtitles:    d.SkipSubtitles,
		ParallelVideos:   d.ParallelVideos,
		ParallelSegments: d.ParallelSegments,
		Lessons:          job.Selection.Lessons,
		FFmpeg:           d.FFmpeg,
	}
}

// load takes over a freshly loaded class. Videos that are already there, and
// lessons that have no video, are left out of the selection: the point is to
// get the others.
func (j *Job) load(class *app.Class, qualities []cloudflare.Resolution, quality string) {
	j.Class, j.Qualities, j.Error = class, qualities, ""
	j.Lessons = make([]Lesson, len(class.Lessons))
	j.Resources = nil
	j.Selection = Selection{Quality: quality}
	for i, lesson := range class.Lessons {
		j.Lessons[i] = Lesson{BytesTotal: -1}
		switch {
		case lesson.Exists:
			j.Lessons[i].State = app.LessonExists
		case lesson.HasVideo:
			j.Selection.Lessons = append(j.Selection.Lessons, i+1)
		default:
			j.Lessons[i].State = app.LessonNoVideo
		}
	}
	j.applySelection()
}

// applySelection marks the lessons the selection names. A nil list is all.
func (j *Job) applySelection() {
	for i := range j.Lessons {
		j.Lessons[i].Selected = j.Selection.Lessons == nil || contains(j.Selection.Lessons, i+1)
	}
}

func contains(all []int, n int) bool {
	for _, one := range all {
		if one == n {
			return true
		}
	}
	return false
}

// beginRun gets the job ready for a run: lessons that are not downloaded go
// back to pending, and the counters start over.
func (j *Job) beginRun() {
	j.samples, j.Resources = samples{}, nil
	for i := range j.Lessons {
		l := &j.Lessons[i]
		if l.State != app.LessonDone && l.State != app.LessonExists && l.State != app.LessonNoVideo {
			l.State = app.LessonPending
		}
		l.Error, l.Resolution, l.Phase = "", "", ""
		l.BytesDone, l.BytesTotal = 0, -1
	}
}

// undownloaded counts the selected lessons that are not saved.
func (j *Job) undownloaded() int {
	n := 0
	for i := range j.Lessons {
		if l := &j.Lessons[i]; l.Selected && l.State != app.LessonDone && l.State != app.LessonExists {
			n++
		}
	}
	return n
}

// finishRun tidies the lessons after a run: nothing is still downloading.
func (j *Job) finishRun() {
	for i := range j.Lessons {
		l := &j.Lessons[i]
		if l.State == app.LessonDownloading {
			l.State = app.LessonPending
		}
		l.Phase = ""
	}
}

func (j *Job) view() JobView {
	v := JobView{
		ID:         j.ID,
		URL:        j.URL,
		State:      j.State,
		Cancelling: j.Cancelling,
		Pausing:    j.pausing,
		Waiting:    j.waiting && j.State == JobQueued,
		StartNow:   j.startNow,
		Checking:   j.checking,
		Error:      j.Error,
		Collapsed:  j.Collapsed,
		Selection:  j.Selection,
	}
	if v.Waiting {
		v.Opens = j.opens
	}
	if c := j.Class; c != nil {
		v.ClassID, v.Title, v.Teacher = c.ID, c.Title, c.Teacher
		v.NumVideos, v.Duration, v.Dir = c.NumVideos, c.Duration, c.Dir
	}
	v.Qualities = make([]QualityView, 0, len(j.Qualities))
	for _, r := range j.Qualities {
		v.Qualities = append(v.Qualities, QualityView{Name: r.Name, Resolution: r.Resolution, Bandwidth: r.Bandwidth})
	}
	v.Lessons = make([]LessonView, 0, len(j.Lessons))
	for i := range j.Lessons {
		c, l := j.Class.Lessons[i], j.Lessons[i]
		v.Lessons = append(v.Lessons, LessonView{
			Number:     c.Number,
			Title:      c.Title,
			Duration:   c.Duration,
			HasVideo:   c.HasVideo,
			File:       c.File,
			Selected:   l.Selected,
			State:      l.State.String(),
			Error:      l.Error,
			Resolution: l.Resolution,
			BytesDone:  l.BytesDone,
			BytesTotal: l.BytesTotal,
			Phase:      l.Phase,
			New:        l.New && l.State != app.LessonDone && l.State != app.LessonExists,
		})
		if v.Lessons[i].New {
			v.NewLessons++
		}
		switch {
		case l.State == app.LessonDone || l.State == app.LessonExists:
			v.LessonsDone++
		case !l.Selected:
		case l.State == app.LessonFailed || l.State == app.LessonNoVideo:
			v.LessonsFailed++
		default:
			v.LessonsRemaining++
		}
	}
	// An empty list goes out as an empty list, not as nothing: the window
	// reads both.
	v.Resources = make([]ResourceView, 0, len(j.Resources))
	v.Resources = append(v.Resources, j.Resources...)
	for _, r := range j.Resources {
		if r.State == "failed" {
			v.ResourcesFailed++
		}
	}
	return v
}

// progress sums up a running job. Lessons that haven't reported a size yet
// count as the average of those that have, so the total doesn't keep growing
// while the run goes on.
func (j *Job) progress() JobProgress {
	p := JobProgress{ID: j.ID, BytesTotal: -1, ETA: -1, Speed: j.samples.speed()}
	var sized, waiting int
	var sizedBytes int64
	for i := range j.Lessons {
		l := &j.Lessons[i]
		if !l.Selected {
			continue
		}
		if l.State == app.LessonDownloading {
			p.Lessons = append(p.Lessons, LessonProgress{Number: i + 1, BytesDone: l.BytesDone, BytesTotal: l.BytesTotal, Phase: l.Phase})
		}
		if l.BytesTotal >= 0 {
			p.BytesDone += l.BytesDone
			sizedBytes += l.BytesTotal
			sized++
		} else if l.State == app.LessonPending || l.State == app.LessonDownloading {
			waiting++
		}
	}
	if sized > 0 {
		p.BytesTotal = sizedBytes + int64(float64(sizedBytes)/float64(sized))*int64(waiting)
		if p.Speed > 0 {
			p.ETA = int64(float64(p.BytesTotal-p.BytesDone) / p.Speed)
		}
	}
	return p
}

// bytesDone adds up the bytes received by the selected lessons.
func (j *Job) bytesDone() int64 {
	var n int64
	for i := range j.Lessons {
		if l := &j.Lessons[i]; l.Selected {
			n += l.BytesDone
		}
	}
	return n
}
