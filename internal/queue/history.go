package queue

import (
	"strconv"
	"strings"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// Saved is the list as it was kept for the next start of the app: what the
// window shows of each class, and how far it got. What changes while a
// download is on its way is of no use then, and left out when the list is put
// back; see Restore.
type Saved struct {
	Jobs []JobView `json:"jobs"`
}

// Saved returns the list as it is to be kept for the next start.
func (q *Queue) Saved() Saved {
	return Saved{Jobs: q.Views()}
}

// Restore puts back the classes that were in the list when the app last ran.
// What a class shows is what was known of it then; its details are read again
// when it is started (see Job.restored). A class that was on its way comes
// back paused, and carries on from the pieces it kept when it is resumed; one
// that waited for the download window waits again. What is no class this app
// can do anything with is left out.
func (q *Queue) Restore(saved Saved) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrClosed
	}
	waiting := false
	for _, v := range saved.Jobs {
		classID, err := skillshare.ParseCourseURL(strings.TrimSpace(v.URL))
		if err != nil || q.hasClass(classID) {
			continue
		}
		q.nextID++
		j := restoredJob(strconv.Itoa(q.nextID), v, classID)
		q.jobs = append(q.jobs, j)
		waiting = waiting || j.State == JobQueued
	}
	if waiting {
		q.startPump()
	}
	return nil
}

// hasClass says whether the class is in the list. The caller holds q.mu.
func (q *Queue) hasClass(classID int) bool {
	for _, j := range q.jobs {
		if j.classID == classID {
			return true
		}
	}
	return false
}

// restoredJob is a job as it was kept. Its class is what the window showed of
// it, which is enough to show again but not to download from.
func restoredJob(id string, v JobView, classID int) *Job {
	j := &Job{
		ID:        id,
		URL:       strings.TrimSpace(v.URL),
		classID:   classID,
		State:     v.State,
		Collapsed: v.Collapsed,
		Selection: v.Selection,
		restored:  true,
	}
	switch v.State {
	case JobReady, JobDone, JobCancelled, JobPaused:
	case JobQueued:
		if v.Waiting {
			j.startNow = v.StartNow
		} else {
			j.State = JobPaused
		}
	case JobFailed:
		j.Error = v.Error
	case JobLoading:
		// Nothing was known of the class when the app closed. The window
		// offers to read a class' details again for one that failed.
		j.State, j.Error = JobFailed, "the app was closed before the class' details were read"
	case JobRunning:
		// The app stopped without pausing it: a crash, or Windows ending.
		j.State = JobPaused
	default:
		j.State = JobFailed
	}
	// A resource that was on its way would be shown as downloading for good.
	for _, r := range v.Resources {
		if r.State == app.ResourceDone.String() || r.State == app.ResourceFailed.String() {
			j.Resources = append(j.Resources, r)
		}
	}
	for _, offered := range v.Qualities {
		j.Qualities = append(j.Qualities, cloudflare.Resolution{
			Name: offered.Name, Resolution: offered.Resolution, Bandwidth: offered.Bandwidth,
		})
	}
	if len(v.Lessons) == 0 {
		return j
	}
	c := &app.Class{ID: v.ClassID, Title: v.Title, Teacher: v.Teacher, NumVideos: v.NumVideos, Duration: v.Duration, Dir: v.Dir}
	j.Lessons = make([]Lesson, len(v.Lessons))
	for i, kept := range v.Lessons {
		c.Lessons = append(c.Lessons, app.Lesson{
			Number: kept.Number, Title: kept.Title, Duration: kept.Duration, HasVideo: kept.HasVideo, File: kept.File,
		})
		j.Lessons[i] = Lesson{
			Selected: kept.Selected, State: settled(kept.State), Error: kept.Error, Resolution: kept.Resolution, BytesTotal: -1,
			New: kept.New,
		}
	}
	j.Class = c
	return j
}

// settled is the state a kept lesson comes back with. One that was
// downloading was stopped before it was through, and starts over.
func settled(state string) app.LessonState {
	switch state {
	case app.LessonDone.String():
		return app.LessonDone
	case app.LessonExists.String():
		return app.LessonExists
	case app.LessonFailed.String():
		return app.LessonFailed
	case app.LessonNoVideo.String():
		return app.LessonNoVideo
	}
	return app.LessonPending
}

// Clear takes every class out of the list. The files that were downloaded
// stay. A queued or running job has to be cancelled first, and stays until
// it is.
func (q *Queue) Clear() error {
	q.mu.Lock()
	kept := q.jobs[:0]
	busy := false
	var discard []string
	for _, j := range q.jobs {
		if j.State == JobQueued || j.State == JobRunning || j.checking {
			kept = append(kept, j)
			busy = true
		} else if j.State == JobPaused {
			discard = append(discard, j.dir())
		}
	}
	cleared := len(kept) < len(q.jobs)
	q.jobs = kept
	q.mu.Unlock()
	discardPieces(discard)

	if cleared {
		q.changed()
	}
	if busy {
		return ErrRunning
	}
	return nil
}

// SetCollapsed says whether the window shows a class without its lessons. It
// is kept with the list, so that the next start shows the window as it was
// left.
func (q *Queue) SetCollapsed(id string, collapsed bool) error {
	q.mu.Lock()
	job := q.job(id)
	if job == nil {
		q.mu.Unlock()
		return ErrNotFound
	}
	changed := job.Collapsed != collapsed
	job.Collapsed = collapsed
	q.mu.Unlock()

	if changed {
		q.changed()
	}
	return nil
}
