// Package library lists the classes that are saved in the output folder and
// serves their files to the desktop app's player.
//
// It only reads what downloads left behind: the videos, their subtitles, and
// the class.json each run writes. Folders an older version saved, without a
// class.json, are listed from their file names.
package library

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
)

// Class is a class saved in the output folder.
type Class struct {
	// Folder is the class' folder name inside the output folder. It is what
	// identifies the class to the player.
	Folder   string `json:"folder"`
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Teacher  string `json:"teacher"`
	Duration string `json:"duration"`
	URL      string `json:"url"`
	// Cover is the picture's file name, or empty when there is none.
	Cover string `json:"cover"`
	// Lessons are the lessons whose videos are saved, in class order.
	Lessons []Lesson `json:"lessons"`
	// Missing counts lessons with a video that are not saved.
	Missing int `json:"missing"`
	// Resources is true when the class has a resources folder.
	Resources bool `json:"resources"`
	// Saved is when the class was last downloaded.
	Saved time.Time `json:"saved"`
}

// Lesson is a saved video.
type Lesson struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	File     string `json:"file"`
	Duration string `json:"duration"`
	Seconds  int    `json:"seconds"`
	// Subtitles are the subtitle files saved next to the video.
	Subtitles []Subtitle `json:"subtitles"`
	// Position is where watching stopped, in seconds, and Watched says the
	// lesson was seen to the end. The app fills them in from its Progress.
	Position float64 `json:"position"`
	Watched  bool    `json:"watched"`
}

// Subtitle is one subtitle file of a lesson.
type Subtitle struct {
	File string `json:"file"`
	// Language is the tag in the file name ("en" in "01. Intro.en.vtt"), or
	// empty for the only track.
	Language string `json:"language"`
}

// videoExts are the video files a class folder can hold.
var videoExts = map[string]bool{".mp4": true}

// classFolderRe matches the "[id] Title" folders downloads are saved in.
var classFolderRe = regexp.MustCompile(`^\[(\d+)\] (.+)$`)

// lessonFileRe matches "NN. Title.mp4".
var lessonFileRe = regexp.MustCompile(`^(\d+)\. (.+)\.[^.]+$`)

// Scan lists the classes saved in outputDir, the most recently saved first.
// Folders that hold no video are left out. A missing outputDir is an empty
// library.
func Scan(outputDir string) ([]Class, error) {
	entries, err := os.ReadDir(outputDir)
	if os.IsNotExist(err) {
		return []Class{}, nil
	}
	if err != nil {
		return nil, err
	}
	classes := []Class{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if c, ok := scanClass(filepath.Join(outputDir, e.Name())); ok {
			classes = append(classes, c)
		}
	}
	sort.SliceStable(classes, func(i, j int) bool {
		if !classes[i].Saved.Equal(classes[j].Saved) {
			return classes[i].Saved.After(classes[j].Saved)
		}
		return strings.ToLower(classes[i].Title) < strings.ToLower(classes[j].Title)
	})
	return classes, nil
}

// scanClass reads one class folder.
func scanClass(dir string) (Class, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Class{}, false
	}
	files := map[string]bool{}
	var newest time.Time
	resources := false
	for _, e := range entries {
		if e.IsDir() {
			resources = resources || e.Name() == "resources"
			continue
		}
		if !e.Type().IsRegular() || strings.Contains(e.Name(), ".part.") {
			continue
		}
		files[e.Name()] = true
		if videoExts[strings.ToLower(filepath.Ext(e.Name()))] {
			if fi, err := e.Info(); err == nil && fi.ModTime().After(newest) {
				newest = fi.ModTime()
			}
		}
	}

	c := Class{Folder: filepath.Base(dir), Resources: resources, Saved: newest, Lessons: []Lesson{}}
	if info, err := app.ReadClassInfo(dir); err == nil {
		c.ID, c.Title, c.Teacher, c.Duration, c.URL = info.ID, info.Title, info.Teacher, info.Duration, info.URL
		if info.Cover != "" && files[info.Cover] && filepath.Base(info.Cover) == info.Cover {
			c.Cover = info.Cover
		}
		for _, l := range info.Lessons {
			if !files[l.File] || filepath.Base(l.File) != l.File {
				if l.HasVideo {
					c.Missing++
				}
				continue
			}
			c.Lessons = append(c.Lessons, Lesson{
				Number: l.Number, Title: l.Title, File: l.File,
				Duration: l.Duration, Seconds: l.Seconds,
				Subtitles: subtitlesOf(l.File, files),
			})
		}
	} else {
		// Saved before class.json existed: read what the names say.
		if m := classFolderRe.FindStringSubmatch(c.Folder); m != nil {
			c.ID, _ = strconv.Atoi(m[1])
			c.Title = m[2]
		} else {
			c.Title = c.Folder
		}
		if files[app.CoverFile] {
			c.Cover = app.CoverFile
		}
		for name := range files {
			if !videoExts[strings.ToLower(filepath.Ext(name))] {
				continue
			}
			l := Lesson{File: name, Title: strings.TrimSuffix(name, filepath.Ext(name))}
			if m := lessonFileRe.FindStringSubmatch(name); m != nil {
				l.Number, _ = strconv.Atoi(m[1])
				l.Title = m[2]
			}
			l.Subtitles = subtitlesOf(name, files)
			c.Lessons = append(c.Lessons, l)
		}
		sort.Slice(c.Lessons, func(i, j int) bool {
			a, b := c.Lessons[i], c.Lessons[j]
			if a.Number != b.Number {
				return a.Number < b.Number
			}
			return a.File < b.File
		})
	}
	if len(c.Lessons) == 0 {
		return Class{}, false
	}
	return c, true
}

// subtitlesOf finds the subtitle files of a video: "01. Intro.vtt" and
// "01. Intro.<language>.vtt".
func subtitlesOf(video string, files map[string]bool) []Subtitle {
	base := strings.TrimSuffix(video, filepath.Ext(video))
	out := []Subtitle{}
	for name := range files {
		if !strings.EqualFold(filepath.Ext(name), ".vtt") {
			continue
		}
		stem := name[:len(name)-len(".vtt")]
		switch {
		case stem == base:
			out = append(out, Subtitle{File: name})
		case strings.HasPrefix(stem, base+"."):
			lang := stem[len(base)+1:]
			if lang != "" && !strings.ContainsAny(lang, ". ") {
				out = append(out, Subtitle{File: name, Language: lang})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}
