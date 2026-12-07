package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/fsutil"
)

// nearTheEnd is how close to its end a lesson counts as watched: the last
// few seconds are usually an outro. A short lesson has to be watched to
// within a twentieth of its length.
const nearTheEnd = 15 * time.Second

// watchedAt is where a lesson of duration seconds counts as watched.
func watchedAt(duration float64) float64 {
	return duration - min(nearTheEnd.Seconds(), duration/20)
}

// Watch is how far one lesson was watched.
type Watch struct {
	// Position is where watching stopped, in seconds.
	Position float64 `json:"position"`
	// Watched says the lesson was seen to (nearly) the end. It stays true
	// when the lesson is watched again from the start.
	Watched bool      `json:"watched,omitempty"`
	Updated time.Time `json:"updated"`
}

// Progress remembers how far each lesson was watched, by class folder and
// video file, in a file of its own. It is safe for use by several goroutines.
type Progress struct {
	path string

	mu      sync.Mutex
	classes map[string]map[string]Watch
}

// OpenProgress reads the progress kept at path. A missing file is no
// progress yet; a damaged one is set aside and reported, and the progress
// starts over.
func OpenProgress(path string) (*Progress, error) {
	p := &Progress{path: path, classes: map[string]map[string]Watch{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p.classes); err != nil {
		p.classes = map[string]map[string]Watch{}
		os.Rename(path, path+".broken")
		return p, fmt.Errorf("the watch progress in %s could not be read and starts over: %w", path, err)
	}
	if p.classes == nil {
		p.classes = map[string]map[string]Watch{}
	}
	return p, nil
}

// Get returns how far a lesson was watched.
func (p *Progress) Get(folder, file string) Watch {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.classes[folder][file]
}

// Set records that a lesson of duration seconds was watched up to position
// seconds, and saves the progress. Reaching the end marks it watched.
func (p *Progress) Set(folder, file string, position, duration float64) (Watch, error) {
	if !plainName(folder) || !plainName(file) {
		return Watch{}, ErrNotServable
	}
	if position < 0 || position != position { // negative or NaN
		position = 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.classes[folder][file]
	w.Position = position
	if duration > 0 && position >= watchedAt(duration) {
		w.Watched = true
		w.Position = 0 // the next time starts from the beginning
	}
	w.Updated = time.Now().UTC().Truncate(time.Second)
	if p.classes[folder] == nil {
		p.classes[folder] = map[string]Watch{}
	}
	p.classes[folder][file] = w
	return w, p.save()
}

// SetWatched marks a lesson watched or not, and saves the progress.
func (p *Progress) SetWatched(folder, file string, watched bool) error {
	if !plainName(folder) || !plainName(file) {
		return ErrNotServable
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.classes[folder][file]
	w.Watched, w.Position = watched, 0
	w.Updated = time.Now().UTC().Truncate(time.Second)
	if p.classes[folder] == nil {
		p.classes[folder] = map[string]Watch{}
	}
	p.classes[folder][file] = w
	return p.save()
}

// Apply fills in Position and Watched of every lesson of classes.
func (p *Progress) Apply(classes []Class) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range classes {
		for j := range classes[i].Lessons {
			l := &classes[i].Lessons[j]
			w := p.classes[classes[i].Folder][l.File]
			l.Position, l.Watched = w.Position, w.Watched
		}
	}
}

// save writes the progress file. The caller holds p.mu.
func (p *Progress) save() error {
	if p.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(p.classes, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
		return err
	}
	return fsutil.CopyToFileAtomic(p.path, bytes.NewReader(data))
}
