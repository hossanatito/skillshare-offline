package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunDescribesTheClass: a run leaves class.json, the cover and a
// playlist of the saved videos, plus each lesson's subtitles.
func TestRunDescribesTheClass(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.add("/images/42.jpg", "\xff\xd8\xff\xe0JPEG")
	fake.addVideo("1", 2)
	fake.addVideo("3", 2)

	// Lesson 1 has English subtitles in two pieces.
	uid := testUIDRoot + "1"
	fake.add("/"+uid+"/manifest/video.m3u8", "#EXTM3U\n"+
		"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"English\",LANGUAGE=\"en\",URI=\"subs_en.m3u8\"\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,SUBTITLES=\"s\"\nstream_360.m3u8\n")
	fake.add("/"+uid+"/manifest/subs_en.m3u8", "#EXTM3U\n#EXT-X-TARGETDURATION:6\n"+
		"#EXTINF:6.0,\n"+uid+"/subs/0.vtt\n#EXTINF:6.0,\n"+uid+"/subs/1.vtt\n#EXT-X-ENDLIST\n")
	fake.add("/"+uid+"/subs/0.vtt", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n")
	fake.add("/"+uid+"/subs/1.vtt", "WEBVTT\n\n00:00:07.000 --> 00:00:08.000\nBye\n")

	class := loadedClass(t, fake, client)
	rep := &recordingReporter{t: t}
	if _, err := class.Run(context.Background(), client, videoOptions(), rep); err != nil {
		t.Fatal(err)
	}

	info, err := ReadClassInfo(class.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != 42 || info.Title != "Watercolor Basics" || info.Teacher != "Ada Lovelace" || info.Cover != CoverFile {
		t.Errorf("info = %+v", info)
	}
	if len(info.Lessons) != 3 || info.Lessons[0].File != "01. Welcome.mp4" || info.Lessons[0].Seconds != 600 ||
		info.Lessons[1].HasVideo || !info.Lessons[2].HasVideo {
		t.Errorf("lessons = %+v", info.Lessons)
	}
	if b, _ := os.ReadFile(filepath.Join(class.Dir, CoverFile)); string(b) != "\xff\xd8\xff\xe0JPEG" {
		t.Errorf("cover = %q", b)
	}

	playlist, _ := os.ReadFile(filepath.Join(class.Dir, PlaylistFile))
	want := "#EXTM3U\n#EXTINF:600,1. Welcome\n01. Welcome.mp4\n#EXTINF:-1,3. Washes\n03. Washes.mp4\n"
	if string(playlist) != want {
		t.Errorf("playlist =\n%s\nwant\n%s", playlist, want)
	}

	subs, _ := os.ReadFile(filepath.Join(class.Dir, "01. Welcome.vtt"))
	if !strings.Contains(string(subs), "Hello") || !strings.Contains(string(subs), "Bye") {
		t.Errorf("subtitles = %q", subs)
	}
	if _, err := os.Stat(filepath.Join(class.Dir, "03. Washes.vtt")); err == nil {
		t.Error("lesson 3 has no subtitles, yet a file was saved")
	}
	assertNoLeftovers(t, class.Dir)

	// A second run finds the subtitles there and does not fetch them again.
	fake.add("/"+uid+"/subs/0.vtt", "broken")
	rep = &recordingReporter{t: t}
	if _, err := class.Run(context.Background(), client, videoOptions(), rep); err != nil {
		t.Fatal(err)
	}
	for _, w := range rep.logs(LevelWarn) {
		if strings.Contains(w, "Subtitles") {
			t.Errorf("subtitles were fetched again: %q", w)
		}
	}
}

func TestSkipSubtitles(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 1)
	fake.addVideo("3", 1)
	uid := testUIDRoot + "1"
	fake.add("/"+uid+"/manifest/video.m3u8", "#EXTM3U\n"+
		"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"English\",URI=\"subs_en.m3u8\"\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,SUBTITLES=\"s\"\nstream_360.m3u8\n")

	class := loadedClass(t, fake, client)
	if _, err := class.Run(context.Background(), client, noSubtitles(videoOptions()), &recordingReporter{t: t}); err != nil {
		t.Fatal(err)
	}
	if fake.requested("subs_en") {
		t.Error("subtitles were fetched although SkipSubtitles is set")
	}
}

func TestBrokenSubtitlesOnlyWarn(t *testing.T) {
	fake := newFakeSkillshare(t)
	client := fake.use(t)
	fake.addVideo("1", 1)
	fake.addVideo("3", 1)
	uid := testUIDRoot + "1"
	fake.add("/"+uid+"/manifest/video.m3u8", "#EXTM3U\n"+
		"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"English\",URI=\"subs_en.m3u8\"\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,SUBTITLES=\"s\"\nstream_360.m3u8\n")
	// subs_en.m3u8 is missing: 404.

	class := loadedClass(t, fake, client)
	rep := &recordingReporter{t: t}
	res, err := class.Run(context.Background(), client, videoOptions(), rep)
	if err != nil || res.VideosFailed != 1 || res.VideosDone != 2 {
		t.Fatalf("result = %+v, %v; only the lesson without a video should fail", res, err)
	}
	if u, _ := rep.lastLesson(1); u.State != LessonDone {
		t.Errorf("lesson 1 = %v, want done", u.State)
	}
	found := false
	for _, w := range rep.logs(LevelWarn) {
		found = found || strings.Contains(w, "Subtitles not saved")
	}
	if !found {
		t.Errorf("no warning about the subtitles: %q", rep.logs(LevelWarn))
	}
}

func TestPlaylistSkipsMissingVideos(t *testing.T) {
	c := &Class{Dir: t.TempDir(), Lessons: []Lesson{
		{Number: 1, Title: "One", File: "01. One.mp4", Seconds: 61},
		{Number: 2, Title: "Two\nlines", File: "02. Two.mp4"},
	}}
	if err := c.writePlaylist(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Dir, PlaylistFile)); err == nil {
		t.Fatal("a playlist was written with no videos")
	}
	os.WriteFile(filepath.Join(c.Dir, "02. Two.mp4"), []byte("v"), 0o644)
	if err := c.writePlaylist(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(c.Dir, PlaylistFile))
	if string(got) != "#EXTM3U\n#EXTINF:-1,2. Two lines\n02. Two.mp4\n" {
		t.Errorf("playlist = %q", got)
	}
}

// noSubtitles is o without the subtitles.
func noSubtitles(o Options) Options {
	o.SkipSubtitles = true
	return o
}
