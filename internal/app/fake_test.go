package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

const (
	testClassURL = "https://www.skillshare.com/en/classes/watercolor-basics/42"
	testUIDRoot  = "0123456789abcdef0123456789abcde"
)

// testClassJSON is what api.skillshare.com/classes/42 returns: three lessons,
// the middle one without a video.
const testClassJSON = `{
  "id": 42,
  "title": "Watercolor Basics",
  "web_url": "https://www.skillshare.com/en/classes/watercolor-basics/42",
  "num_videos": 3,
  "total_videos_duration": "1h 2m",
  "image_huge": "https://static.skillshare.com/images/42.jpg",
  "_embedded": {
    "teacher": {"id": 7, "full_name": "Ada Lovelace"},
    "sessions": {"_embedded": {"sessions": [
      {"title": "Welcome", "rank": 1, "video_duration": "10:00", "video_duration_seconds": 600,
       "_links": {"stream": {"href": "/sessions/1/stream"}}},
      {"title": "No video here", "rank": 2, "_links": {}},
      {"title": "Washes", "rank": 3, "video_duration": "12:30",
       "_links": {"stream": {"href": "/sessions/3/stream"}}}
    ]}}
  }
}`

// fakeSkillshare stands in for the Skillshare API, the class pages and the
// video CDN, all on one TLS test server.
type fakeSkillshare struct {
	*httptest.Server

	classStatus int    // 0 serves the class; anything else is returned as is
	guide       string // body of the project guide; "" answers 404

	mu       sync.Mutex
	files    map[string]string
	requests []string
	blocked  map[string]*blockedPath
	closed   chan struct{}
}

// blockedPath is a file whose request waits until the client gives up.
type blockedPath struct {
	arrived chan struct{}
	once    sync.Once
}

func newFakeSkillshare(t *testing.T) *fakeSkillshare {
	t.Helper()
	f := &fakeSkillshare{
		files:   map[string]string{},
		blocked: map[string]*blockedPath{},
		closed:  make(chan struct{}),
	}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		close(f.closed)
		f.CloseClientConnections()
		f.Close()
	})
	return f
}

func (f *fakeSkillshare) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	body, ok := f.files[r.URL.Path]
	block := f.blocked[r.URL.Path]
	guide, status := f.guide, f.classStatus
	f.requests = append(f.requests, r.Host+r.URL.Path)
	f.mu.Unlock()

	switch {
	case r.Host == "api.skillshare.com" && r.URL.Path == "/classes/42":
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		w.Write([]byte(testClassJSON))
		return
	case r.Host == "www.skillshare.com" && strings.HasSuffix(r.URL.Path, "/projects"):
		if guide == "" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(guide))
		return
	case r.Host == "api.skillshare.com" && strings.HasPrefix(r.URL.Path, "/sessions/"):
		n := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/sessions/"), "/stream")
		fmt.Fprintf(w, `{"url":"https://videodelivery.net/%s%s/manifest/video.m3u8"}`, testUIDRoot, n)
		return
	}

	if !ok {
		http.NotFound(w, r)
		return
	}
	if block != nil {
		// Promise the whole file, send the start, then go quiet.
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write([]byte(body[:4]))
		w.(http.Flusher).Flush()
		block.once.Do(func() { close(block.arrived) })
		select {
		case <-r.Context().Done():
		case <-f.closed:
		}
		return
	}
	w.Write([]byte(body))
}

// addVideo serves lesson n's video with the given number of segments. The
// stream has no separate audio, so no ffmpeg is needed to save it. It returns
// what the saved file should contain.
func (f *fakeSkillshare) addVideo(n string, segments int) string {
	uid := testUIDRoot + n
	f.add("/"+uid+"/manifest/video.m3u8", "#EXTM3U\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nstream_360.m3u8\n")

	var playlist, want strings.Builder
	playlist.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:1\n")
	playlist.WriteString("#EXT-X-MAP:URI=\"" + uid + "/v360/init.mp4\"\n")
	f.add("/"+uid+"/v360/init.mp4", "init"+n+"|")
	want.WriteString("init" + n + "|")
	for i := 0; i < segments; i++ {
		fmt.Fprintf(&playlist, "#EXTINF:1.0,\n%s/v360/seg_%d.m4s\n", uid, i)
		piece := fmt.Sprintf("%s:%d|", n, i)
		f.add(fmt.Sprintf("/%s/v360/seg_%d.m4s", uid, i), piece)
		want.WriteString(piece)
	}
	playlist.WriteString("#EXT-X-ENDLIST\n")
	f.add("/"+uid+"/manifest/stream_360.m3u8", playlist.String())
	return want.String()
}

// segmentPath is where lesson n's segment i is served.
func segmentPath(n string, i int) string {
	return fmt.Sprintf("/%s%s/v360/seg_%d.m4s", testUIDRoot, n, i)
}

// block makes path stall after its first bytes. The returned channel is
// closed once that request has come in.
func (f *fakeSkillshare) block(path string) <-chan struct{} {
	b := &blockedPath{arrived: make(chan struct{})}
	f.mu.Lock()
	f.blocked[path] = b
	f.mu.Unlock()
	return b.arrived
}

func (f *fakeSkillshare) add(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = body
}

func (f *fakeSkillshare) requested(part string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if strings.Contains(r, part) {
			return true
		}
	}
	return false
}

// transport sends every request to the fake and trusts its test certificate.
func (f *fakeSkillshare) transport() http.RoundTripper {
	addr := f.Listener.Addr().String()
	return &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // test certificate
	}
}

// use makes the package talk to the fake instead of the real sites, and
// returns a Skillshare client that does the same.
func (f *fakeSkillshare) use(t *testing.T) *skillshare.Client {
	t.Helper()
	oldVideos, oldResources := videoHTTPClient, resourceHTTPClient
	videoHTTPClient = &http.Client{Transport: f.transport()}
	resourceHTTPClient = newResourceHTTPClient(f.transport())
	t.Cleanup(func() { videoHTTPClient, resourceHTTPClient = oldVideos, oldResources })
	return skillshare.NewClient("session=secret", skillshare.WithTransport(f.transport()))
}

// recorded is one event a reporter got.
type recorded struct {
	kind     string // "log", "lesson", "progress" or "resource"
	level    Level
	msg      string
	lesson   LessonUpdate
	progress Progress
	resource ResourceUpdate
}

// recordingReporter remembers the events in the order they arrived, and
// fails the test if two arrive at the same time.
type recordingReporter struct {
	t      *testing.T
	inside atomic.Bool

	mu     sync.Mutex
	events []recorded
}

func (r *recordingReporter) add(e recorded) {
	if !r.inside.CompareAndSwap(false, true) {
		r.t.Errorf("%s event arrived while another was still being delivered", e.kind)
	}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	r.inside.Store(false)
}

func (r *recordingReporter) Log(level Level, msg string) {
	r.add(recorded{kind: "log", level: level, msg: msg})
}

func (r *recordingReporter) Lesson(u LessonUpdate) {
	r.add(recorded{kind: "lesson", lesson: u})
}

func (r *recordingReporter) Progress(p Progress) {
	r.add(recorded{kind: "progress", progress: p})
}

func (r *recordingReporter) Resource(u ResourceUpdate) {
	r.add(recorded{kind: "resource", resource: u})
}

func (r *recordingReporter) all() []recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recorded(nil), r.events...)
}

// logs returns the messages logged at level, in order.
func (r *recordingReporter) logs(level Level) []string {
	var out []string
	for _, e := range r.all() {
		if e.kind == "log" && e.level == level {
			out = append(out, e.msg)
		}
	}
	return out
}

// lessonStates returns the states lesson number went through, in order.
func (r *recordingReporter) lessonStates(number int) []LessonState {
	var out []LessonState
	for _, e := range r.all() {
		if e.kind == "lesson" && e.lesson.Number == number {
			out = append(out, e.lesson.State)
		}
	}
	return out
}

// lastLesson returns the last update for lesson number.
func (r *recordingReporter) lastLesson(number int) (LessonUpdate, bool) {
	var out LessonUpdate
	found := false
	for _, e := range r.all() {
		if e.kind == "lesson" && e.lesson.Number == number {
			out, found = e.lesson, true
		}
	}
	return out, found
}

// progressOf returns the progress reports for lesson number, in order.
func (r *recordingReporter) progressOf(number int) []Progress {
	var out []Progress
	for _, e := range r.all() {
		if e.kind == "progress" && e.progress.Number == number {
			out = append(out, e.progress)
		}
	}
	return out
}

// resources returns the resource updates, in order.
func (r *recordingReporter) resources() []ResourceUpdate {
	var out []ResourceUpdate
	for _, e := range r.all() {
		if e.kind == "resource" {
			out = append(out, e.resource)
		}
	}
	return out
}

func assertNoLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".segments_") || strings.Contains(e.Name(), ".part") {
			t.Errorf("leftover temporary file or folder: %s", e.Name())
		}
	}
}
