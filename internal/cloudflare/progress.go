package cloudflare

import (
	"io"
	"sync"
	"time"
)

// Phases of a video download, as reported in VideoProgress.
const (
	PhaseAudio   = "audio"
	PhaseVideo   = "video"
	PhaseMerging = "merging"
)

// VideoProgress says how much of one video has been downloaded.
type VideoProgress struct {
	// OutputPath is the file the video will be saved as. It tells apart the
	// videos being downloaded at the same time.
	OutputPath string
	// Phase is PhaseAudio, PhaseVideo or PhaseMerging.
	Phase string
	// SegmentsDone and SegmentsTotal count the pieces of audio and video.
	SegmentsDone  int
	SegmentsTotal int
	// BytesDone counts everything received so far, audio and video. BytesTotal
	// is an estimate from the sizes known so far, or -1 until a segment
	// reports its size.
	BytesDone  int64
	BytesTotal int64
}

// progressInterval is how long to wait between two progress reports on the
// same video. A finished segment is always reported at once.
const progressInterval = 200 * time.Millisecond

// tracker adds up the downloads that make one video. Its methods may be
// called from any number of goroutines; a nil tracker does nothing.
type tracker struct {
	path string
	tell func(VideoProgress)

	mu         sync.Mutex
	phase      string
	total      int
	done       int
	bytes      int64
	knownBytes int64
	knownCount int
	last       time.Time
	reported   bool
}

// start begins a phase with n pieces to fetch.
func (t *tracker) start(phase string, n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.phase = phase
	t.total += n
	t.mu.Unlock()
	t.emit(true)
}

// size records the length of one piece, n < 0 when the server didn't say.
func (t *tracker) size(n int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if n >= 0 {
		t.knownBytes += n
		t.knownCount++
	}
	t.mu.Unlock()
}

// count makes the bytes read from r count towards the total.
func (t *tracker) count(r io.Reader) io.Reader {
	if t == nil {
		return r
	}
	return countingReader{r: r, add: t.read}
}

func (t *tracker) read(n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.bytes += int64(n)
	t.mu.Unlock()
	t.emit(false)
}

// kept counts a piece of n bytes that an earlier, paused run downloaded.
func (t *tracker) kept(n int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.knownBytes += n
	t.knownCount++
	t.bytes += n
	t.done++
	t.mu.Unlock()
	t.emit(false)
}

// finished marks a piece as completely downloaded.
func (t *tracker) finished() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.done++
	t.mu.Unlock()
	t.emit(true)
}

// merging reports that the download is over and the files are being joined.
func (t *tracker) merging() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.phase = PhaseMerging
	t.mu.Unlock()
	t.emit(true)
}

func (t *tracker) emit(force bool) {
	t.mu.Lock()
	now := time.Now()
	if !force && t.reported && now.Sub(t.last) < progressInterval {
		t.mu.Unlock()
		return
	}
	t.last, t.reported = now, true
	p := VideoProgress{
		OutputPath:    t.path,
		Phase:         t.phase,
		SegmentsDone:  t.done,
		SegmentsTotal: t.total,
		BytesDone:     t.bytes,
		BytesTotal:    -1,
	}
	if t.knownCount > 0 {
		// Pieces whose size isn't known yet are assumed to be average.
		average := t.knownBytes / int64(t.knownCount)
		p.BytesTotal = t.knownBytes + average*int64(t.total-t.knownCount)
	}
	t.mu.Unlock()
	t.tell(p)
}

type countingReader struct {
	r   io.Reader
	add func(n int)
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.add(n)
	}
	return n, err
}
