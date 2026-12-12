//go:build windows

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/desktop"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// loadTimeout bounds how long reading a class' details may take.
const loadTimeout = 90 * time.Second

// newQueue makes the list of classes, which does its work through the
// functions below.
func (s *Service) newQueue() *queue.Queue {
	return queue.New(queue.Deps{
		Load:     s.loadClass,
		Run:      s.runClass,
		Defaults: s.defaults,
		Check:    s.checkRun,
	}, queue.Hooks{
		Changed: func() {
			s.dirty.Store(true)
			s.historyDirty.Store(true)
		},
		Log:      s.logLine,
		Finished: s.finished,
	})
}

// defaults are the settings as they are now. They are read every time a job
// starts, so a change applies to the next class.
func (s *Service) defaults() queue.Defaults {
	s.mu.Lock()
	defer s.mu.Unlock()
	return queue.Defaults{
		OutputDir:        s.settings.OutputDir,
		Quality:          s.settings.DefaultQuality,
		FFmpeg:           s.ffmpeg(),
		ParallelVideos:   s.settings.ParallelVideos,
		ParallelSegments: s.settings.ParallelSegments,
		SkipSubtitles:    !s.settings.Subtitles,
	}
}

// ffmpeg is the program that saves videos, or "" when there is none. The
// caller holds s.mu.
func (s *Service) ffmpeg() string {
	path, _ := desktop.FindFFmpeg(s.settings.FFmpegPath, s.appDir)
	return path
}

// cookies reads the cookies file as it is now. It is read again for every
// class, so that a newly exported file is used without restarting the app.
// The cookies stay in this process; the window only ever sees the file's
// path.
func (s *Service) cookies() (string, error) {
	s.mu.Lock()
	path := s.settings.CookieFile
	s.mu.Unlock()
	if path == "" {
		return "", fmt.Errorf("choose the cookies.txt that signs you in first")
	}
	return app.LoadCookies(path)
}

// loadClass reads a class' details and the qualities it offers. The
// qualities are a convenience for the window: without them it offers the best
// one, so their absence is no reason to give up on the class.
func (s *Service) loadClass(ctx context.Context, courseURL, outputDir string) (*app.Class, []cloudflare.Resolution, error) {
	if err := s.requireLicense(ctx); err != nil {
		return nil, nil, err
	}
	cookies, err := s.cookies()
	if err != nil {
		return nil, nil, redact.Error(err)
	}
	client := skillshare.NewClient(cookies)

	class, err := app.LoadClass(ctx, client, courseURL, outputDir)
	if err != nil {
		return nil, nil, redact.Error(fmt.Errorf("failed to fetch class data: %w", err))
	}

	s.saveThumbnail(class)

	s.mu.Lock()
	ffmpeg := s.ffmpeg()
	s.mu.Unlock()
	downloader := cloudflare.NewDownloader(cloudflare.Options{FFmpegPath: ffmpeg})
	defer downloader.Close()
	offered, err := class.Qualities(ctx, client, downloader)
	if err != nil {
		s.logLine(app.LevelWarn, fmt.Sprintf("Could not read the qualities this class offers, so the best one is taken: %v", redact.Error(err)))
		return class, nil, nil
	}
	return class, offered.Offered, nil
}

// checkRun says why a download can't work before it starts downloading.
func (s *Service) checkRun(_ queue.Defaults, o app.Options) error {
	if _, err := s.cookies(); err != nil {
		return redact.Error(err)
	}
	if !o.SkipVideos && o.FFmpeg == "" {
		return fmt.Errorf("ffmpeg is needed to save videos and none was found. Install it (see the note at the top) or pick its ffmpeg.exe in the settings")
	}
	return nil
}

// runClass downloads a class, the way the command-line tool does.
func (s *Service) runClass(ctx context.Context, class *app.Class, o app.Options, reporter app.Reporter) (app.Result, error) {
	cookies, err := s.cookies()
	if err != nil {
		return app.Result{}, redact.Error(err)
	}
	o.Cookies = cookies
	o.Limiter = s.limiter

	// The license server counts the download, and refuses it past the limit.
	if err := s.consumeLicense(ctx, class.ID); err != nil {
		return app.Result{}, err
	}
	if err := class.Prepare(); err != nil {
		return app.Result{}, redact.Error(fmt.Errorf("failed to create course directory: %w", err))
	}
	res, err := class.Run(ctx, skillshare.NewClient(cookies), o, reporter)
	if err != nil {
		return res, redact.Error(err)
	}
	return res, nil
}
