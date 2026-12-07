package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// useTempDir points the settings at a fresh folder and gives every user a
// home directory.
func useTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldConfig, oldHome := configDir, homeDir
	configDir = func() (string, error) { return dir, nil }
	homeDir = func() (string, error) { return filepath.Join(dir, "home"), nil }
	t.Cleanup(func() { configDir, homeDir = oldConfig, oldHome })
	return dir
}

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	useTempDir(t)

	s, err := Load()
	if err != nil {
		t.Fatalf("a missing settings file should not be an error: %v", err)
	}
	if s.CookieFile != "" || s.ParallelVideos != 2 || s.ParallelSegments != 4 || !s.CloseToTray ||
		!s.Notify || s.Theme != ThemeSystem || s.StartWithWindows {
		t.Errorf("defaults = %+v", s)
	}
}

func TestDefaultOutputDir(t *testing.T) {
	dir := useTempDir(t)

	got, err := DefaultOutputDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "home", "Videos", "Skillshare"); got != want {
		t.Errorf("DefaultOutputDir() = %q, want %q", got, want)
	}
}

func TestHistoryPathIsNextToTheSettings(t *testing.T) {
	dir := useTempDir(t)

	got, err := HistoryPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "skillshare-offline", "history.json"); got != want {
		t.Errorf("HistoryPath() = %q, want %q", got, want)
	}
	settings, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got) != filepath.Dir(settings) {
		t.Errorf("the list of classes is kept in %q, not next to the settings in %q", filepath.Dir(got), filepath.Dir(settings))
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := useTempDir(t)

	want := Settings{
		CookieFile:       `C:\Users\sam\Downloads\cookies.txt`,
		OutputDir:        `D:\Videos\Skillshare`,
		DefaultQuality:   "720p",
		FFmpegPath:       `D:\tools\ffmpeg.exe`,
		ParallelVideos:   3,
		ParallelSegments: 8,
		CloseToTray:      false,
	}
	if err := want.Save(); err != nil {
		t.Fatal(err)
	}
	if err := want.Validate(); err != nil {
		t.Errorf("saved settings don't validate: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("loaded = %+v\n      want %+v", got, want)
	}

	// The file is plain JSON where a person expects it.
	path := filepath.Join(dir, "skillshare-offline", "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"cookieFile": "C:\\Users\\sam\\Downloads\\cookies.txt"`) {
		t.Errorf("unexpected settings file:\n%s", data)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("saving left other files behind: %v", entries)
	}
}

// TestLoadPartialFile: a setting the file doesn't mention keeps its default.
func TestLoadPartialFile(t *testing.T) {
	dir := useTempDir(t)
	path := filepath.Join(dir, "skillshare-offline", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"cookieFile": "c.txt"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.CookieFile = "c.txt"
	if got != want {
		t.Errorf("loaded = %+v\n      want %+v", got, want)
	}
}

// TestLoadFileWithByteOrderMark: a file saved by Notepad or PowerShell starts
// with one, and it is no reason to throw the settings away.
func TestLoadFileWithByteOrderMark(t *testing.T) {
	dir := useTempDir(t)
	path := filepath.Join(dir, "skillshare-offline", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\"cookieFile\": \"c.txt\"}"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("a byte order mark should be ignored: %v", err)
	}
	if got.CookieFile != "c.txt" {
		t.Errorf("loaded %+v", got)
	}
}

func TestLoadBrokenFile(t *testing.T) {
	dir := useTempDir(t)
	path := filepath.Join(dir, "skillshare-offline", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"not json":   "cookie file is c.txt",
		"wrong type": `{"parallelVideos": "two"}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load()
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if got != Default() {
			t.Errorf("%s: got %+v, want the defaults", name, got)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := Default()
	if err := ok.Validate(); err != nil {
		t.Errorf("defaults do not validate: %v", err)
	}

	bad := map[string]func(*Settings){
		"no videos at once":  func(s *Settings) { s.ParallelVideos = 0 },
		"too many videos":    func(s *Settings) { s.ParallelVideos = 9 },
		"too many pieces":    func(s *Settings) { s.ParallelSegments = 17 },
		"no pieces":          func(s *Settings) { s.ParallelSegments = -1 },
		"impossible quality": func(s *Settings) { s.DefaultQuality = "hd" },
		"unknown look":       func(s *Settings) { s.Theme = "sepia" },
		"crawling limit":     func(s *Settings) { s.SpeedLimit = 1000 },
		"negative limit":     func(s *Settings) { s.SpeedLimit = -1 },
		"no start time":      func(s *Settings) { s.Schedule, s.ScheduleStart = true, "" },
		"bad end time":       func(s *Settings) { s.Schedule, s.ScheduleEnd = true, "25:00" },
		"empty window":       func(s *Settings) { s.Schedule, s.ScheduleEnd = true, s.ScheduleStart },
	}
	for name, change := range bad {
		s := Default()
		change(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}

	s := Default()
	s.SpeedLimit, s.Schedule = 2<<20, true
	if err := s.Validate(); err != nil {
		t.Errorf("a limit and a schedule should be accepted: %v", err)
	}
	if w := s.Window(); w == nil || w.String() != "01:00 to 07:00" {
		t.Errorf("Window() = %v, want 01:00 to 07:00", w)
	}
	s.Schedule = false
	if w := s.Window(); w != nil {
		t.Errorf("Window() with no schedule = %v, want nil", w)
	}

	s = Default()
	s.DefaultQuality = "1080p"
	if err := s.Validate(); err != nil {
		t.Errorf("1080p should be accepted: %v", err)
	}
	for _, theme := range []string{ThemeSystem, ThemeLight, ThemeDark} {
		s := Default()
		s.Theme = theme
		if err := s.Validate(); err != nil {
			t.Errorf("look %q should be accepted: %v", theme, err)
		}
	}
}

// TestNotifyStaysOnForAnOlderFile: a settings file written before there were
// notifications doesn't mention them, and they are on.
func TestNotifyStaysOnForAnOlderFile(t *testing.T) {
	dir := useTempDir(t)
	path := filepath.Join(dir, "skillshare-offline", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"parallelVideos": 3, "parallelSegments": 4, "closeToTray": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !got.Subtitles {
		t.Error("subtitles are off for an older file; want on")
	}
	if !got.Notify || got.Theme != ThemeSystem || got.StartWithWindows {
		t.Errorf("notify %v, theme %q, start with Windows %v; want on, the system's, off", got.Notify, got.Theme, got.StartWithWindows)
	}

	// Turned off, it stays off.
	got.Notify = false
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.Notify {
		t.Error("notifications turned off came back on")
	}
}
