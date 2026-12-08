package queue

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// scheduleCheck is how often the queue looks at the clock while a class
// waits for its window, or downloads inside one, unless a test sets
// Queue.every.
var scheduleCheck = 30 * time.Second

// Window is the time of day downloads may run, in local time: from Start up
// to End, each a time since midnight. A window whose end comes before its
// start goes over midnight (22:00 to 06:00); one that starts when it ends is
// open all day.
type Window struct {
	Start, End time.Duration
}

// ParseWindow reads a window from two times of day like "01:00" and "07:30".
func ParseWindow(start, end string) (Window, error) {
	s, err := parseClock(start)
	if err != nil {
		return Window{}, err
	}
	e, err := parseClock(end)
	if err != nil {
		return Window{}, err
	}
	return Window{Start: s, End: e}, nil
}

// parseClock reads "HH:MM", 00:00 to 23:59.
func parseClock(s string) (time.Duration, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 || len(m) != 2 {
		return 0, fmt.Errorf("%q is no time of day: use hours and minutes, like 01:00", s)
	}
	return time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute, nil
}

// clock writes a time since midnight as "HH:MM".
func clock(d time.Duration) string {
	return fmt.Sprintf("%02d:%02d", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func (w Window) String() string { return clock(w.Start) + " to " + clock(w.End) }

// sinceMidnight is how far into its day t is.
func sinceMidnight(t time.Time) time.Duration {
	h, m, s := t.Clock()
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second + time.Duration(t.Nanosecond())
}

// at is the time of day d on t's day.
func at(t time.Time, d time.Duration) time.Time {
	y, mo, day := t.Date()
	return time.Date(y, mo, day, int(d/time.Hour), int(d%time.Hour/time.Minute), 0, 0, t.Location())
}

// Open reports whether downloads may run at t.
func (w Window) Open(t time.Time) bool {
	m := sinceMidnight(t)
	switch {
	case w.Start == w.End:
		return true
	case w.Start < w.End:
		return m >= w.Start && m < w.End
	default:
		return m >= w.Start || m < w.End
	}
}

// Opens returns when downloads may next run: t itself when the window is
// open.
func (w Window) Opens(t time.Time) time.Time {
	if w.Open(t) {
		return t
	}
	next := at(t, w.Start)
	if !next.After(t) {
		next = at(t.AddDate(0, 0, 1), w.Start)
	}
	return next
}
