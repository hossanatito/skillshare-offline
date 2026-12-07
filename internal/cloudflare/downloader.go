package cloudflare

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/grafov/m3u8"
	"github.com/sardanioss/httpcloak"
	"golang.org/x/sync/errgroup"

	"github.com/hossanatito/skillshare-offline/internal/fsutil"
	"github.com/hossanatito/skillshare-offline/internal/throttle"
)

// idleTimeout aborts a segment download when no data arrives for this long.
const idleTimeout = 60 * time.Second

// ffmpegBinary is the ffmpeg command used to merge audio and video.
// Tests can point it elsewhere.
var ffmpegBinary = "ffmpeg"

// CheckFFmpeg reports an error if ffmpeg can't be found in PATH.
func CheckFFmpeg() error {
	return CheckFFmpegAt(ffmpegBinary)
}

// CheckFFmpegAt reports an error if bin can't be run. An empty bin means
// ffmpeg from PATH.
func CheckFFmpegAt(bin string) error {
	if bin == "" {
		bin = ffmpegBinary
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("ffmpeg not found in PATH (it is needed to merge audio and video): install it from https://ffmpeg.org/download.html")
	}
	return nil
}

// ErrPaused is the cause to cancel a download's context with to pause it
// (see context.WithCancelCause). A paused video keeps the pieces it has
// downloaded, and the next download of the same video starts from them.
// Cancelled for any other cause, it leaves nothing behind.
var ErrPaused = errors.New("paused")

// streamFile, in a video's folder of pieces, names the stream they are from.
// Pieces of another stream (another quality) are thrown away.
const streamFile = "stream.txt"

// DefaultSegmentConcurrency is how many segments of one video download at
// once when Options.SegmentConcurrency is not set.
const DefaultSegmentConcurrency = 4

// Downloader handles downloading videos from Cloudflare Streams
type Downloader struct {
	http        fetcher
	concurrency int
	ffmpeg      string
	progress    func(VideoProgress)
	limiter     *throttle.Limiter
}

// Options configures a Downloader. The zero value is ready to use.
type Options struct {
	// SegmentConcurrency is how many segments of one video download at once.
	// 0 means DefaultSegmentConcurrency.
	SegmentConcurrency int

	// HTTPClient, if set, is used instead of the default browser-like
	// client. Tests use it to talk to a local server.
	HTTPClient *http.Client

	// FFmpegPath, if set, is the ffmpeg executable used to merge audio and
	// video. The default is ffmpeg from PATH.
	FFmpegPath string

	// Progress, if set, is told how far each video is while it downloads.
	// See VideoProgress.
	Progress func(VideoProgress)

	// Limiter, if set, caps how fast the pieces are read, together with
	// everything else it limits.
	Limiter *throttle.Limiter
}

// NewDownloader creates a Cloudflare Stream downloader. Its HTTP client uses
// a Firefox TLS fingerprint unless opts.HTTPClient is set.
func NewDownloader(opts Options) *Downloader {
	d := &Downloader{
		concurrency: opts.SegmentConcurrency,
		ffmpeg:      opts.FFmpegPath,
		progress:    opts.Progress,
		limiter:     opts.Limiter,
	}
	if d.concurrency <= 0 {
		d.concurrency = DefaultSegmentConcurrency
	}
	if opts.HTTPClient != nil {
		d.http = stdFetcher{opts.HTTPClient}
	} else {
		d.http = cloakFetcher{httpcloak.New("firefox-133")}
	}
	return d
}

// Close releases resources used by the downloader
func (d *Downloader) Close() {
	if d.http != nil {
		d.http.Close()
	}
}

// Resolution represents an available video resolution
type Resolution struct {
	Name        string
	Resolution  string
	Bandwidth   uint32
	ManifestURL string
}

// DownloadVideo downloads a video from a Cloudflare Stream manifest URL
//
// maxHeight picks the quality (see selectBestVariant); 0 means the best
// available. It returns the resolution that was downloaded, e.g. "1280x720".
func (d *Downloader) DownloadVideo(ctx context.Context, manifestURL, outputPath string, maxHeight int) (string, error) {
	// Extract base URL and video UID
	baseURL, videoUID, err := extractBaseURLAndUID(manifestURL)
	if err != nil {
		return "", fmt.Errorf("failed to parse manifest URL: %w", err)
	}

	// Fetch master playlist
	masterPlaylist, err := d.fetchMasterPlaylist(ctx, manifestURL)
	if err != nil {
		return "", fmt.Errorf("failed to fetch master playlist: %w", err)
	}

	variant := selectBestVariant(masterPlaylist.Variants, maxHeight)
	if variant == nil {
		return "", fmt.Errorf("no suitable video quality found")
	}

	// Build the manifest URL for the selected quality
	qualityManifestURL := buildManifestURL(baseURL, videoUID, variant.URI)

	// Create temp directory for segments
	outputDir := filepath.Dir(outputPath)
	baseName := filepath.Base(outputPath)
	segmentDir := filepath.Join(outputDir, fmt.Sprintf(".segments_%s", baseName))
	if err := keepPiecesOf(segmentDir, streamKey(variant)); err != nil {
		return "", fmt.Errorf("failed to create output directory: %w", err)
	}
	saved := false
	defer func() {
		// Paused: the pieces stay for the next run. Otherwise they go.
		if saved || !errors.Is(context.Cause(ctx), ErrPaused) {
			os.RemoveAll(segmentDir)
		}
	}()

	// tr follows the downloads so Options.Progress can be told how far they are.
	var tr *tracker
	if d.progress != nil {
		tr = &tracker{path: outputPath, tell: d.progress}
	}

	// Download audio if available. A failure here fails the video, so a
	// file without sound is never saved as if it were complete.
	var audioPath string
	for _, alt := range variant.Alternatives {
		if alt.Type == "AUDIO" && alt.URI != "" {
			audioManifestURL := buildManifestURL(baseURL, videoUID, alt.URI)
			audioSegments, err := d.downloadSegments(ctx, audioManifestURL, baseURL, segmentDir, true, tr)
			if err != nil {
				return "", fmt.Errorf("failed to download audio: %w", err)
			}
			audioPath = filepath.Join(segmentDir, "audio.mp4")
			if err := concatenateSegments(audioSegments, audioPath); err != nil {
				return "", fmt.Errorf("failed to concatenate audio: %w", err)
			}
			break
		}
	}

	// Download video segments
	videoSegments, err := d.downloadSegments(ctx, qualityManifestURL, baseURL, segmentDir, false, tr)
	if err != nil {
		return "", fmt.Errorf("failed to download video segments: %w", err)
	}

	// Concatenate video segments
	videoPath := filepath.Join(segmentDir, "video.mp4")
	if err := concatenateSegments(videoSegments, videoPath); err != nil {
		return "", fmt.Errorf("failed to concatenate video: %w", err)
	}

	tr.merging()

	// Write the final file under a temporary name and rename it when done,
	// so an interrupted run never leaves a partial file at outputPath.
	err = fsutil.WriteAtomic(outputPath, func(tmpPath string) error {
		if audioPath != "" {
			if err := runFFmpeg(ctx, d.ffmpegCommand(), videoPath, audioPath, tmpPath); err != nil {
				return fmt.Errorf("failed to merge audio/video: %w", err)
			}
			return nil
		}
		if err := os.Rename(videoPath, tmpPath); err != nil {
			// If rename fails (cross-device), copy instead
			if err := copyFile(videoPath, tmpPath); err != nil {
				return fmt.Errorf("failed to move video to output: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	saved = true
	return variant.Resolution, nil
}

// streamKey tells apart the streams a video's pieces may come from.
func streamKey(v *m3u8.Variant) string {
	key := fmt.Sprintf("%s %d %s", v.Resolution, v.Bandwidth, v.URI)
	for _, alt := range v.Alternatives {
		if alt != nil && alt.Type == "AUDIO" {
			key += " audio:" + alt.URI
			break
		}
	}
	// Signed links change every time; the part before the query doesn't.
	if i := strings.IndexByte(key, '?'); i >= 0 {
		key = key[:i]
	}
	return key
}

// keepPiecesOf makes the folder of pieces ready for the stream key names:
// pieces a paused download of the same stream left are kept, any others are
// thrown away.
func keepPiecesOf(dir, key string) error {
	if old, err := os.ReadFile(filepath.Join(dir, streamFile)); err != nil || string(old) != key {
		os.RemoveAll(dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, streamFile), []byte(key), 0o644)
}

// GetAvailableResolutions returns the video qualities offered for a
// manifest, best first, without duplicates.
func (d *Downloader) GetAvailableResolutions(ctx context.Context, manifestURL string) ([]Resolution, error) {
	masterPlaylist, err := d.fetchMasterPlaylist(ctx, manifestURL)
	if err != nil {
		return nil, err
	}
	return resolutionsFromVariants(masterPlaylist.Variants), nil
}

// resolutionsFromVariants lists each resolution once (keeping its highest
// bitrate), sorted from highest to lowest.
func resolutionsFromVariants(variants []*m3u8.Variant) []Resolution {
	byRes := map[string]Resolution{}
	for _, v := range variants {
		if v == nil || v.Resolution == "" {
			continue
		}
		if cur, ok := byRes[v.Resolution]; !ok || v.Bandwidth > cur.Bandwidth {
			byRes[v.Resolution] = Resolution{
				Name:        fmt.Sprintf("%dp", variantHeight(v)),
				Resolution:  v.Resolution,
				Bandwidth:   v.Bandwidth,
				ManifestURL: v.URI,
			}
		}
	}
	out := make([]Resolution, 0, len(byRes))
	for _, r := range byRes {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		hi, hj := heightOf(out[i].Resolution), heightOf(out[j].Resolution)
		if hi != hj {
			return hi > hj
		}
		return out[i].Bandwidth > out[j].Bandwidth
	})
	return out
}

func (d *Downloader) fetchMasterPlaylist(ctx context.Context, urlStr string) (*m3u8.MasterPlaylist, error) {
	body, err := d.readPlaylist(ctx, urlStr, "master")
	if err != nil {
		return nil, err
	}

	playlist, listType, err := m3u8.Decode(*bytes.NewBuffer(body), false)
	if err != nil {
		return nil, err
	}

	if listType != m3u8.MASTER {
		return nil, fmt.Errorf("expected master playlist, got media playlist")
	}

	return playlist.(*m3u8.MasterPlaylist), nil
}

func (d *Downloader) downloadSegments(ctx context.Context, manifestURL, baseURL, outputDir string, isAudio bool, tr *tracker) ([]string, error) {
	body, err := d.readPlaylist(ctx, manifestURL, "media")
	if err != nil {
		return nil, err
	}

	playlist, listType, err := m3u8.Decode(*bytes.NewBuffer(body), false)
	if err != nil {
		return nil, err
	}

	if listType != m3u8.MEDIA {
		return nil, fmt.Errorf("expected media playlist")
	}

	mediaPlaylist := playlist.(*m3u8.MediaPlaylist)

	typeStr := "video"
	phase := PhaseVideo
	if isAudio {
		typeStr = "audio"
		phase = PhaseAudio
	}

	// Count what there is to fetch: the segments that exist, and the init
	// segment if the playlist has one.
	total := 0
	for _, seg := range mediaPlaylist.Segments {
		if seg != nil {
			total++
		}
	}
	if mediaPlaylist.Map != nil {
		total++
	}
	tr.start(phase, total)

	var initPath string
	// Handle init segment if present
	if mediaPlaylist.Map != nil {
		initURL := resolveSegmentURL(baseURL, mediaPlaylist.Map.URI)
		initPath = filepath.Join(outputDir, fmt.Sprintf("%s_init.mp4", typeStr))
		if err := d.fetchPiece(ctx, initURL, initPath, tr); err != nil {
			return nil, fmt.Errorf("failed to download init segment: %w", err)
		}
	}

	segmentPaths, err := downloadInOrder(ctx, len(mediaPlaylist.Segments), d.concurrency, func(ctx context.Context, idx int) (string, error) {
		seg := mediaPlaylist.Segments[idx]
		if seg == nil {
			return "", nil
		}
		segURL := resolveSegmentURL(baseURL, seg.URI)
		localPath := filepath.Join(outputDir, fmt.Sprintf("%s_seg_%05d.ts", typeStr, idx))
		if err := d.fetchPiece(ctx, segURL, localPath, tr); err != nil {
			return "", err
		}
		return localPath, nil
	})
	if err != nil {
		return nil, err
	}

	if initPath != "" {
		segmentPaths = append([]string{initPath}, segmentPaths...)
	}
	return segmentPaths, nil
}

// downloadInOrder runs fetch for indexes 0..n-1 with at most concurrency
// running at once, and returns the non-empty paths in index order, no matter
// which fetch finishes first.
//
// The first error cancels the context passed to the other fetches and stops
// new ones from starting; that error is returned. Cancelling ctx (Ctrl+C)
// does the same.
func downloadInOrder(ctx context.Context, n, concurrency int, fetch func(ctx context.Context, idx int) (string, error)) ([]string, error) {
	if concurrency < 1 {
		concurrency = 1
	}

	// Each index gets a fixed slot so the result keeps playlist order.
	slots := make([]string, n)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for i := 0; i < n; i++ {
		if gctx.Err() != nil {
			break // an earlier fetch failed or the user cancelled
		}
		idx := i
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			path, err := fetch(gctx, idx)
			if err != nil {
				return err
			}
			slots[idx] = path
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	paths := make([]string, 0, n)
	for _, p := range slots {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// fetchPiece downloads one piece, unless a paused run already did.
func (d *Downloader) fetchPiece(ctx context.Context, urlStr, path string, tr *tracker) error {
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		tr.kept(fi.Size())
		return nil
	}
	return d.downloadFile(ctx, urlStr, path, tr)
}

func (d *Downloader) downloadFile(parent context.Context, urlStr, path string, tr *tracker) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	resp, err := d.http.Get(ctx, urlStr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, urlStr)
	}

	tr.size(resp.ContentLength)

	body := fsutil.NewIdleTimeoutReader(resp.Body, idleTimeout, cancel)
	defer body.Stop()

	if err := fsutil.CopyToFileAtomic(path, tr.count(d.limiter.Reader(parent, body))); err != nil {
		if parent.Err() == nil && ctx.Err() != nil {
			return fmt.Errorf("download stalled: no data for %s from %s", idleTimeout, urlStr)
		}
		return err
	}
	tr.finished()
	return nil
}

// manifestURLRe splits a Cloudflare Stream manifest URL into its base URL
// and video UID.
var manifestURLRe = regexp.MustCompile(`^(https?://[^/]+)/([^/]+)/manifest/video\.m3u8`)

func extractBaseURLAndUID(manifestURL string) (baseURL, uid string, err error) {
	matches := manifestURLRe.FindStringSubmatch(manifestURL)
	if len(matches) == 3 {
		return matches[1], matches[2], nil
	}
	return "", "", fmt.Errorf("could not parse manifest URL: %s", manifestURL)
}

func buildManifestURL(baseURL, videoUID, relativeURI string) string {
	relativeURI = strings.TrimPrefix(relativeURI, "../")
	return fmt.Sprintf("%s/%s/manifest/%s", baseURL, videoUID, relativeURI)
}

func resolveSegmentURL(baseURL, segmentURI string) string {
	for strings.HasPrefix(segmentURI, "../") {
		segmentURI = strings.TrimPrefix(segmentURI, "../")
	}

	if strings.HasPrefix(segmentURI, "http://") || strings.HasPrefix(segmentURI, "https://") {
		return segmentURI
	}

	parsedBase, err := url.Parse(baseURL)
	if err != nil {
		return baseURL + "/" + segmentURI
	}

	return fmt.Sprintf("%s://%s/%s", parsedBase.Scheme, parsedBase.Host, segmentURI)
}

// ParseQuality reads a --quality value and returns the wanted video height
// in pixels. It accepts "1080p", "1080" or "1920x1080" (case-insensitive).
// An empty value returns 0, meaning the best available.
func ParseQuality(q string) (int, error) {
	orig := q
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" || q == "best" {
		return 0, nil
	}
	if i := strings.IndexByte(q, 'x'); i >= 0 {
		q = q[i+1:] // "1920x1080" -> "1080"
	}
	q = strings.TrimSuffix(q, "p")
	h, err := strconv.Atoi(q)
	if err != nil || h <= 0 || h > 10000 {
		return 0, fmt.Errorf("invalid quality %q: use a height like 720p or 1080, or a resolution like 1920x1080", orig)
	}
	return h, nil
}

// heightOf returns the height from a "WIDTHxHEIGHT" resolution, or 0.
func heightOf(resolution string) int {
	i := strings.IndexByte(resolution, 'x')
	if i < 0 {
		return 0
	}
	h, err := strconv.Atoi(resolution[i+1:])
	if err != nil {
		return 0
	}
	return h
}

func variantHeight(v *m3u8.Variant) int { return heightOf(v.Resolution) }

// selectBestVariant picks the stream to download.
//
//   - maxHeight 0: the highest bitrate.
//   - otherwise: the highest quality that is not taller than maxHeight, so
//     asking for 1080p on a class that only goes up to 720p gets 720p. If
//     every stream is taller, the smallest one is used.
//
// Among streams of the same height the highest bitrate wins. Streams with no
// resolution listed are only used when nothing else is available.
func selectBestVariant(variants []*m3u8.Variant, maxHeight int) *m3u8.Variant {
	var best, smallest, unknown *m3u8.Variant
	better := func(a, b *m3u8.Variant) bool { // is a better than b?
		if b == nil {
			return true
		}
		ha, hb := variantHeight(a), variantHeight(b)
		if ha != hb {
			return ha > hb
		}
		return a.Bandwidth > b.Bandwidth
	}

	for _, v := range variants {
		if v == nil {
			continue
		}
		if maxHeight == 0 {
			if best == nil || v.Bandwidth > best.Bandwidth {
				best = v
			}
			continue
		}
		h := variantHeight(v)
		switch {
		case h == 0:
			if unknown == nil || v.Bandwidth > unknown.Bandwidth {
				unknown = v
			}
		case h <= maxHeight:
			if better(v, best) {
				best = v
			}
		default:
			if smallest == nil || h < variantHeight(smallest) ||
				(h == variantHeight(smallest) && v.Bandwidth > smallest.Bandwidth) {
				smallest = v
			}
		}
	}

	switch {
	case best != nil:
		return best
	case smallest != nil:
		return smallest
	default:
		return unknown
	}
}

func concatenateSegments(segments []string, outputPath string) error {
	if len(segments) == 0 {
		return fmt.Errorf("no segments to concatenate")
	}

	output, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer output.Close()

	for _, segPath := range segments {
		input, err := os.Open(segPath)
		if err != nil {
			return err
		}
		_, err = io.Copy(output, input)
		input.Close()
		if err != nil {
			return err
		}
		os.Remove(segPath)
	}

	return nil
}

// ffmpegCommand returns the ffmpeg executable this downloader runs.
func (d *Downloader) ffmpegCommand() string {
	if d.ffmpeg != "" {
		return d.ffmpeg
	}
	return ffmpegBinary
}

func mergeAudioVideo(ctx context.Context, videoPath, audioPath, outputPath string) error {
	return runFFmpeg(ctx, ffmpegBinary, videoPath, audioPath, outputPath)
}

// runFFmpeg merges videoPath and audioPath into outputPath with the given
// ffmpeg executable, copying both streams without re-encoding them.
func runFFmpeg(ctx context.Context, binary, videoPath, audioPath, outputPath string) error {
	output, err := mergeCommand(ctx, binary, videoPath, audioPath, outputPath).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("ffmpeg error: %v\n%s", err, string(output))
	}

	return nil
}

// mergeCommand is the ffmpeg run that joins videoPath and audioPath into
// outputPath. It gets no window of its own; see hideWindow.
func mergeCommand(ctx context.Context, binary, videoPath, audioPath, outputPath string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, "-y",
		"-loglevel", "error",
		"-i", videoPath,
		"-i", audioPath,
		"-c:v", "copy",
		"-c:a", "copy",
		outputPath,
	)
	hideWindow(cmd)
	return cmd
}

func copyFile(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	destination, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destination.Close()

	_, err = io.Copy(destination, source)
	return err
}

// maxFilenameBytes caps a cleaned title. Most file systems allow 255 bytes
// per name; this leaves room for prefixes like "01. " and ".part.mp4".
const maxFilenameBytes = 200

// windowsReserved are names Windows won't allow for a file, with or without
// an extension (CON, CON.zip, ...).
var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SafeFilename turns a title into a file name that works on Windows, macOS
// and Linux. It replaces characters those systems don't allow, removes
// control characters, collapses whitespace, never cuts a multi-byte
// character in half, avoids Windows' reserved names and trailing dots, and
// never returns an empty name.
func SafeFilename(title string) string {
	if !utf8.ValidString(title) {
		title = strings.ToValidUTF8(title, "")
	}

	var b strings.Builder
	for _, r := range title {
		switch {
		case r == '/' || r == '\\' || r == ':':
			b.WriteRune('-')
		case strings.ContainsRune(`*?"<>|`, r):
			// drop
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r) || r == '\uFEFF':
			// drop
		default:
			b.WriteRune(r)
		}
	}
	safe := strings.Join(strings.Fields(b.String()), " ")

	if len(safe) > maxFilenameBytes {
		cut := maxFilenameBytes
		for cut > 0 && !utf8.RuneStart(safe[cut]) {
			cut-- // step back to the start of the character
		}
		safe = safe[:cut]
	}

	// Windows doesn't allow names ending in a dot or space; a leading dot
	// would hide the file on macOS and Linux.
	safe = strings.TrimRight(safe, ". ")
	safe = strings.TrimLeft(safe, ". ")

	if safe == "" {
		return "untitled"
	}

	base := safe
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	if windowsReserved[strings.ToUpper(strings.TrimSpace(base))] {
		safe = "_" + safe
	}
	return safe
}
