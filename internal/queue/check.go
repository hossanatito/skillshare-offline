package queue

import (
	"context"
	"path/filepath"
	"sync"
)

// CheckResult says what reading a class again found.
type CheckResult struct {
	ID string `json:"id"`
	// New is how many lessons the class gained since it was read, that
	// aren't saved yet.
	New int `json:"new"`
	// Error says why the class couldn't be read, if it couldn't.
	Error string `json:"error,omitempty"`
}

// checkable reports whether a job can be read again: it is known, and
// nothing is on its way. A paused job isn't: what it kept belongs to the
// lessons as they were.
func checkable(j *Job) bool {
	switch j.State {
	case JobReady, JobDone, JobCancelled, JobFailed:
		return j.Class != nil && !j.checking
	}
	return false
}

// CheckNew reads classes again to find lessons added since they were read,
// a few at a time. The lessons found are marked new and become the ones
// ticked, so that downloading the class gets only them; when none is
// found, what was ticked stays ticked. A class that is loading, queued,
// running or paused is left alone and reported with ErrRunning.
func (q *Queue) CheckNew(ctx context.Context, ids ...string) []CheckResult {
	results := make([]CheckResult, len(ids))
	jobs := make([]*Job, len(ids))
	q.mu.Lock()
	for i, id := range ids {
		results[i].ID = id
		job := q.job(id)
		switch {
		case job == nil:
			results[i].Error = ErrNotFound.Error()
		case job.Class == nil && job.State != JobLoading:
			results[i].Error = ErrNotLoaded.Error()
		case !checkable(job):
			results[i].Error = ErrRunning.Error()
		default:
			job.checking = true
			jobs[i] = job
		}
	}
	q.mu.Unlock()
	q.changed()

	var wg sync.WaitGroup
	slots := make(chan struct{}, loadAtOnce)
	for i, job := range jobs {
		if job == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i].New, results[i].Error = q.check(ctx, job)
		}()
	}
	wg.Wait()
	return results
}

// CheckAll reads again every class that can be: see CheckNew.
func (q *Queue) CheckAll(ctx context.Context) []CheckResult {
	q.mu.Lock()
	var ids []string
	for _, j := range q.jobs {
		if checkable(j) {
			ids = append(ids, j.ID)
		}
	}
	q.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	return q.CheckNew(ctx, ids...)
}

// check reads one class again; the job is marked as checking.
func (q *Queue) check(ctx context.Context, job *Job) (found int, problem string) {
	q.mu.Lock()
	// The class keeps the folder it was given.
	outputDir := filepath.Dir(job.Class.Dir)
	q.mu.Unlock()

	defaults := q.deps.Defaults()
	class, qualities, err := q.deps.Load(ctx, job.URL, outputDir)

	q.mu.Lock()
	job.checking = false
	if err != nil {
		problem = "couldn't look for new lessons: " + err.Error()
		job.Error = problem
		q.mu.Unlock()
		q.changed()
		return 0, problem
	}

	// A lesson is new when the class didn't have one with its title, or
	// when it was marked new by an earlier look and is still not saved.
	known := map[string]int{}
	stillNew := map[string]bool{}
	for i, lesson := range job.Class.Lessons {
		if i < len(job.Lessons) && job.Lessons[i].New {
			stillNew[lesson.Title] = true
			continue
		}
		known[lesson.Title]++
	}
	picked, resources := job.Selection, job.Resources
	job.load(class, qualities, defaults.Quality)
	job.restored, job.Resources = false, resources
	var fresh []int
	for i, lesson := range class.Lessons {
		if known[lesson.Title] > 0 && !stillNew[lesson.Title] {
			known[lesson.Title]--
			continue
		}
		job.Lessons[i].New = true
		if lesson.HasVideo && !lesson.Exists {
			fresh = append(fresh, i+1)
		}
	}
	if len(fresh) > 0 {
		job.Selection = Selection{Quality: picked.Quality, SkipResources: picked.SkipResources, Lessons: fresh}
	} else {
		job.Selection = picked
		if picked.Lessons != nil {
			job.Selection.Lessons = nil
			for _, n := range picked.Lessons {
				if n <= len(job.Lessons) {
					job.Selection.Lessons = append(job.Selection.Lessons, n)
				}
			}
			if len(job.Selection.Lessons) == 0 {
				job.Selection.Lessons = []int{}
			}
		}
	}
	job.applySelection()
	if job.State == JobFailed {
		job.State = JobReady // the details are good again
	}
	job.Error = ""
	q.mu.Unlock()
	q.changed()
	return len(fresh), ""
}
