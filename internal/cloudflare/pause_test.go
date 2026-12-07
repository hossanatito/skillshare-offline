package cloudflare

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// count returns how often path was asked for.
func (c *fakeCDN) count(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, p := range c.requests {
		if p == path {
			n++
		}
	}
	return n
}

// pauseAt downloads the video until segment stop of the 720p stream is asked
// for, and pauses it there.
func pauseAt(t *testing.T, cdn *fakeCDN, d *Downloader, out string, stop int, cause error) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stopAt := "/" + testUID + "/v720/seg_" + itoa(stop) + ".m4s"
	cdn.mu.Lock()
	cdn.onRequest = func(path string) {
		if path == stopAt {
			cancel(cause)
		}
	}
	cdn.mu.Unlock()
	if _, err := d.DownloadVideo(ctx, manifestURL(), out, 0); err == nil {
		t.Fatal("the download was not stopped")
	}
	cdn.mu.Lock()
	cdn.onRequest = nil
	cdn.mu.Unlock()
}

func itoa(i int) string { return string(rune('0' + i)) }

func TestPausedDownloadResumesFromItsPieces(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.addVideoOnly(8)
	for p := range cdn.delays {
		cdn.delays[p] = 0
	}
	d := NewDownloader(Options{HTTPClient: cdn.client(), SegmentConcurrency: 1})
	defer d.Close()
	dir := t.TempDir()
	out := filepath.Join(dir, "01. Intro.mp4")

	pauseAt(t, cdn, d, out, 5, ErrPaused)
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("a paused download saved the video")
	}
	pieces, _ := os.ReadDir(filepath.Join(dir, ".segments_01. Intro.mp4"))
	if len(pieces) < 5 {
		t.Fatalf("the paused download kept %d files, want the init piece, 4 segments and the stream's name", len(pieces))
	}

	if _, err := d.DownloadVideo(context.Background(), manifestURL(), out, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != expectedVideoOnly(720, 8) {
		t.Errorf("content = %q\nwant      %q", got, expectedVideoOnly(720, 8))
	}
	for i := 0; i < 5; i++ {
		if n := cdn.count("/" + testUID + "/v720/seg_" + itoa(i) + ".m4s"); n != 1 {
			t.Errorf("segment %d was downloaded %d times, want once", i, n)
		}
	}
	if n := cdn.count("/" + testUID + "/v720/init.mp4"); n != 1 {
		t.Errorf("the init piece was downloaded %d times, want once", n)
	}
	assertNoLeftovers(t, dir)
}

func TestCancelledDownloadKeepsNoPieces(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.addVideoOnly(8)
	d := NewDownloader(Options{HTTPClient: cdn.client(), SegmentConcurrency: 1})
	defer d.Close()
	dir := t.TempDir()
	pauseAt(t, cdn, d, filepath.Join(dir, "01. Intro.mp4"), 5, context.Canceled)
	assertNoLeftovers(t, dir)
}

func TestPiecesOfAnotherQualityAreThrownAway(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.addVideoOnly(8)
	d := NewDownloader(Options{HTTPClient: cdn.client(), SegmentConcurrency: 1})
	defer d.Close()
	dir := t.TempDir()
	out := filepath.Join(dir, "01. Intro.mp4")
	pauseAt(t, cdn, d, out, 5, ErrPaused)

	// Resumed at 360p: none of the 720p pieces may end up in the file.
	if _, err := d.DownloadVideo(context.Background(), manifestURL(), out, 360); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != expectedVideoOnly(360, 8) || strings.Contains(string(got), "720") {
		t.Errorf("content = %q, want only 360p pieces", got)
	}
	assertNoLeftovers(t, dir)
}

func TestErrPausedIsACause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(ErrPaused)
	if !errors.Is(context.Cause(ctx), ErrPaused) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Error("a paused context should read as cancelled, with ErrPaused as its cause")
	}
}
