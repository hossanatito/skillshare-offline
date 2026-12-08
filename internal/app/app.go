// Package app runs one class download: the resources, then the videos. Both
// the command-line tool and the desktop app call it, so it prints nothing
// itself; it reports what happens through a Reporter.
package app

import "github.com/hossanatito/skillshare-offline/internal/throttle"

// Level says how important a log message is.
type Level int

const (
	// LevelDebug messages are details for troubleshooting.
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

// Reporter is told what a download does. Run may call it from several
// goroutines, but one call at a time, so it needs no locking.
type Reporter interface {
	// Log receives the messages the command-line tool prints.
	Log(level Level, msg string)
	// Lesson reports that a lesson changed state.
	Lesson(LessonUpdate)
	// Progress reports how many bytes of a lesson's video have arrived.
	Progress(Progress)
	// Resource reports that a class resource changed state.
	Resource(ResourceUpdate)
}

// LessonState is where a lesson's video stands.
type LessonState int

const (
	// LessonPending means the video is still to be downloaded.
	LessonPending LessonState = iota
	LessonDownloading
	LessonDone
	// LessonExists means an earlier run already saved the video.
	LessonExists
	LessonFailed
	// LessonNoVideo means Skillshare lists the lesson without a video.
	LessonNoVideo
)

func (s LessonState) String() string {
	switch s {
	case LessonPending:
		return "pending"
	case LessonDownloading:
		return "downloading"
	case LessonDone:
		return "done"
	case LessonExists:
		return "exists"
	case LessonFailed:
		return "failed"
	case LessonNoVideo:
		return "novideo"
	}
	return "unknown"
}

// LessonUpdate reports a change of one lesson's state.
type LessonUpdate struct {
	// Number is the lesson's position in the class, starting at 1. It is also
	// the number its file name starts with.
	Number int
	State  LessonState
	// File is the saved video, when State is LessonDone.
	File string
	// Resolution is what was downloaded, e.g. "1280x720", when State is
	// LessonDone.
	Resolution string
	// Err says what went wrong, for LessonFailed and LessonNoVideo. Secrets
	// such as signed links are already removed from it.
	Err error
}

// Progress says how far one lesson's video is.
type Progress struct {
	Number int
	// Phase is "audio", "video" or "merging".
	Phase string
	// SegmentsDone and SegmentsTotal count the pieces of audio and video.
	SegmentsDone  int
	SegmentsTotal int
	// BytesDone counts everything received so far. BytesTotal is an estimate,
	// or -1 until a piece reports its size.
	BytesDone  int64
	BytesTotal int64
}

// ResourceState is where a class resource stands.
type ResourceState int

const (
	ResourceDownloading ResourceState = iota
	ResourceDone
	ResourceFailed
)

func (s ResourceState) String() string {
	switch s {
	case ResourceDownloading:
		return "downloading"
	case ResourceDone:
		return "done"
	}
	return "failed"
}

// ResourceUpdate reports a change of one class resource, such as an
// attachment or the project instructions.
type ResourceUpdate struct {
	Name  string
	Size  string // as Skillshare gives it, e.g. "2.3 MB"
	State ResourceState
	// Err says what went wrong, for ResourceFailed. Secrets are already
	// removed from it.
	Err error
}

// How much is downloaded at once when Options doesn't say.
const (
	DefaultParallelVideos = 2
	MaxParallelVideos     = 8
	MaxParallelSegments   = 16
)

// Options says what to download and how.
type Options struct {
	// Cookies is the Cookie header value LoadCookies returned.
	Cookies string
	// Quality is the highest quality to download, e.g. "720p". Empty means the
	// best available.
	Quality       string
	SkipVideos    bool
	SkipResources bool
	// SkipSubtitles leaves out the subtitles that are saved next to each
	// video when the class has them.
	SkipSubtitles bool
	// ParallelVideos is how many videos download at once (at most
	// MaxParallelVideos; 0 means DefaultParallelVideos).
	ParallelVideos int
	// ParallelSegments is how many pieces of each video download at once (at
	// most MaxParallelSegments; 0 means cloudflare.DefaultSegmentConcurrency).
	ParallelSegments int
	// Lessons lists the lessons to download, by Lesson.Number. nil means all.
	Lessons []int
	// FFmpeg is the ffmpeg executable that merges audio and video. Empty means
	// ffmpeg from PATH.
	FFmpeg string
	// Limiter, if set, caps the speed of every download of the run, videos
	// and resources together. It may be shared with other runs.
	Limiter *throttle.Limiter
}

// Result counts what a run did.
type Result struct {
	// VideosDone were downloaded now or were already there.
	VideosDone   int
	VideosFailed int
	// VideosTotal is how many lessons the run considered.
	VideosTotal     int
	ResourcesFailed int
}

// String names the level the way the log shows it.
func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	}
	return "unknown"
}
