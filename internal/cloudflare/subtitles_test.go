package cloudflare

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const subtitleMaster = "#EXTM3U\n" +
	"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"English\",LANGUAGE=\"en\",DEFAULT=YES,URI=\"stream_en.m3u8\"\n" +
	"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"Español\",LANGUAGE=\"es\",URI=\"stream_es.m3u8\"\n" +
	"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,SUBTITLES=\"subs\"\n" +
	"stream_360.m3u8\n" +
	"#EXT-X-STREAM-INF:BANDWIDTH=400000,RESOLUTION=320x180,SUBTITLES=\"subs\"\n" +
	"stream_180.m3u8\n"

// addSubtitleTrack serves a two-piece WebVTT track: the second piece repeats
// the cue that spans the boundary, as segmenters do.
func (c *fakeCDN) addSubtitleTrack(lang, line1, line2 string) {
	c.add("/"+testUID+"/manifest/stream_"+lang+".m3u8", []byte("#EXTM3U\n#EXT-X-TARGETDURATION:6\n"+
		"#EXTINF:6.0,\n../../"+testUID+"/subs/"+lang+"_0.vtt\n"+
		"#EXTINF:6.0,\n../../"+testUID+"/subs/"+lang+"_1.vtt\n#EXT-X-ENDLIST\n"))
	c.add("/"+testUID+"/subs/"+lang+"_0.vtt", []byte("WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:900000,LOCAL:00:00:00.000\n\n"+
		"00:00:01.000 --> 00:00:03.000\n"+line1+"\n\n"+
		"00:00:05.000 --> 00:00:07.000\n"+line2+"\n"))
	c.add("/"+testUID+"/subs/"+lang+"_1.vtt", []byte("WEBVTT\r\nX-TIMESTAMP-MAP=MPEGTS:900000,LOCAL:00:00:00.000\r\n\r\n"+
		"00:00:05.000 --> 00:00:07.000\r\n"+line2+"\r\n\r\n"+
		"NOTE not a cue\r\n\r\n"+
		"cue-3\r\n00:00:08.000 --> 00:00:09.500\r\nThe end\r\n"))
}

func TestDownloadSubtitlesSavesEveryTrack(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.add("/"+testUID+"/manifest/video.m3u8", []byte(subtitleMaster))
	cdn.addSubtitleTrack("en", "Hello", "Welcome")
	cdn.addSubtitleTrack("es", "Hola", "Bienvenidos")

	d := NewDownloader(Options{HTTPClient: cdn.client()})
	defer d.Close()

	dir := t.TempDir()
	video := filepath.Join(dir, "01. Intro.mp4")
	saved, err := d.DownloadSubtitles(context.Background(), manifestURL(), video)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "01. Intro.en.vtt"), filepath.Join(dir, "01. Intro.es.vtt")}
	if strings.Join(saved, "|") != strings.Join(want, "|") {
		t.Fatalf("saved %q, want %q", saved, want)
	}

	got, _ := os.ReadFile(want[0])
	wantVTT := "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello\n\n" +
		"00:00:05.000 --> 00:00:07.000\nWelcome\n\n" +
		"cue-3\n00:00:08.000 --> 00:00:09.500\nThe end\n"
	if string(got) != wantVTT {
		t.Errorf("merged track:\n%s\nwant:\n%s", got, wantVTT)
	}
	assertNoLeftovers(t, dir)

	// A second run keeps the files and fetches no pieces again.
	delete(cdn.files, "/"+testUID+"/subs/en_0.vtt")
	again, err := d.DownloadSubtitles(context.Background(), manifestURL(), video)
	if err != nil || len(again) != 2 {
		t.Fatalf("second run: %q, %v", again, err)
	}
	if b, _ := os.ReadFile(want[0]); string(b) != wantVTT {
		t.Error("an existing subtitle file was rewritten")
	}
}

func TestOneSubtitleTrackGetsThePlainName(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.add("/"+testUID+"/manifest/video.m3u8", []byte("#EXTM3U\n"+
		"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"English\",LANGUAGE=\"en\",URI=\"stream_en.m3u8\"\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,SUBTITLES=\"s\"\nstream_360.m3u8\n"))
	cdn.addSubtitleTrack("en", "Hi", "There")

	d := NewDownloader(Options{HTTPClient: cdn.client()})
	defer d.Close()
	video := filepath.Join(t.TempDir(), "02. Washes.mp4")
	saved, err := d.DownloadSubtitles(context.Background(), manifestURL(), video)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || filepath.Base(saved[0]) != "02. Washes.vtt" {
		t.Errorf("saved %q", saved)
	}
}

func TestNoSubtitlesIsNotAnError(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.addVideoOnly(1)
	d := NewDownloader(Options{HTTPClient: cdn.client()})
	defer d.Close()
	dir := t.TempDir()
	saved, err := d.DownloadSubtitles(context.Background(), manifestURL(), filepath.Join(dir, "01. A.mp4"))
	if err != nil || len(saved) != 0 {
		t.Errorf("got %q, %v", saved, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files were written: %v", entries)
	}
}

func TestBrokenSubtitlesSaveNothing(t *testing.T) {
	cdn := newFakeCDN(t)
	cdn.add("/"+testUID+"/manifest/video.m3u8", []byte(subtitleMaster))
	cdn.addSubtitleTrack("en", "Hello", "Welcome")
	cdn.addSubtitleTrack("es", "Hola", "Bienvenidos")
	cdn.add("/"+testUID+"/subs/es_1.vtt", []byte("<html>nope</html>"))

	d := NewDownloader(Options{HTTPClient: cdn.client()})
	defer d.Close()
	dir := t.TempDir()
	saved, err := d.DownloadSubtitles(context.Background(), manifestURL(), filepath.Join(dir, "01. Intro.mp4"))
	if err == nil {
		t.Fatal("expected an error for a piece that is not WebVTT")
	}
	if len(saved) != 1 || filepath.Base(saved[0]) != "01. Intro.en.vtt" {
		t.Errorf("saved %q; the good track should still be kept", saved)
	}
	if _, err := os.Stat(filepath.Join(dir, "01. Intro.es.vtt")); err == nil {
		t.Error("a broken track was saved")
	}
	assertNoLeftovers(t, dir)
}
