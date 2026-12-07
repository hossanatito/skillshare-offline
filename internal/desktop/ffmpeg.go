// Package desktop holds the parts of the desktop app that need no window,
// so their tests run everywhere the command-line tool's do.
package desktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// FFmpegDownloadURL is where someone without ffmpeg can read how to get it.
const FFmpegDownloadURL = "https://ffmpeg.org/download.html"

// ErrNoFFmpeg says that no ffmpeg program was found.
var ErrNoFFmpeg = errors.New("ffmpeg was not found")

// ffmpegName is what the ffmpeg program is called on this system.
var ffmpegName = "ffmpeg"

func init() {
	if runtime.GOOS == "windows" {
		ffmpegName += ".exe"
	}
}

// FindFFmpeg returns the ffmpeg program that saves videos: the one the user
// chose, if it is there; otherwise the one beside the app; otherwise the one
// on PATH. The result is what app.Options.FFmpeg takes.
//
// It only checks that the program exists, which is quick; whether it runs is
// left to the download, as in the command-line tool.
func FindFFmpeg(chosen, appDir string) (string, error) {
	if chosen != "" {
		if _, err := exec.LookPath(chosen); err != nil {
			return "", fmt.Errorf("%w: %s is not there", ErrNoFFmpeg, chosen)
		}
		return chosen, nil
	}
	beside := filepath.Join(appDir, ffmpegName)
	if _, err := os.Stat(beside); err == nil {
		return beside, nil
	}
	if _, err := exec.LookPath(ffmpegName); err != nil {
		return "", ErrNoFFmpeg
	}
	return ffmpegName, nil
}
