// Package settings keeps the desktop app's settings between launches.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/fsutil"
	"github.com/hossanatito/skillshare-offline/internal/queue"
)

// Settings are what the desktop app remembers between launches.
type Settings struct {
	// CookieFile is the cookies.txt file that signs requests in.
	CookieFile string `json:"cookieFile"`
	// OutputDir is where each class gets its own folder.
	OutputDir string `json:"outputDir"`
	// DefaultQuality caps the video quality of new downloads; "" is the best
	// available.
	DefaultQuality string `json:"defaultQuality,omitempty"`
	// FFmpegPath, if set, is the ffmpeg executable to use. Otherwise ffmpeg is
	// looked up next to the app and then on PATH.
	FFmpegPath string `json:"ffmpegPath,omitempty"`
	// ParallelVideos is how many videos download at once.
	ParallelVideos int `json:"parallelVideos"`
	// ParallelSegments is how many pieces of each video download at once.
	ParallelSegments int `json:"parallelSegments"`
	// CloseToTray keeps the app running when its window is closed while
	// something is downloading.
	CloseToTray bool `json:"closeToTray"`
	// Notify shows a Windows notification when a class has finished, failed
	// or was stopped.
	Notify bool `json:"notify"`
	// Subtitles saves a class' subtitles next to its videos, when it has
	// any.
	Subtitles bool `json:"subtitles"`
	// Theme is the window's look: ThemeLight, ThemeDark, or ThemeSystem
	// (empty) to follow Windows.
	Theme string `json:"theme,omitempty"`
	// StartWithWindows starts the app, in the tray, when the user signs in
	// to Windows.
	StartWithWindows bool `json:"startWithWindows,omitempty"`
	// SpeedLimit caps how fast all downloads together may go, in bytes a
	// second; 0 is no limit.
	SpeedLimit int64 `json:"speedLimit,omitempty"`
	// Schedule lets downloads run only from ScheduleStart to ScheduleEnd,
	// times of day like "01:00". A class started outside that time waits
	// for it.
	Schedule      bool   `json:"schedule,omitempty"`
	ScheduleStart string `json:"scheduleStart"`
	ScheduleEnd   string `json:"scheduleEnd"`
}

// MinSpeedLimit is the lowest speed limit there can be, 50 KB a second:
// below it a lesson would take hours.
const MinSpeedLimit = 50 << 10

// The looks the window can have.
const (
	ThemeSystem = ""
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// configDir and homeDir are where the settings, the list of classes and the
// default output folder live. Tests replace them.
var (
	configDir = os.UserConfigDir
	homeDir   = os.UserHomeDir
)

// Path returns the settings file, in the user's application data folder:
// %APPDATA%\skillshare-offline\settings.json on Windows.
func Path() (string, error) {
	dir, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// HistoryPath returns the file with the list of classes as it was when the
// app last ran, next to the settings:
// %APPDATA%\skillshare-offline\history.json on Windows.
func HistoryPath() (string, error) {
	dir, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "history.json"), nil
}

// WatchPath is where the library remembers how far each lesson was
// watched.
func WatchPath() (string, error) {
	dir, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "watch.json"), nil
}

// CoversDir is where the pictures of the classes in the list are kept, for
// classes that have nothing saved yet.
func CoversDir() (string, error) {
	dir, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "covers"), nil
}

// appDir is the folder in the user's application data folder where the app
// keeps what it remembers between launches.
func appDir() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "skillshare-offline"), nil
}

// DefaultOutputDir returns where videos are saved unless the user picks
// another folder: the Videos folder in the user's home directory. The
// command-line tool's "./downloaded" would depend on where the app was
// launched from, which a double-clicked program can't know.
func DefaultOutputDir() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Videos", "Skillshare"), nil
}

// Default returns the settings a fresh installation starts with.
func Default() Settings {
	s := Settings{
		ParallelVideos:   app.DefaultParallelVideos,
		ParallelSegments: cloudflare.DefaultSegmentConcurrency,
		CloseToTray:      true,
		Notify:           true,
		Subtitles:        true,
		ScheduleStart:    "01:00",
		ScheduleEnd:      "07:00",
	}
	s.OutputDir, _ = DefaultOutputDir()
	return s
}

// Load reads the settings. A missing file is not an error: it gives the
// defaults. A file that can't be read gives the defaults and the error, so
// the app can start and say what it found.
func Load() (Settings, error) {
	s := Default()
	path, err := Path()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("reading settings: %w", err)
	}
	// Notepad and PowerShell are among those that put a byte order mark in
	// front of a UTF-8 file; it isn't part of the JSON.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	loaded := Default() // values the file doesn't mention stay at their defaults
	if err := json.Unmarshal(data, &loaded); err != nil {
		return s, fmt.Errorf("settings file %s is not valid: %w", path, err)
	}
	return loaded, nil
}

// Save writes the settings to disk, replacing the file only once the new one
// is complete.
func (s Settings) Save() error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	err = fsutil.WriteAtomic(path, func(tmp string) error {
		return os.WriteFile(tmp, append(data, '\n'), 0o600)
	})
	if err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	return nil
}

// Validate checks the values that have limits.
func (s Settings) Validate() error {
	if s.ParallelVideos < 1 || s.ParallelVideos > app.MaxParallelVideos {
		return fmt.Errorf("videos at once must be between 1 and %d", app.MaxParallelVideos)
	}
	if s.ParallelSegments < 1 || s.ParallelSegments > app.MaxParallelSegments {
		return fmt.Errorf("pieces per video must be between 1 and %d", app.MaxParallelSegments)
	}
	if _, err := cloudflare.ParseQuality(s.DefaultQuality); err != nil {
		return err
	}
	switch s.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		return fmt.Errorf("the look must be light, dark or the system's, not %q", s.Theme)
	}
	if s.SpeedLimit != 0 && s.SpeedLimit < MinSpeedLimit {
		return fmt.Errorf("the speed limit must be at least 50 KB a second, or none")
	}
	if s.Schedule {
		w, err := queue.ParseWindow(s.ScheduleStart, s.ScheduleEnd)
		if err != nil {
			return err
		}
		if w.Start == w.End {
			return fmt.Errorf("the download hours must start and end at different times")
		}
	}
	return nil
}

// Window is the time of day downloads may run, or nil when that is any
// time.
func (s Settings) Window() *queue.Window {
	if !s.Schedule {
		return nil
	}
	w, err := queue.ParseWindow(s.ScheduleStart, s.ScheduleEnd)
	if err != nil || w.Start == w.End {
		return nil
	}
	return &w
}
