package app

import (
	"context"
	"errors"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// videoOptions returns options that work without ffmpeg installed: the test
// videos have no separate audio, so nothing is ever merged, but Run insists
// on an ffmpeg executable. The test binary stands in for it.
func videoOptions(lessons ...int) Options {
	return Options{FFmpeg: os.Args[0], Lessons: lessons}
}

// loadedClass returns the test class as LoadClass sees it, with its folder
// already created. The class has a project page with nothing on it, so
// resources are neither downloaded nor counted as failed.
func loadedClass(t *testing.T, fake *fakeSkillshare, client *skillshare.Client) *Class {
	t.Helper()
	fake.guide = `{"projectGuide": {}}`
	class, err := LoadClass(context.Background(), client, testClassURL, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := class.Prepare(); err != nil {
		t.Fatal(err)
	}
	return class
}

func TestRunSelectedLessons(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	want1 := fake.addVideo("1", 3)
	want3 := fake.addVideo("3", 2)
	class := loadedClass(t, fake, client)

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, videoOptions(1, 3), rep)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{VideosDone: 2, VideosTotal: 2}) {
		t.Errorf("result = %+v, want 2 done of 2 with nothing failed", res)
	}

	for file, want := range map[string]string{"01. Welcome.mp4": want1, "03. Washes.mp4": want3} {
		got, err := os.ReadFile(filepath.Join(class.Dir, file))
		if err != nil {
			t.Errorf("%s was not saved: %v", file, err)
		} else if string(got) != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(class.Dir, "02. No video here.mp4")); !os.IsNotExist(err) {
		t.Error("a lesson that was not selected was touched")
	}
	if fake.requested("api.skillshare.com/sessions/2/stream") {
		t.Error("the stream of a lesson that was not selected was requested")
	}
	assertNoLeftovers(t, class.Dir)

	if got := rep.lessonStates(1); len(got) != 2 || got[0] != LessonDownloading || got[1] != LessonDone {
		t.Errorf("lesson 1 states = %v, want downloading then done", got)
	}
	if last, ok := rep.lastLesson(2); ok {
		t.Errorf("lesson 2 got an update although it was not selected: %+v", last)
	}

	progress := rep.progressOf(1)
	if len(progress) == 0 {
		t.Fatal("no progress was reported")
	}
	last := progress[len(progress)-1]
	if last.Phase != "merging" || last.SegmentsDone != last.SegmentsTotal {
		t.Errorf("last progress = %+v, want every segment done and the merge phase", last)
	}
	if last.BytesDone != int64(len(want1)) || last.BytesTotal != last.BytesDone {
		t.Errorf("bytes done/total = %d/%d, want %d/%d",
			last.BytesDone, last.BytesTotal, len(want1), len(want1))
	}
	for i, p := range progress[1:] {
		if p.BytesDone < progress[i].BytesDone {
			t.Errorf("bytes went backwards: %d after %d", p.BytesDone, progress[i].BytesDone)
		}
	}
	if got := rep.progressOf(2); len(got) > 0 {
		t.Errorf("lesson 2 reported progress: %+v", got)
	}

	for _, want := range []string{"Downloading [1/3]: Welcome", "Downloading [3/3]: Washes"} {
		if logs := rep.logs(LevelInfo); !contains(logs, want) {
			t.Errorf("info logs %q missing %q", logs, want)
		}
	}
	for _, log := range rep.logs(LevelInfo) {
		if strings.Contains(log, "No video here") {
			t.Errorf("a lesson that was not selected was logged: %q", log)
		}
	}
}

func TestRunCountsLessonWithoutVideo(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 1)
	fake.addVideo("3", 1)
	class := loadedClass(t, fake, client)

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, videoOptions(), rep)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Result{VideosDone: 2, VideosFailed: 1, VideosTotal: 3}); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if !contains(rep.logs(LevelWarn), "[2] No stream URL available") {
		t.Errorf("warn logs = %q", rep.logs(LevelWarn))
	}
	if got := rep.lessonStates(2); len(got) != 1 || got[0] != LessonNoVideo {
		t.Errorf("lesson 2 states = %v, want novideo", got)
	}
}

func TestRunSkipsExistingVideo(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 2)
	fake.addVideo("3", 2)
	class := loadedClass(t, fake, client)
	saved := filepath.Join(class.Dir, "01. Welcome.mp4")
	if err := os.WriteFile(saved, []byte("saved earlier"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, videoOptions(1, 3), rep)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{VideosDone: 2, VideosTotal: 2}) {
		t.Errorf("result = %+v, want both lessons counted as done", res)
	}
	if got, _ := os.ReadFile(saved); string(got) != "saved earlier" {
		t.Errorf("the existing video was overwritten: %q", got)
	}
	if fake.requested(segmentPath("1", 0)) {
		t.Error("an existing video was downloaded again")
	}
	if got := rep.lessonStates(1); len(got) != 1 || got[0] != LessonExists {
		t.Errorf("lesson 1 states = %v, want exists", got)
	}
}

// TestRunRenumbersExistingVideo: a video saved under another lesson number,
// for example after the class changed its lesson order, is renamed rather
// than downloaded again.
func TestRunRenumbersExistingVideo(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 1)
	fake.addVideo("3", 1)
	class := loadedClass(t, fake, client)
	old := filepath.Join(class.Dir, "02. Washes.mp4")
	if err := os.WriteFile(old, []byte("saved under the old number"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, videoOptions(1, 3), rep)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{VideosDone: 2, VideosTotal: 2}) {
		t.Errorf("result = %+v, want both lessons counted as done", res)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the video under the old number is still there")
	}
	if got, err := os.ReadFile(filepath.Join(class.Dir, "03. Washes.mp4")); err != nil || string(got) != "saved under the old number" {
		t.Errorf("renamed video = %q, %v", got, err)
	}
	// The stream link is still resolved for it, as for any lesson, but no
	// segment is fetched.
	if fake.requested(segmentPath("3", 0)) {
		t.Error("a video that only needed a new number was downloaded again")
	}
	if !contains(rep.logs(LevelInfo), "Renumbered: 02. Washes.mp4 -> 03. Washes.mp4") {
		t.Errorf("info logs = %q", rep.logs(LevelInfo))
	}
}

func TestRunCancelLeavesNothing(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("3", 4)
	arrived := fake.block(segmentPath("3", 0))
	class := loadedClass(t, fake, client)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-arrived // the download is in full swing
		cancel()
	}()

	o := videoOptions(3)
	o.SkipResources = true
	rep := &recordingReporter{t: t}
	res, err := class.Run(ctx, client, o, rep)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if res != (Result{VideosFailed: 1, VideosTotal: 1}) {
		t.Errorf("result = %+v, want the lesson counted as failed", res)
	}

	if _, err := os.Stat(filepath.Join(class.Dir, "03. Washes.mp4")); !os.IsNotExist(err) {
		t.Error("a cancelled download left a video behind")
	}
	assertNoLeftovers(t, class.Dir)
	if got := rep.lessonStates(3); got[len(got)-1] != LessonPending {
		t.Errorf("lesson 3 states = %v, want it back to pending", got)
	}
}

func TestRunNeedsFFmpegForVideos(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 1)
	class := loadedClass(t, fake, client)
	fake.guide = `{"projectGuide": {"project_guide": "<p>Paint</p>"}}`

	_, err := class.Run(context.Background(), client,
		Options{Lessons: []int{1}, FFmpeg: "definitely-not-a-real-ffmpeg-binary"}, &recordingReporter{t: t})
	if err == nil || !strings.Contains(err.Error(), "ffmpeg not found") {
		t.Errorf("err = %v, want the ffmpeg error", err)
	}
	if fake.requested("www.skillshare.com/projects") {
		t.Error("resources were fetched although the run could not continue")
	}

	// Without videos there is nothing to merge, so ffmpeg is not needed.
	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client,
		Options{SkipVideos: true, FFmpeg: "definitely-not-a-real-ffmpeg-binary"}, rep)
	if err != nil || res.ResourcesFailed != 0 {
		t.Errorf("resources only: result = %+v, err = %v", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(class.Dir, "resources", "Project_Instructions.html")); !strings.Contains(string(got), "<p>Paint</p>") {
		t.Errorf("project instructions = %q", got)
	}
}

func TestRunDownloadsResources(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	guide := `{"projectGuide": {
		"project_guide": "<p>Paint</p>",
		"attachments": [
			{"title": "Brushes", "url": "https://cdn.example.net/files/brushes.zip?sig=topsecret", "size": "2.3 MB"},
			{"title": "Missing", "url": "https://cdn.example.net/files/missing.zip?sig=topsecret", "size": "1 MB"}
		]}}`
	fake.add("/files/brushes.zip", "zip-bytes")
	class := loadedClass(t, fake, client)
	fake.guide = guide

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, Options{SkipVideos: true}, rep)
	if err != nil {
		t.Fatal(err)
	}
	if res.ResourcesFailed != 1 {
		t.Errorf("resources failed = %d, want 1", res.ResourcesFailed)
	}

	resources := filepath.Join(class.Dir, "resources")
	if got, _ := os.ReadFile(filepath.Join(resources, "Brushes.zip")); string(got) != "zip-bytes" {
		t.Errorf("Brushes.zip = %q", got)
	}
	if _, err := os.Stat(filepath.Join(resources, "Missing.zip")); !os.IsNotExist(err) {
		t.Error("a failed download left a file behind")
	}

	var states []string
	for _, u := range rep.resources() {
		states = append(states, u.Name+":"+resourceStateName(u.State))
	}
	want := []string{
		"Project_Instructions.html:downloading", "Project_Instructions.html:done",
		"Brushes.zip:downloading", "Brushes.zip:done",
		"Missing.zip:downloading", "Missing.zip:failed",
	}
	if strings.Join(states, " ") != strings.Join(want, " ") {
		t.Errorf("resource events =\n  %v\nwant\n  %v", states, want)
	}
	for _, log := range rep.logs(LevelError) {
		if strings.Contains(log, "topsecret") {
			t.Errorf("a signed link leaked into the log: %q", log)
		}
	}
}

// TestRunNoResources: a class without a project guide leaves no empty
// resources folder behind.
func TestRunNoResources(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	class := loadedClass(t, fake, client)
	fake.guide = "" // the class has no project page at all

	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, Options{SkipVideos: true}, rep)
	if err != nil || res.ResourcesFailed != 1 {
		t.Errorf("result = %+v, err = %v; want the missing guide counted as a failure", res, err)
	}
	entries, _ := os.ReadDir(class.Dir)
	for _, e := range entries {
		if e.Name() != InfoFile {
			t.Errorf("class folder holds %s; only %s was expected", e.Name(), InfoFile)
		}
	}
}

func TestClamp(t *testing.T) {
	for in, want := range map[int]int{-5: 2, 0: 2, 1: 1, 5: 5, 8: 8, 99: 8} {
		if got := clamp(in, 2, 8); got != want {
			t.Errorf("clamp(%d, 2, 8) = %d, want %d", in, got, want)
		}
	}
}

func contains(all []string, s string) bool {
	for _, one := range all {
		if one == s {
			return true
		}
	}
	return false
}

func resourceStateName(s ResourceState) string {
	switch s {
	case ResourceDownloading:
		return "downloading"
	case ResourceDone:
		return "done"
	}
	return "failed"
}

// TestRunPausedKeepsPieces: a run paused halfway through a lesson keeps what
// it downloaded of it; the next run gets only the rest, and DiscardPieces
// removes what a paused run kept.
func TestRunPausedKeepsPieces(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	want := fake.addVideo("3", 4)
	arrived := fake.block(segmentPath("3", 2))
	class := loadedClass(t, fake, client)

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	go func() {
		<-arrived
		cancel(cloudflare.ErrPaused)
	}()
	o := videoOptions(3)
	o.SkipResources = true
	o.ParallelSegments = 1
	if _, err := class.Run(ctx, client, o, &recordingReporter{t: t}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	kept := filepath.Join(class.Dir, ".segments_03. Washes.mp4")
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the paused lesson kept nothing: %v", err)
	}

	fake.mu.Lock()
	delete(fake.blocked, segmentPath("3", 2))
	fake.requests = nil
	fake.mu.Unlock()
	if _, err := class.Run(context.Background(), client, o, &recordingReporter{t: t}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(class.Dir, "03. Washes.mp4")); string(got) != want {
		t.Errorf("video = %q, want %q", got, want)
	}
	if fake.requested(segmentPath("3", 0)) || fake.requested(segmentPath("3", 1)) {
		t.Error("pieces the paused run had were downloaded again")
	}
	assertNoLeftovers(t, class.Dir)

	os.MkdirAll(filepath.Join(class.Dir, ".segments_01. Welcome.mp4"), 0o755)
	if err := DiscardPieces(class.Dir); err != nil {
		t.Fatal(err)
	}
	assertNoLeftovers(t, class.Dir)
	if err := DiscardPieces(filepath.Join(class.Dir, "nope")); err != nil {
		t.Errorf("a missing folder: %v", err)
	}
}
