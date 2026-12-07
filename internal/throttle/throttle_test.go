package throttle

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock moves only when a reader sleeps, so the tests are exact and
// instant.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
	return nil
}

func limited(rate int64) (*Limiter, *fakeClock) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	l := &Limiter{now: c.now, sleep: c.sleep}
	l.SetRate(rate)
	return l, c
}

func TestLimitHoldsTheRate(t *testing.T) {
	l, clock := limited(100 << 10) // 100 KB/s
	start := clock.now()
	n, err := io.Copy(io.Discard, l.Reader(context.Background(), bytes.NewReader(make([]byte, 1<<20))))
	if err != nil || n != 1<<20 {
		t.Fatalf("copied %d, %v", n, err)
	}
	took := clock.now().Sub(start)
	if took < 10*time.Second || took > 10500*time.Millisecond {
		t.Errorf("1 MB at 100 KB/s took %s, want about 10s", took)
	}
}

func TestReadersShareTheLimit(t *testing.T) {
	l, clock := limited(100 << 10)
	start := clock.now()
	a := l.Reader(context.Background(), bytes.NewReader(make([]byte, 512<<10)))
	b := l.Reader(context.Background(), bytes.NewReader(make([]byte, 512<<10)))
	buf := make([]byte, 32<<10)
	for {
		na, _ := a.Read(buf)
		nb, _ := b.Read(buf)
		if na == 0 && nb == 0 {
			break
		}
	}
	if took := clock.now().Sub(start); took < 10*time.Second {
		t.Errorf("two readers of 512 KB at 100 KB/s together took %s, want about 10s", took)
	}
}

func TestNoLimit(t *testing.T) {
	l, clock := limited(0)
	start := clock.now()
	io.Copy(io.Discard, l.Reader(context.Background(), bytes.NewReader(make([]byte, 4<<20))))
	if clock.now() != start {
		t.Error("a reader without a limit waited")
	}
	var nilLimiter *Limiter
	r := strings.NewReader("x")
	if nilLimiter.Reader(context.Background(), r) != r {
		t.Error("a nil limiter should hand the reader back")
	}
}

func TestRateChangesWhileReading(t *testing.T) {
	l, clock := limited(10 << 10)
	r := l.Reader(context.Background(), bytes.NewReader(make([]byte, 1<<20)))
	buf := make([]byte, 16<<10)
	r.Read(buf)
	l.SetRate(0)
	before := clock.now()
	io.Copy(io.Discard, r)
	if clock.now() != before {
		t.Error("lifting the limit did not apply to a reader on its way")
	}
}

func TestCancelEndsTheWait(t *testing.T) {
	l := New(1 << 10) // 1 KB/s, real clock
	ctx, cancel := context.WithCancel(context.Background())
	r := l.Reader(ctx, bytes.NewReader(make([]byte, 64<<10)))
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, r)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelling did not end the wait")
	}
}

func TestParseRate(t *testing.T) {
	good := map[string]int64{"": 0, "0": 0, "none": 0, "2M": 2 << 20, "500k": 500 << 10, "1.5MB": 3 << 19, "800000": 800000, "2M/s": 2 << 20}
	for in, want := range good {
		if got, err := ParseRate(in); err != nil || got != want {
			t.Errorf("ParseRate(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"fast", "-1M", "100", "2X"} {
		if _, err := ParseRate(in); err == nil {
			t.Errorf("ParseRate(%q) gave no error", in)
		}
	}
}
