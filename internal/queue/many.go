package queue

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"

	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// AddResult says what became of one address given to AddMany.
type AddResult struct {
	// URL is the address as it was found in the text.
	URL string `json:"url"`
	// ID is the job's, when the class was put in the list. Its details may
	// still have failed to load; then Error says why, as on the card.
	ID string `json:"id,omitempty"`
	// Duplicate says the class was in the list already, or earlier in the
	// same text, and was skipped.
	Duplicate bool `json:"duplicate,omitempty"`
	// Error says why the address was not added, or why its details could
	// not be read.
	Error string `json:"error,omitempty"`
}

// loadAtOnce is how many classes AddMany reads at the same time.
const loadAtOnce = 3

// AddMany puts every class address in text in the list, in the order they
// come, and reads their details a few at a time. Addresses may be on lines
// of their own, or separated by spaces, commas or nothing at all, as when
// a text box dropped the line breaks. Words that are no web address are
// ignored; an address that is no Skillshare class is reported.
func (q *Queue) AddMany(ctx context.Context, text string) ([]AddResult, error) {
	addresses := Addresses(text)
	if len(addresses) == 0 {
		return nil, ErrNoAddress
	}
	results := make([]AddResult, len(addresses))
	jobs := make([]*Job, len(addresses))
	seen := map[int]bool{}
	q.mu.Lock()
	for i, address := range addresses {
		results[i].URL = address
		classID, err := skillshare.ParseCourseURL(address)
		switch {
		case err != nil:
			results[i].Error = "not the address of a class"
			if _, terr := skillshare.ParseTeacherURL(address); terr == nil {
				results[i].Error = "a teacher's profile; add it on its own to pick its classes"
			}
			continue
		case seen[classID]:
			results[i].Duplicate, results[i].Error = true, "already earlier in the list you pasted"
			continue
		}
		seen[classID] = true
		job, err := q.newJob(address, classID)
		switch {
		case errors.Is(err, ErrDuplicate):
			results[i].Duplicate, results[i].Error = true, err.Error()
		case err != nil:
			results[i].Error = err.Error()
		default:
			jobs[i], results[i].ID = job, job.ID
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
			if _, err := q.loadNew(ctx, job); err != nil {
				results[i].Error = err.Error()
			}
		}()
	}
	wg.Wait()
	return results, nil
}

// addressStart is where a web address starts, even right after another.
var addressStart = regexp.MustCompile(`(?i)https?://|www\.|skillshare\.com/`)

// Addresses picks the web addresses out of text: anything starting with
// http(s)://, www. or skillshare.com/, up to the next space, comma,
// semicolon, quote or bracket, or the start of the next address.
func Addresses(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ',' || r == ';' || r == '"' || r == '\'' || r == '<' || r == '>' || r == '(' || r == ')'
	})
	var out []string
	for _, f := range fields {
		for len(f) > 0 {
			loc := addressStart.FindStringIndex(f)
			if loc == nil {
				break
			}
			f = f[loc[0]:]
			// The next address begins where another start is found, past
			// this one's own. "https://www.skillshare.com/" has three starts
			// in a row that belong together.
			end := len(f)
			rest := skipStarts(f)
			if next := nextStart(f[rest:]); next >= 0 {
				end = rest + next
			}
			out = append(out, strings.TrimRight(f[:end], ".!?"))
			f = f[end:]
		}
	}
	return out
}

// skipStarts is how far the address starts at the beginning of s run on,
// as in "https://www.skillshare.com/".
func skipStarts(s string) int {
	at := 0
	for {
		loc := addressStart.FindStringIndex(s[at:])
		if loc == nil || loc[0] != 0 {
			return at
		}
		at += loc[1]
	}
}

// nextStart is where in s the next address starts, past the first path
// character, or -1.
func nextStart(s string) int {
	loc := addressStart.FindStringIndex(s)
	if loc == nil {
		return -1
	}
	return loc[0]
}
