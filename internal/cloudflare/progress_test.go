package cloudflare

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// collectProgress runs a download and returns what Progress was told, in
// order.
func collectProgress(t *testing.T, opts Options, manifestURL, out string) []VideoProgress {
	t.Helper()
	var mu sync.Mutex
	var reports []VideoProgress
	opts.Progress = func(p VideoProgress) {
		mu.Lock()
		reports = append(reports, p)
		mu.Unlock()
	}
	d := NewDownloader(opts)
	defer d.Close()
	if _, err := d.DownloadVideo(context.Background(), manifestURL, out, 0); err != nil {
		t.Fatal(err)
	}
	return reports
}

func TestDownloadVideoReportsProgress(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.addVideoOnly(8)
	dir := t.TempDir()
	out := filepath.Join(dir, "01. Intro.mp4")

	reports := collectProgress(t, Options{HTTPClient: cdn.client(), SegmentConcurrency: 4}, manifestURL(), out)
	if len(reports) < 3 {
		t.Fatalf("got %d reports, want at least the start, a segment and the merge", len(reports))
	}
	if len(reports) > 40 {
		t.Errorf("got %d reports; bytes should be reported at most a few times a second", len(reports))
	}

	// addVideoOnly has an init segment, so 8 segments make 9 pieces.
	first, last := reports[0], reports[len(reports)-1]
	if first.Phase != PhaseVideo || first.SegmentsDone != 0 || first.SegmentsTotal != 9 {
		t.Errorf("first report = %+v; want the video phase starting with 0 of 9 pieces", first)
	}
	if last.Phase != PhaseMerging || last.SegmentsDone != 9 || last.SegmentsTotal != 9 {
		t.Errorf("last report = %+v; want the merging phase with all 9 pieces done", last)
	}
	want := int64(len(expectedVideoOnly(720, 8)))
	if last.BytesDone != want || last.BytesTotal != want {
		t.Errorf("last report says %d of %d bytes, want %d of %d", last.BytesDone, last.BytesTotal, want, want)
	}
	for i, p := range reports {
		if p.OutputPath != out {
			t.Errorf("report %d is for %q, want %q", i, p.OutputPath, out)
		}
		if i > 0 && p.BytesDone < reports[i-1].BytesDone {
			t.Errorf("report %d: bytes went backwards from %d to %d", i, reports[i-1].BytesDone, p.BytesDone)
		}
	}
}

// TestProgressUnknownSize: when the server doesn't announce how big a
// segment is, the total stays unknown (-1) while the pieces are still counted.
func TestProgressUnknownSize(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/manifest/video.m3u8"):
			w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1,RESOLUTION=640x360\ns.m3u8\n"))
		case strings.HasSuffix(r.URL.Path, "/manifest/s.m3u8"):
			w.Write([]byte("#EXTM3U\n#EXTINF:1,\nseg0.ts\n#EXTINF:1,\nseg1.ts\n#EXT-X-ENDLIST\n"))
		default:
			w.Write([]byte("x"))
			w.(http.Flusher).Flush() // sends the body without announcing its length
		}
	}))
	defer srv.Close()

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // test certificate
	}}
	out := filepath.Join(t.TempDir(), "v.mp4")
	reports := collectProgress(t, Options{HTTPClient: client}, manifestURL(), out)

	last := reports[len(reports)-1]
	if last.BytesTotal != -1 {
		t.Errorf("total = %d, want -1 because no segment announced its size", last.BytesTotal)
	}
	if last.SegmentsDone != 2 || last.SegmentsTotal != 2 || last.BytesDone != 2 {
		t.Errorf("last report = %+v; want 2 of 2 pieces and 2 bytes", last)
	}
}

func TestFFmpegPathOption(t *testing.T) {
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckFFmpegAt(self); err != nil {
		t.Errorf("CheckFFmpegAt(existing executable) = %v, want nil", err)
	}
	if err := CheckFFmpegAt(filepath.Join(t.TempDir(), "no-ffmpeg-here")); err == nil {
		t.Error("CheckFFmpegAt(missing path) = nil, want an error")
	}
	// An empty path means the same as the default: ffmpeg from PATH.
	if withDefault, byDefault := CheckFFmpegAt(""), CheckFFmpeg(); (withDefault == nil) != (byDefault == nil) {
		t.Errorf(`CheckFFmpegAt("") = %v but CheckFFmpeg() = %v; want the same answer`, withDefault, byDefault)
	}

	d := NewDownloader(Options{FFmpegPath: `/opt/tools/ffmpeg`})
	if got := d.ffmpegCommand(); got != `/opt/tools/ffmpeg` {
		t.Errorf("ffmpegCommand() = %q, want the configured path", got)
	}
	d = NewDownloader(Options{})
	if got := d.ffmpegCommand(); got != ffmpegBinary {
		t.Errorf("ffmpegCommand() = %q, want the default %q", got, ffmpegBinary)
	}
}
