package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// LoadCookies reads a cookies file in Netscape format (cookies.txt, as
// browser extensions export it) or a raw Cookie header, and returns its
// Skillshare cookies as a Cookie header value.
func LoadCookies(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read cookie file: %w", err)
	}
	cookies := skillshare.ParseCookiesFromFile(string(data))
	if cookies == "" {
		return "", fmt.Errorf("no cookies found in %s", path)
	}
	return cookies, nil
}

// SignInSoon is how long before the sign-in of a cookies file runs out that
// SignInWarning starts to say so.
const SignInSoon = 5 * 24 * time.Hour

// ReadSignInExpiry reads when the sign-in of a cookies file runs out, going
// by the dates in it. Nothing is known of a file that can't be read.
func ReadSignInExpiry(path string) skillshare.SignInExpiry {
	data, err := os.ReadFile(path)
	if err != nil {
		return skillshare.SignInExpiry{}
	}
	return skillshare.ReadSignInExpiry(string(data))
}

// SignInWarning says, at now, whether the sign-in of a cookies file has
// run out or soon will, going by the dates in the file; "" when it hasn't
// or the file doesn't say. The dates are the browser's, so this is a
// warning, not a verdict: only Skillshare knows for sure.
func SignInWarning(path string, now time.Time) string {
	e := ReadSignInExpiry(path)
	name := filepath.Base(path)
	switch {
	case e.Expired(now):
		return fmt.Sprintf("the sign-in in %s ran out on %s; export it again while signed in to Skillshare", name, e.Expires.Local().Format("2 January 2006"))
	case e.ExpiresWithin(now, SignInSoon):
		days := int(e.Expires.Sub(now).Hours()/24) + 1
		when := fmt.Sprintf("in %d days", days)
		if days == 1 {
			when = "within a day"
		}
		return fmt.Sprintf("the sign-in in %s runs out %s, on %s; export it again soon", name, when, e.Expires.Local().Format("2 January 2006"))
	}
	return ""
}

// Class is a class loaded from Skillshare, ready to be inspected or
// downloaded.
type Class struct {
	ID        int
	Title     string
	Teacher   string
	NumVideos int    // as Skillshare counts them
	Duration  string // total video duration, as Skillshare formats it
	// Dir is the folder the class is saved in, inside the output directory.
	Dir     string
	Lessons []Lesson

	courseURL string // the class page
	webURL    string // where Skillshare keeps the project guide
	imageURL  string // the class' cover picture
	thumbURL  string // a smaller one, for the list of classes
}

// Lesson is one video of a class.
type Lesson struct {
	// Number is the lesson's position in the class, starting at 1. It is also
	// the number its file name starts with.
	Number int
	Title  string
	// Duration is the video's length, as Skillshare formats it.
	Duration string
	// Seconds is the video's length in seconds, or 0 when unknown.
	Seconds  int
	HasVideo bool
	// File is the name the video is saved under, e.g. "01. Introduction.mp4".
	File string
	// Exists reports that an earlier run already saved the video.
	Exists bool

	streamURL string // link to the stream endpoint that returns the HLS manifest URL
}

// ClassDir returns the folder a class is saved in.
func ClassDir(outputDir string, classID int, title string) string {
	return filepath.Join(outputDir, fmt.Sprintf("[%d] %s", classID, cloudflare.SafeFilename(title)))
}

// LoadClass fetches a class' details: its title, teacher and lessons.
func LoadClass(ctx context.Context, client *skillshare.Client, courseURL, outputDir string) (*Class, error) {
	classID, err := skillshare.ParseCourseURL(courseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid course URL: %w", err)
	}
	classData, err := client.FetchClassData(ctx, classID)
	if err != nil {
		return nil, err
	}

	class := &Class{
		ID:        classID,
		Title:     classData.Title,
		Teacher:   classData.Embedded.Teacher.FullName,
		NumVideos: classData.NumVideos,
		Duration:  classData.TotalVideosDuration,
		Dir:       ClassDir(outputDir, classID, classData.Title),
		courseURL: courseURL,
		webURL:    classData.WebURL,
		imageURL:  firstNonEmpty(classData.ImageHuge, classData.ImageThumbnail, classData.ImageSmall),
		thumbURL:  firstNonEmpty(classData.ImageThumbnail, classData.ImageSmall, classData.ImageHuge),
	}
	for i, l := range classData.ToLessons() {
		lesson := Lesson{
			Number:    i + 1,
			Title:     l.Title,
			Duration:  l.Duration,
			Seconds:   l.Seconds,
			HasVideo:  l.StreamURL != "",
			streamURL: l.StreamURL,
			File:      videoFilename(i+1, cloudflare.SafeFilename(l.Title)),
		}
		if _, err := os.Stat(filepath.Join(class.Dir, lesson.File)); err == nil {
			lesson.Exists = true
		}
		class.Lessons = append(class.Lessons, lesson)
	}
	return class, nil
}

// Prepare creates the class folder.
func (c *Class) Prepare() error {
	return os.MkdirAll(c.Dir, 0o755)
}

// Qualities lists the video qualities a class offers.
type Qualities struct {
	// Lesson is the lesson that was checked; the others usually offer the same.
	Lesson string
	// Offered are the qualities, best first.
	Offered []cloudflare.Resolution
}

// Qualities returns the video qualities the class offers, read from its first
// lesson with a video.
func (c *Class) Qualities(ctx context.Context, client *skillshare.Client, downloader *cloudflare.Downloader) (*Qualities, error) {
	for _, lesson := range c.Lessons {
		if lesson.streamURL == "" {
			continue
		}
		videoURL, err := client.GetVideoStreamURL(ctx, lesson.streamURL)
		if err != nil {
			return nil, fmt.Errorf("failed to get video URL: %w", err)
		}
		resolutions, err := downloader.GetAvailableResolutions(ctx, videoURL)
		if err != nil {
			return nil, fmt.Errorf("failed to read qualities: %w", err)
		}
		return &Qualities{Lesson: lesson.Title, Offered: resolutions}, nil
	}
	return nil, fmt.Errorf("no lesson with a video found")
}

// FormatQualities lists qualities the way --list-qualities prints them.
func FormatQualities(q *Qualities) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Qualities available (from lesson %q):\n", q.Lesson)
	if len(q.Offered) == 0 {
		b.WriteString("  none listed\n")
	}
	for _, r := range q.Offered {
		fmt.Fprintf(&b, "  %-6s %-10s %6.1f Mbps\n", r.Name, r.Resolution, float64(r.Bandwidth)/1e6)
	}
	b.WriteString("Pass one with --quality, e.g. --quality 720p. Other lessons usually offer the same.\n")
	return b.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
