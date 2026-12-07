package cloudflare

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/grafov/m3u8"

	"github.com/hossanatito/skillshare-offline/internal/fsutil"
)

// maxSubtitleBytes caps one subtitle piece. Real ones are a few kilobytes.
const maxSubtitleBytes = 8 << 20

// subtitleTrack is one SUBTITLES rendition of a stream.
type subtitleTrack struct {
	uri       string
	language  string
	name      string
	isDefault bool
}

// subtitleTracks lists the SUBTITLES renditions a master playlist offers,
// each once, in the order they appear.
func subtitleTracks(master *m3u8.MasterPlaylist) []subtitleTrack {
	var out []subtitleTrack
	seen := map[string]bool{}
	for _, v := range master.Variants {
		if v == nil {
			continue
		}
		for _, alt := range v.Alternatives {
			if alt == nil || alt.Type != "SUBTITLES" || alt.URI == "" || seen[alt.URI] {
				continue
			}
			seen[alt.URI] = true
			out = append(out, subtitleTrack{uri: alt.URI, language: alt.Language, name: alt.Name, isDefault: alt.Default})
		}
	}
	return out
}

// subtitlePaths returns where the subtitle tracks of the video at videoPath
// are saved: "01. Intro.vtt" for a single track, or "01. Intro.en.vtt",
// "01. Intro.fr.vtt", ... when there are several. Each tag is the track's
// language, or its name when it has none.
func subtitlePaths(videoPath string, tracks []subtitleTrack) []string {
	base := strings.TrimSuffix(videoPath, filepath.Ext(videoPath))
	if len(tracks) == 1 {
		return []string{base + ".vtt"}
	}
	paths := make([]string, len(tracks))
	used := map[string]int{}
	for i, t := range tracks {
		tag := t.language
		if tag == "" {
			tag = t.name
		}
		tag = strings.ReplaceAll(SafeFilename(tag), ".", "-")
		if tag == "untitled" || tag == "" {
			tag = fmt.Sprintf("track%d", i+1)
		}
		used[tag]++
		if used[tag] > 1 {
			tag = fmt.Sprintf("%s-%d", tag, used[tag])
		}
		paths[i] = base + "." + tag + ".vtt"
	}
	return paths
}

// DownloadSubtitles saves the subtitles the stream at manifestURL offers as
// WebVTT files next to videoPath (see subtitlePaths) and returns their paths.
// A stream without subtitles returns nothing and no error.
//
// Files that are already there are kept and returned without being
// downloaded again.
func (d *Downloader) DownloadSubtitles(ctx context.Context, manifestURL, videoPath string) ([]string, error) {
	baseURL, videoUID, err := extractBaseURLAndUID(manifestURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse manifest URL: %w", err)
	}
	master, err := d.fetchMasterPlaylist(ctx, manifestURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch master playlist: %w", err)
	}
	tracks := subtitleTracks(master)
	if len(tracks) == 0 {
		return nil, nil
	}

	var saved []string
	for i, path := range subtitlePaths(videoPath, tracks) {
		if fileExists(path) {
			saved = append(saved, path)
			continue
		}
		vtt, err := d.fetchSubtitleTrack(ctx, buildManifestURL(baseURL, videoUID, tracks[i].uri), baseURL)
		if err != nil {
			return saved, fmt.Errorf("subtitles %q: %w", trackLabel(tracks[i]), err)
		}
		if err := fsutil.CopyToFileAtomic(path, bytes.NewReader(vtt)); err != nil {
			return saved, err
		}
		saved = append(saved, path)
	}
	return saved, nil
}

func trackLabel(t subtitleTrack) string {
	if t.name != "" {
		return t.name
	}
	return t.language
}

// fetchSubtitleTrack downloads every piece of a subtitle media playlist and
// joins them into one WebVTT file.
func (d *Downloader) fetchSubtitleTrack(ctx context.Context, playlistURL, baseURL string) ([]byte, error) {
	body, err := d.readPlaylist(ctx, playlistURL, "subtitle")
	if err != nil {
		return nil, err
	}
	playlist, listType, err := m3u8.Decode(*bytes.NewBuffer(body), false)
	if err != nil {
		return nil, err
	}
	if listType != m3u8.MEDIA {
		return nil, fmt.Errorf("expected a media playlist for subtitles")
	}
	media := playlist.(*m3u8.MediaPlaylist)

	var pieces [][]byte
	for _, seg := range media.Segments {
		if seg == nil {
			continue
		}
		piece, err := d.fetchSmall(ctx, resolveSegmentURL(baseURL, seg.URI))
		if err != nil {
			return nil, err
		}
		pieces = append(pieces, piece)
	}
	if len(pieces) == 0 {
		return nil, fmt.Errorf("the subtitle playlist lists no files")
	}
	return mergeWebVTT(pieces)
}

// fetchSmall reads a small file into memory.
func (d *Downloader) fetchSmall(ctx context.Context, urlStr string) ([]byte, error) {
	resp, err := d.http.Get(ctx, urlStr)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, urlStr)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSubtitleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSubtitleBytes {
		return nil, fmt.Errorf("subtitle file is larger than %d bytes", maxSubtitleBytes)
	}
	return data, nil
}

// mergeWebVTT joins the pieces of a segmented WebVTT track into one file.
//
// Every piece starts with its own "WEBVTT" header, which may carry an
// X-TIMESTAMP-MAP line that ties it to the video's timestamps. The result
// keeps a single plain header and the cues of every piece in order. Cue times
// are kept as they are: the saved video starts at zero, as the cue times do.
// A cue that spans two pieces is often repeated in both; it is kept once.
func mergeWebVTT(pieces [][]byte) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("WEBVTT\n")
	seen := map[string]bool{}
	for i, piece := range pieces {
		piece = bytes.TrimPrefix(piece, []byte("\xef\xbb\xbf")) // byte order mark
		text := strings.ReplaceAll(string(piece), "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		if !strings.HasPrefix(text, "WEBVTT") {
			return nil, fmt.Errorf("subtitle piece %d is not WebVTT", i+1)
		}
		blocks := strings.Split(text, "\n\n")
		for _, block := range blocks[1:] { // blocks[0] is the header
			block = strings.Trim(block, "\n")
			if block == "" || !isCue(block) {
				continue
			}
			if seen[block] {
				continue
			}
			seen[block] = true
			out.WriteString("\n")
			out.WriteString(block)
			out.WriteString("\n")
		}
	}
	return out.Bytes(), nil
}

// isCue reports whether a WebVTT block is a cue (as opposed to a NOTE, STYLE
// or REGION block): one of its first two lines holds a "-->" timing.
func isCue(block string) bool {
	sc := bufio.NewScanner(strings.NewReader(block))
	for n := 0; n < 2 && sc.Scan(); n++ {
		if strings.Contains(sc.Text(), "-->") {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
