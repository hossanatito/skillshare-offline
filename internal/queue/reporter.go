package queue

import (
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
)

// reporter is the app.Reporter of one running job. It updates the job and
// tells the queue's owner about what changed.
type reporter struct {
	q   *Queue
	job *Job
}

func (r reporter) Log(level app.Level, msg string) {
	if r.q.hooks.Log != nil {
		r.q.hooks.Log(level, msg)
	}
}

func (r reporter) Lesson(u app.LessonUpdate) {
	q := r.q
	q.mu.Lock()
	if u.Number >= 1 && u.Number <= len(r.job.Lessons) {
		l := &r.job.Lessons[u.Number-1]
		l.State, l.Error, l.Resolution = u.State, errorText(u.Err), u.Resolution
		if u.State != app.LessonDownloading {
			l.Phase = ""
		}
	}
	q.mu.Unlock()
	q.changed()
}

func (r reporter) Progress(p app.Progress) {
	q := r.q
	q.mu.Lock()
	if p.Number >= 1 && p.Number <= len(r.job.Lessons) {
		l := &r.job.Lessons[p.Number-1]
		l.BytesDone, l.BytesTotal, l.Phase = p.BytesDone, p.BytesTotal, p.Phase
	}
	q.mu.Unlock()
}

func (r reporter) Resource(u app.ResourceUpdate) {
	q := r.q
	q.mu.Lock()
	r.job.setResource(ResourceView{Name: u.Name, Size: u.Size, State: u.State.String(), Error: errorText(u.Err)})
	q.mu.Unlock()
	q.changed()
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// setResource records a resource's state, adding it when it is new.
func (j *Job) setResource(v ResourceView) {
	for i, r := range j.Resources {
		if r.Name == v.Name {
			j.Resources[i] = v
			return
		}
	}
	j.Resources = append(j.Resources, v)
}

// speedWindow is how far back the download speed is measured.
const speedWindow = 8 * time.Second

type sample struct {
	at    time.Time
	bytes int64
}

// samples are the last bytes-received readings of a job, oldest first, taken
// each time the progress is read.
type samples struct {
	points []sample
}

func (s *samples) add(at time.Time, bytes int64) {
	s.points = append(s.points, sample{at: at, bytes: bytes})
	// Keep the newest reading that is older than the window as the baseline.
	drop := 0
	for drop < len(s.points)-2 && at.Sub(s.points[drop+1].at) > speedWindow {
		drop++
	}
	s.points = s.points[drop:]
}

// speed is the bytes per second received since the oldest reading, which is
// about speedWindow old. A stalled download slows down to zero as its
// readings are replaced by ones without change.
func (s *samples) speed() float64 {
	if len(s.points) < 2 {
		return 0
	}
	first, last := s.points[0], s.points[len(s.points)-1]
	seconds := last.at.Sub(first.at).Seconds()
	if seconds <= 0 {
		return 0
	}
	return float64(last.bytes-first.bytes) / seconds
}
