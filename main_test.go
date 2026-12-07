package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
)

func TestSummaryError(t *testing.T) {
	if err := summaryError(0, 10, 0); err != nil {
		t.Errorf("all succeeded: err = %v, want nil", err)
	}
	if err := summaryError(2, 10, 0); err == nil || !strings.Contains(err.Error(), "2 of 10 videos failed") {
		t.Errorf("video failures: err = %v", err)
	}
	if err := summaryError(0, 0, 3); err == nil || !strings.Contains(err.Error(), "3 resources failed") {
		t.Errorf("resource failures: err = %v", err)
	}
	if err := summaryError(1, 5, 1); err == nil || !strings.Contains(err.Error(), "1 of 5 videos failed, 1 resources failed") {
		t.Errorf("both: err = %v", err)
	}
}

func TestConfigFlagsAndValidate(t *testing.T) {
	parse := func(args ...string) (Config, error) {
		var c Config
		fs := c.Flags()
		fs.SetOutput(io.Discard)
		if err := fs.Parse(args); err != nil {
			return c, err
		}
		return c, c.validate()
	}

	c, err := parse("--url", "https://www.skillshare.com/en/classes/x/1")
	if err != nil {
		t.Fatal(err)
	}
	if c.ParallelVideos != 2 || c.ParallelSegments != 4 {
		t.Errorf("defaults = %d videos x %d segments, want 2 x 4", c.ParallelVideos, c.ParallelSegments)
	}
	if c.ParallelVideos*c.ParallelSegments > 10 {
		t.Errorf("default connections = %d, want a modest number", c.ParallelVideos*c.ParallelSegments)
	}

	c, err = parse("-c", "u", "--parallel-videos", "1", "--parallel-segments", "16", "-q", "720p")
	if err != nil || c.ParallelVideos != 1 || c.ParallelSegments != 16 {
		t.Errorf("custom values: %+v, %v", c, err)
	}

	bad := map[string][]string{
		"no url":            {},
		"videos too low":    {"-c", "u", "--parallel-videos", "0"},
		"videos too high":   {"-c", "u", "--parallel-videos", "9"},
		"segments too high": {"-c", "u", "--parallel-segments", "17"},
		"segments negative": {"-c", "u", "--parallel-segments", "-1"},
		"bad quality":       {"-c", "u", "-q", "hd"},
		"nothing to do":     {"-c", "u", "--skip-videos", "--skip-resources"},
		"not a number":      {"-c", "u", "--parallel-videos", "two"},
	}
	for name, args := range bad {
		if _, err := parse(args...); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// TestParallelSegmentsLimit checks the downloader never runs more segment
// downloads at once than asked.
func TestParallelSegmentsLimit(t *testing.T) {
	var mu sync.Mutex
	running, peak := 0, 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const uid = "0123456789abcdef0123456789abcdef"
		switch {
		case r.URL.Path == "/"+uid+"/manifest/video.m3u8":
			w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1,RESOLUTION=640x360\ns.m3u8\n"))
		case r.URL.Path == "/"+uid+"/manifest/s.m3u8":
			var b strings.Builder
			b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:1\n")
			for i := 0; i < 24; i++ {
				fmt.Fprintf(&b, "#EXTINF:1,\nseg%d.ts\n", i)
			}
			b.WriteString("#EXT-X-ENDLIST\n")
			w.Write([]byte(b.String()))
		default:
			mu.Lock()
			running++
			if running > peak {
				peak = running
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			w.Write([]byte("x"))
		}
	}))
	defer srv.Close()

	addr := srv.Listener.Addr().String()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // test certificate
	}}
	d := cloudflare.NewDownloader(cloudflare.Options{HTTPClient: client, SegmentConcurrency: 3})
	defer d.Close()

	out := filepath.Join(t.TempDir(), "v.mp4")
	if _, err := d.DownloadVideo(context.Background(), "https://videodelivery.net/0123456789abcdef0123456789abcdef/manifest/video.m3u8", out, 0); err != nil {
		t.Fatal(err)
	}
	if peak > 3 {
		t.Errorf("peak parallel segment downloads = %d, want <= 3", peak)
	}
	if peak < 2 {
		t.Errorf("peak = %d; downloads don't seem to run in parallel at all", peak)
	}
}
