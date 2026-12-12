package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/cristalhq/acmd"
	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/license"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
	"github.com/hossanatito/skillshare-offline/internal/throttle"
)

type Config struct {
	CourseURL     string
	CookieFile    string
	OutputDir     string
	Quality       string
	Verbose       bool
	SkipVideos    bool
	SkipResources bool
	SkipSubtitles bool
	ListQualities bool
	LimitRate     string

	ParallelVideos   int
	ParallelSegments int
}

// validate checks option values before any network work starts.
func (c *Config) validate() error {
	if c.CourseURL == "" {
		return fmt.Errorf("course URL is required (use --url)")
	}
	if c.SkipVideos && c.SkipResources && !c.ListQualities {
		return fmt.Errorf("--skip-videos and --skip-resources together leave nothing to download")
	}
	if c.ParallelVideos < 1 || c.ParallelVideos > app.MaxParallelVideos {
		return fmt.Errorf("--parallel-videos must be between 1 and %d", app.MaxParallelVideos)
	}
	if c.ParallelSegments < 1 || c.ParallelSegments > app.MaxParallelSegments {
		return fmt.Errorf("--parallel-segments must be between 1 and %d", app.MaxParallelSegments)
	}
	if _, err := cloudflare.ParseQuality(c.Quality); err != nil {
		return err
	}
	if _, err := throttle.ParseRate(c.LimitRate); err != nil {
		return fmt.Errorf("--limit-rate: %w", err)
	}
	return nil
}

var verbose bool

// version is set at build time with -ldflags "-X main.version=..."
// (see Makefile); plain `go build` and `go install` report "dev".
var version = "dev"

func (c *Config) Flags() *flag.FlagSet {
	fs := flag.NewFlagSet("download", flag.ContinueOnError)
	fs.StringVar(&c.CourseURL, "url", "", "Skillshare course URL")
	fs.StringVar(&c.CourseURL, "c", "", "Skillshare course URL (shorthand)")
	fs.StringVar(&c.CookieFile, "cookie-file", "cookies.txt", "Path to cookies.txt file")
	fs.StringVar(&c.OutputDir, "output-dir", "./downloaded", "Output directory")
	fs.StringVar(&c.OutputDir, "o", "./downloaded", "Output directory (shorthand)")
	fs.StringVar(&c.Quality, "quality", "", "Highest quality to download, e.g. 720p, 1080 or 1920x1080 (default: best available)")
	fs.StringVar(&c.Quality, "q", "", "Highest quality to download (shorthand)")
	fs.BoolVar(&c.ListQualities, "list-qualities", false, "List the video qualities this class offers, then exit")
	fs.IntVar(&c.ParallelVideos, "parallel-videos", app.DefaultParallelVideos, fmt.Sprintf("How many videos to download at once (1-%d)", app.MaxParallelVideos))
	fs.IntVar(&c.ParallelSegments, "parallel-segments", cloudflare.DefaultSegmentConcurrency, fmt.Sprintf("How many pieces of each video to download at once (1-%d)", app.MaxParallelSegments))
	fs.BoolVar(&c.Verbose, "verbose", false, "enable verbose output")
	fs.BoolVar(&c.Verbose, "v", false, "enable verbose output (shorthand)")
	fs.BoolVar(&c.SkipVideos, "skip-videos", false, "Skip video downloads")
	fs.BoolVar(&c.SkipResources, "skip-resources", false, "Skip resource/attachment downloads")
	fs.StringVar(&c.LimitRate, "limit-rate", "", "Most download speed per second, all downloads together, e.g. 2M or 500K (default: no limit)")
	fs.BoolVar(&c.SkipSubtitles, "skip-subtitles", false, "Skip the subtitles saved next to each video")
	return fs
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("skillshare-dl: ")

	cmds := []acmd.Command{
		{
			Name:        "download",
			Alias:       "dl",
			Description: "Download a skillshare class",
			ExecFunc: func(ctx context.Context, args []string) error {
				var cfg Config
				if err := cfg.Flags().Parse(args); err != nil {
					return err
				}

				if err := cfg.validate(); err != nil {
					return err
				}

				verbose = cfg.Verbose
				return runDownload(ctx, cfg)
			},
		},
		{
			Name:        "activate",
			Description: "Activate this computer with a license key: activate SSO-XXXXX-…",
			ExecFunc: func(ctx context.Context, args []string) error {
				if len(args) != 1 {
					return fmt.Errorf("usage: skillshare-dl activate <license key>")
				}
				lic, err := license.Default(version)
				if err != nil {
					return err
				}
				st, err := lic.Activate(ctx, args[0])
				if err != nil {
					return fmt.Errorf("activation failed: %w", err)
				}
				fmt.Fprint(os.Stdout, formatLicense(st))
				return nil
			},
		},
		{
			Name:        "license",
			Description: "Show this computer's license, as the license server sees it now",
			ExecFunc: func(ctx context.Context, args []string) error {
				lic, err := license.Default(version)
				if err != nil {
					return err
				}
				st, err := lic.Refresh(ctx)
				fmt.Fprint(os.Stdout, formatLicense(st))
				return err
			},
		},
		{
			Name:        "deactivate",
			Description: "Free this computer's place on its license, to use the key elsewhere",
			ExecFunc: func(ctx context.Context, args []string) error {
				lic, err := license.Default(version)
				if err != nil {
					return err
				}
				if err := lic.Deactivate(ctx); err != nil {
					return err
				}
				printInfo("This computer is deactivated.")
				return nil
			},
		},
	}

	r := acmd.RunnerOf(cmds, acmd.Config{
		AppName:        "skillshare-dl",
		AppDescription: "Skillshare Offline Downloader",
		Version:        version,
	})

	if err := r.Run(); err != nil {
		log.Printf("Error: %v", redact.Error(err))
		os.Exit(1)
	}
}

func runDownload(ctx context.Context, cfg Config) error {
	printInfo(fmt.Sprintf("Starting download for %s", redact.String(cfg.CourseURL)))

	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Parse course URL
	classID, err := skillshare.ParseCourseURL(cfg.CourseURL)
	if err != nil {
		return fmt.Errorf("invalid course URL: %w", err)
	}
	printInfo(fmt.Sprintf("Class ID: %d", classID))

	if _, err := cloudflare.ParseQuality(cfg.Quality); err != nil {
		return err
	}

	// Nothing works without a license.
	lic, err := license.Default(version)
	if err != nil {
		return err
	}
	if err := lic.Require(ctx); err != nil {
		return licenseError(err)
	}

	// Fail before downloading anything if ffmpeg is missing.
	if !cfg.SkipVideos && !cfg.ListQualities {
		if err := cloudflare.CheckFFmpeg(); err != nil {
			return err
		}
	}

	// Load cookies
	cookies, err := app.LoadCookies(cfg.CookieFile)
	if err != nil {
		return err
	}
	printInfo("Cookies loaded")
	if warning := app.SignInWarning(cfg.CookieFile, time.Now()); warning != "" {
		log.Println("WARN: " + warning)
	}

	// Create Skillshare client
	client := skillshare.NewClient(cookies)

	// Fetch class data
	printInfo("Fetching course data...")
	class, err := app.LoadClass(ctx, client, cfg.CourseURL, cfg.OutputDir)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("operation cancelled")
		}
		return fmt.Errorf("failed to fetch class data: %w", err)
	}

	printInfo(fmt.Sprintf("Course: %s by %s", class.Title, class.Teacher))
	printInfo(fmt.Sprintf("Videos: %d | Duration: %s", class.NumVideos, class.Duration))

	if cfg.ListQualities {
		downloader := cloudflare.NewDownloader(cloudflare.Options{})
		defer downloader.Close()
		qualities, err := class.Qualities(ctx, client, downloader)
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stdout, app.FormatQualities(qualities))
		return nil
	}

	// Output directory
	if err := class.Prepare(); err != nil {
		return fmt.Errorf("failed to create course directory: %w", err)
	}
	printInfo(fmt.Sprintf("Output Dir: %s", class.Dir))

	// The server counts the download, and refuses it past the license's limit.
	claims, err := lic.Consume(ctx, fmt.Sprintf("class:%d", classID))
	if err != nil {
		return licenseError(err)
	}
	if q := claims.Quota; q.Limit != nil {
		printInfo(fmt.Sprintf("License: %d of %d downloads used %s", q.Used, *q.Limit, periodText(q.Period)))
	}

	rate, _ := throttle.ParseRate(cfg.LimitRate) // checked by validate
	res, err := class.Run(ctx, client, app.Options{
		Limiter:          throttle.New(rate),
		Cookies:          cookies,
		Quality:          cfg.Quality,
		SkipVideos:       cfg.SkipVideos,
		SkipResources:    cfg.SkipResources,
		SkipSubtitles:    cfg.SkipSubtitles,
		ParallelVideos:   cfg.ParallelVideos,
		ParallelSegments: cfg.ParallelSegments,
	}, cliReporter{})
	if err != nil {
		return err
	}

	printInfo("─────────────────────────────────────────")
	printInfo(fmt.Sprintf("Completed: %d/%d videos", res.VideosDone, res.VideosTotal))
	if res.VideosFailed > 0 {
		printInfo(fmt.Sprintf("Failed: %d videos", res.VideosFailed))
	}
	if res.ResourcesFailed > 0 {
		printInfo(fmt.Sprintf("Failed: %d resources", res.ResourcesFailed))
	}

	return summaryError(res.VideosFailed, res.VideosTotal, res.ResourcesFailed)
}

// summaryError returns an error when anything failed, so the program exits
// with a non-zero status that scripts can detect.
func summaryError(failedVideos, totalVideos, failedResources int) error {
	var parts []string
	if failedVideos > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d videos failed", failedVideos, totalVideos))
	}
	if failedResources > 0 {
		parts = append(parts, fmt.Sprintf("%d resources failed", failedResources))
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("%s; run the same command again to retry", strings.Join(parts, ", "))
}

func printInfo(msg string) {
	log.Println(msg)
}

// cliReporter prints the lines the tool has always printed. The lesson,
// progress and resource events are for the desktop app; here the log lines
// already say the same thing.
type cliReporter struct{}

func (cliReporter) Log(level app.Level, msg string) {
	switch level {
	case app.LevelDebug:
		if verbose {
			log.Println(msg)
		}
	case app.LevelInfo:
		log.Println(msg)
	case app.LevelWarn:
		log.Println("WARN: " + msg)
	case app.LevelError:
		log.Println("ERROR: " + msg)
	}
}

func (cliReporter) Lesson(app.LessonUpdate)     {}
func (cliReporter) Progress(app.Progress)       {}
func (cliReporter) Resource(app.ResourceUpdate) {}

// licenseError explains what to do about a license that stops a download.
func licenseError(err error) error {
	if errors.Is(err, license.ErrNotActivated) {
		return fmt.Errorf("%w (run: skillshare-dl activate <license key>)", err)
	}
	var se *license.ServerError
	if errors.As(err, &se) && se.Code == "quota_exceeded" && se.Quota != nil && se.Quota.ResetsAt != nil {
		resets := time.UnixMilli(*se.Quota.ResetsAt).Local().Format("Mon 2 Jan 15:04")
		return fmt.Errorf("license: %s It resets %s", se.Message, resets)
	}
	return fmt.Errorf("license: %w", err)
}

// periodText says a quota period the way a sentence ends.
func periodText(period string) string {
	switch period {
	case "day":
		return "today"
	case "total":
		return "in total"
	}
	return "this " + period
}

// formatLicense describes a license for the license and activate commands.
func formatLicense(st license.Status) string {
	var b strings.Builder
	state := "active"
	if !st.Active {
		state = "not active: " + st.Problem
	}
	fmt.Fprintf(&b, "License:   %s\n", state)
	if st.Key != "" {
		fmt.Fprintf(&b, "Key:       %s\n", st.Key)
	}
	if st.Customer != "" {
		fmt.Fprintf(&b, "Licensed:  %s\n", st.Customer)
	}
	if st.Plan != "" {
		fmt.Fprintf(&b, "Plan:      %s\n", st.Plan)
	}
	if st.ExpiresAt > 0 {
		fmt.Fprintf(&b, "Expires:   %s\n", time.UnixMilli(st.ExpiresAt).Local().Format("2 January 2006 15:04"))
	} else if st.Plan != "" {
		fmt.Fprintf(&b, "Expires:   never\n")
	}
	if q := st.Quota; q.Period != "" {
		if q.Limit == nil {
			fmt.Fprintf(&b, "Downloads: unlimited (%d %s)\n", q.Used, periodText(q.Period))
		} else {
			fmt.Fprintf(&b, "Downloads: %d of %d used %s\n", q.Used, *q.Limit, periodText(q.Period))
		}
	}
	fmt.Fprintf(&b, "Device:    %s\n", st.DeviceID)
	return b.String()
}
