package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeFFmpeg puts a stand-in ffmpeg program in dir, under this system's name.
func fakeFFmpeg(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, ffmpegName)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// nowhereToLook empties the PATH, so that a test doesn't see a real ffmpeg.
func nowhereToLook(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func TestFindFFmpegUsesTheChosenOne(t *testing.T) {
	nowhereToLook(t)
	chosen := fakeFFmpeg(t, t.TempDir())
	// One beside the app and a setting: the setting wins.
	appDir := t.TempDir()
	fakeFFmpeg(t, appDir)

	got, err := FindFFmpeg(chosen, appDir)
	if err != nil {
		t.Fatal(err)
	}
	if got != chosen {
		t.Errorf("FindFFmpeg() = %q, want the chosen %q", got, chosen)
	}
}

func TestFindFFmpegReportsAChosenOneThatIsNotThere(t *testing.T) {
	nowhereToLook(t)

	_, err := FindFFmpeg(filepath.Join(t.TempDir(), "missing", ffmpegName), t.TempDir())
	if !errors.Is(err, ErrNoFFmpeg) || !strings.Contains(err.Error(), "missing") {
		t.Errorf("got %v, want ErrNoFFmpeg naming the missing path", err)
	}
}

func TestFindFFmpegPrefersTheOneBesideTheApp(t *testing.T) {
	nowhereToLook(t)
	appDir := t.TempDir()
	beside := fakeFFmpeg(t, appDir)
	// One on PATH too: the one that was unpacked with the app wins.
	onPath := t.TempDir()
	fakeFFmpeg(t, onPath)
	t.Setenv("PATH", onPath)

	got, err := FindFFmpeg("", appDir)
	if err != nil {
		t.Fatal(err)
	}
	if got != beside {
		t.Errorf("FindFFmpeg() = %q, want the one beside the app %q", got, beside)
	}
}

func TestFindFFmpegFallsBackToPath(t *testing.T) {
	nowhereToLook(t)
	onPath := t.TempDir()
	fakeFFmpeg(t, onPath)
	t.Setenv("PATH", onPath)

	got, err := FindFFmpeg("", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got != ffmpegName {
		t.Errorf("FindFFmpeg() = %q, want %q from PATH", got, ffmpegName)
	}
}

func TestFindFFmpegWithoutAny(t *testing.T) {
	nowhereToLook(t)

	_, err := FindFFmpeg("", t.TempDir())
	if !errors.Is(err, ErrNoFFmpeg) {
		t.Errorf("got %v, want ErrNoFFmpeg", err)
	}
}
