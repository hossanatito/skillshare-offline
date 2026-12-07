package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// videoHTTPClient downloads video segments. nil means the downloader's own
// client, which sends a Firefox TLS fingerprint. Tests use it to talk to a
// local server.
var videoHTTPClient *http.Client

// Run downloads the class: its resources first, then the videos of the
// selected lessons (see Options.Lessons).
//
// It returns when everything is finished or failed, or when ctx is cancelled.
// Downloads that are still running are always waited for, so no ffmpeg process
// or partial file outlives it. Cancelling ctx returns the ctx's error.
func (c *Class) Run(ctx context.Context, client *skillshare.Client, o Options, reporter Reporter) (Result, error) {
	maxHeight, err := cloudflare.ParseQuality(o.Quality)
	if err != nil {
		return Result{}, err
	}
	videos := clamp(o.ParallelVideos, DefaultParallelVideos, MaxParallelVideos)
	segments := clamp(o.ParallelSegments, cloudflare.DefaultSegmentConcurrency, MaxParallelSegments)

	// Fail before downloading anything if ffmpeg is missing.
	if !o.SkipVideos {
		if err := cloudflare.CheckFFmpegAt(o.FFmpeg); err != nil {
			return Result{}, err
		}
	}

	// Videos download in parallel, so the reporter is called from several
	// goroutines. One call at a time keeps the events in order.
	rep := serialReporter{rep: reporter}

	// Describe the class in its folder, so the library can show it offline.
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return Result{}, err
	}
	if err := c.saveCover(ctx); err != nil && ctx.Err() == nil {
		rep.Log(LevelDebug, fmt.Sprintf("Class picture not saved: %v", redact.Error(err)))
	}
	if err := c.writeInfo(); err != nil {
		rep.Log(LevelWarn, fmt.Sprintf("Could not save %s: %v", InfoFile, err))
	}

	var res Result
	if !o.SkipResources {
		resourceDir := filepath.Join(c.Dir, "resources")
		os.MkdirAll(resourceDir, 0o755)

		targetURL := c.webURL
		if targetURL == "" {
			targetURL = c.courseURL
		}

		rep.Log(LevelInfo, "Fetching resources...")
		res.ResourcesFailed = downloadResources(ctx, client, targetURL, resourceDir, o.Cookies, o.Limiter, &rep)

		if empty, _ := os.ReadDir(resourceDir); len(empty) == 0 {
			os.Remove(resourceDir)
		}
	}

	if o.SkipVideos {
		rep.Log(LevelInfo, "Skipping video downloads as requested")
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		return res, nil
	}

	lessons := c.Lessons
	totalLessons := len(lessons)

	// Reuse videos saved under a different lesson number by an earlier run.
	wanted := make([]string, len(lessons))
	// Each video's progress is reported by its output path; map it back.
	numbers := make(map[string]int, len(lessons))
	for i, lesson := range lessons {
		wanted[i] = lesson.File
		numbers[filepath.Join(c.Dir, lesson.File)] = i + 1
	}

	downloader := cloudflare.NewDownloader(cloudflare.Options{
		SegmentConcurrency: segments,
		HTTPClient:         videoHTTPClient,
		FFmpegPath:         o.FFmpeg,
		Limiter:            o.Limiter,
		Progress: func(p cloudflare.VideoProgress) {
			rep.Progress(Progress{
				Number:        numbers[p.OutputPath],
				Phase:         p.Phase,
				SegmentsDone:  p.SegmentsDone,
				SegmentsTotal: p.SegmentsTotal,
				BytesDone:     p.BytesDone,
				BytesTotal:    p.BytesTotal,
			})
		},
	})
	defer downloader.Close()

	// subtitles saves lesson i's subtitles next to its video. Missing
	// subtitles never fail the lesson.
	subtitles := func(i int, videoURL, video string, existed bool) {
		if o.SkipSubtitles || ctx.Err() != nil || (existed && hasSubtitles(video)) {
			return
		}
		saved, err := downloader.DownloadSubtitles(ctx, videoURL, video)
		if err != nil && ctx.Err() == nil {
			rep.Log(LevelWarn, fmt.Sprintf("[%d] Subtitles not saved: %v", i+1, redact.Error(err)))
		}
		if len(saved) > 0 {
			rep.Log(LevelDebug, fmt.Sprintf("[%d] Saved %d subtitle file(s)", i+1, len(saved)))
		}
	}

	renamed, err := reuseRenumberedVideos(c.Dir, wanted)
	for _, line := range renamed {
		rep.Log(LevelInfo, "Renumbered: "+line)
	}
	if err != nil {
		rep.Log(LevelWarn, fmt.Sprintf("Could not renumber existing videos: %v", err))
	}

	selected := make([]bool, len(lessons))
	if len(o.Lessons) == 0 {
		for i := range selected {
			selected[i] = true
		}
	} else {
		for _, n := range o.Lessons {
			if n >= 1 && n <= len(selected) {
				selected[n-1] = true
			}
		}
	}
	for _, s := range selected {
		if s {
			res.VideosTotal++
		}
	}

	rep.Log(LevelInfo, fmt.Sprintf("Downloading %d videos...", totalLessons))

	var successCount int32
	var failCount int32
	var wg sync.WaitGroup
	sem := make(chan struct{}, videos)

	for i, lesson := range lessons {
		if !selected[i] {
			continue
		}
		if ctx.Err() != nil {
			break // cancelled: start nothing new, but wait for running downloads below
		}

		wg.Add(1)
		go func(i int, lesson Lesson) {
			defer wg.Done()

			select {
			case sem <- struct{}{}: // Acquire
			case <-ctx.Done():
				return // Context cancelled
			}
			defer func() { <-sem }() // Release

			if ctx.Err() != nil {
				return
			}

			rep.Log(LevelDebug, fmt.Sprintf("[%d/%d] Starting: %s", i+1, totalLessons, lesson.Title))

			if !lesson.HasVideo {
				rep.Log(LevelWarn, fmt.Sprintf("[%d] No stream URL available", i+1))
				rep.Lesson(LessonUpdate{Number: i + 1, State: LessonNoVideo})
				atomic.AddInt32(&failCount, 1)
				return
			}

			videoURL, err := client.GetVideoStreamURL(ctx, lesson.streamURL)
			if err != nil {
				err = redact.Error(err)
				rep.Log(LevelWarn, fmt.Sprintf("[%d] Failed to get video URL: %v", i+1, err))
				state := LessonFailed
				if ctx.Err() != nil {
					state = LessonPending // interrupted rather than broken; worth trying again
				}
				rep.Lesson(LessonUpdate{Number: i + 1, State: state, Err: err})
				atomic.AddInt32(&failCount, 1)
				return
			}

			outputFile := filepath.Join(c.Dir, lesson.File)

			if _, err := os.Stat(outputFile); err == nil {
				rep.Log(LevelDebug, fmt.Sprintf("[%d/%d] Exists: %s", i+1, totalLessons, lesson.Title))
				rep.Lesson(LessonUpdate{Number: i + 1, State: LessonExists, File: outputFile})
				atomic.AddInt32(&successCount, 1)
				subtitles(i, videoURL, outputFile, true)
				return
			}

			rep.Log(LevelInfo, fmt.Sprintf("Downloading [%d/%d]: %s", i+1, totalLessons, lesson.Title))
			rep.Lesson(LessonUpdate{Number: i + 1, State: LessonDownloading})
			resolution, err := downloader.DownloadVideo(ctx, videoURL, outputFile, maxHeight)
			if err != nil {
				if ctx.Err() == nil {
					err = redact.Error(err)
					rep.Log(LevelError, fmt.Sprintf("[%d] Download failed: %v", i+1, err))
					rep.Lesson(LessonUpdate{Number: i + 1, State: LessonFailed, Err: err})
				} else {
					rep.Lesson(LessonUpdate{Number: i + 1, State: LessonPending})
				}
				atomic.AddInt32(&failCount, 1)
				return
			}

			rep.Lesson(LessonUpdate{Number: i + 1, State: LessonDone, File: outputFile, Resolution: resolution})
			rep.Log(LevelDebug, fmt.Sprintf("[%d/%d] Saved at %s: %s", i+1, totalLessons, resolution, lesson.Title))
			atomic.AddInt32(&successCount, 1)
			subtitles(i, videoURL, outputFile, false)
		}(i, lesson)
	}

	// Always wait, even when cancelled, so ffmpeg and partial files are
	// cleaned up before Run returns.
	wg.Wait()

	if err := c.writePlaylist(); err != nil {
		rep.Log(LevelWarn, fmt.Sprintf("Could not save %s: %v", PlaylistFile, err))
	}

	res.VideosDone = int(successCount)
	res.VideosFailed = int(failCount)

	if ctx.Err() != nil {
		rep.Log(LevelInfo, "Process interrupted. Exiting gracefully...")
		return res, ctx.Err()
	}
	return res, nil
}

// clamp returns v, or def when it is below 1 and max when it is above max.
func clamp(v, def, max int) int {
	switch {
	case v < 1:
		return def
	case v > max:
		return max
	}
	return v
}

// serialReporter hands every event to another reporter one call at a time.
type serialReporter struct {
	mu  sync.Mutex
	rep Reporter
}

func (s *serialReporter) Log(level Level, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.Log(level, msg)
}

func (s *serialReporter) Lesson(u LessonUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.Lesson(u)
}

func (s *serialReporter) Progress(p Progress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.Progress(p)
}

func (s *serialReporter) Resource(u ResourceUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.Resource(u)
}

// hasSubtitles reports whether a subtitle file sits next to the video: its
// name without the extension, then anything, then ".vtt".
func hasSubtitles(video string) bool {
	base := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	entries, err := os.ReadDir(filepath.Dir(video))
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, base+".") && strings.HasSuffix(strings.ToLower(name), ".vtt") && !strings.Contains(name, ".part.") {
			return true
		}
	}
	return false
}

// DiscardPieces removes what paused downloads kept in a class folder (see
// cloudflare.ErrPaused), for a class that won't be resumed.
func DiscardPieces(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var first error
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".segments_") {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}
