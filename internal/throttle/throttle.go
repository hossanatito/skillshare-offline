// Package throttle caps how fast downloads read, all of them together.
package throttle

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// chunk is the most one Read takes in one go, so that the wait is spread
// out instead of coming in large steps.
const chunk = 16 << 10

// Limiter shares a number of bytes per second between every reader it wraps.
// Its rate can change at any time, also while downloads run. A nil Limiter,
// or one with a rate of 0, does not limit.
type Limiter struct {
	mu     sync.Mutex
	rate   int64     // bytes per second; 0 is no limit
	tokens float64   // bytes that may be read now; below 0, the debt to wait off
	last   time.Time // when tokens was last brought up to date

	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// New returns a Limiter of bytesPerSecond; 0 is no limit.
func New(bytesPerSecond int64) *Limiter {
	l := &Limiter{now: time.Now, sleep: sleepCtx}
	l.SetRate(bytesPerSecond)
	return l
}

// SetRate changes the limit; 0 or less is no limit.
func (l *Limiter) SetRate(bytesPerSecond int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytesPerSecond < 0 {
		bytesPerSecond = 0
	}
	l.rate = bytesPerSecond
	l.tokens = 0
	l.last = l.now()
}

// Rate returns the limit in bytes per second; 0 is no limit.
func (l *Limiter) Rate() int64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rate
}

// take records that n bytes were read and returns how long the reader has to
// wait before it reads more.
func (l *Limiter) take(n int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return 0
	}
	now := l.now()
	l.tokens += now.Sub(l.last).Seconds() * float64(l.rate)
	l.last = now
	// At most a second's worth can be saved up, so that a pause is not
	// followed by a burst well over the limit.
	if burst := float64(l.rate); l.tokens > burst {
		l.tokens = burst
	}
	l.tokens -= float64(n)
	if l.tokens >= 0 {
		return 0
	}
	return time.Duration(-l.tokens / float64(l.rate) * float64(time.Second))
}

// Reader returns r, reading no faster than the limit allows together with
// every other reader of l. Cancelling ctx ends a wait at once.
func (l *Limiter) Reader(ctx context.Context, r io.Reader) io.Reader {
	if l == nil {
		return r
	}
	return &reader{ctx: ctx, r: r, l: l}
}

type reader struct {
	ctx context.Context
	r   io.Reader
	l   *Limiter
}

func (t *reader) Read(p []byte) (int, error) {
	if t.l.Rate() > 0 && len(p) > chunk {
		p = p[:chunk]
	}
	n, err := t.r.Read(p)
	if n > 0 {
		if wait := t.l.take(n); wait > 0 {
			if serr := t.l.sleep(t.ctx, wait); serr != nil {
				return n, serr
			}
		}
	}
	return n, err
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ParseRate reads a speed like "2M", "500K", "1.5MB" or "800000" (bytes)
// per second. "", "0" and "none" are no limit.
func ParseRate(s string) (int64, error) {
	orig := s
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/S"), "B")
	if s == "" || s == "0" || s == "NONE" {
		return 0, nil
	}
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, strings.TrimSuffix(s, "K")
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, strings.TrimSuffix(s, "M")
	case strings.HasSuffix(s, "G"):
		mult, s = 1<<30, strings.TrimSuffix(s, "G")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 || v*mult > 1<<40 {
		return 0, fmt.Errorf("invalid speed %q: use a number of bytes per second, or one like 500K or 2M", orig)
	}
	n := int64(v * mult)
	if n > 0 && n < 1<<10 {
		return 0, fmt.Errorf("speed %q is too low: the least is 1K", orig)
	}
	return n, nil
}
