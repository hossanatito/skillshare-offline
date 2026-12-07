//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/queue"
)

// nothingLoads is a list of classes for a test that downloads nothing.
func nothingLoads() *queue.Queue {
	return queue.New(queue.Deps{
		Load: func(context.Context, string, string) (*app.Class, []cloudflare.Resolution, error) {
			return nil, nil, errors.New("nothing is read in this test")
		},
		Run: func(context.Context, *app.Class, app.Options, app.Reporter) (app.Result, error) {
			return app.Result{}, nil
		},
	}, queue.Hooks{})
}

// aKeptClass is a class as the window last showed it.
var aKeptClass = queue.JobView{
	ID: "7", URL: "https://www.skillshare.com/en/classes/watercolor-basics/42", State: queue.JobDone,
	ClassID: 42, Title: "Watercolor Basics", Teacher: "Ada Lovelace", NumVideos: 2, Duration: "20:00",
	Dir: `C:\Users\sam\Videos\Skillshare\[42] Watercolor Basics`, Collapsed: true,
	Lessons: []queue.LessonView{
		{Number: 1, Title: "Welcome & tools", Duration: "10:00", HasVideo: true, File: "01. Welcome & tools.mp4", Selected: true, State: "done", Resolution: "1280x720", BytesTotal: -1},
		{Number: 2, Title: "Washes", Duration: "10:00", HasVideo: true, File: "02. Washes.mp4", Selected: true, State: "exists", BytesTotal: -1},
	},
	Resources: []queue.ResourceView{{Name: "Project Guide", Size: "48.2 KB", State: "done"}},
}

func TestHistoryFileKeepsTheList(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "skillshare-offline")
	path := filepath.Join(folder, "history.json")

	// No file yet: nothing was kept.
	saved, err := readHistory(path)
	if err != nil || len(saved.Jobs) != 0 {
		t.Fatalf("without a file: %+v, %v; want an empty list and no error", saved, err)
	}

	want := queue.Saved{Jobs: []queue.JobView{aKeptClass}}
	if err := writeHistory(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the list came back as\n%+v\nwant\n%+v", got, want)
	}
	// The file is one a person can read, and the only one there.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || data[0] != '{' || data[len(data)-1] != '\n' {
		t.Errorf("the list of classes is kept in an unexpected way: %q", data)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "history.json" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("the folder of the list has %v, want history.json alone", names)
	}

	// A file that is no list says so, rather than giving half of one.
	if err := os.WriteFile(path, []byte(`{"jobs": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readHistory(path); err == nil {
		t.Error("a file that is no list gave no error")
	}
}

func TestSaveHistoryWritesWhatTheListHas(t *testing.T) {
	s := &Service{historyFile: filepath.Join(t.TempDir(), "history.json"), queue: nothingLoads()}
	if err := s.queue.Restore(queue.Saved{Jobs: []queue.JobView{aKeptClass}}); err != nil {
		t.Fatal(err)
	}

	s.saveHistory()

	saved, err := readHistory(s.historyFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Jobs) != 1 {
		t.Fatalf("%d classes were kept, want 1", len(saved.Jobs))
	}
	got := saved.Jobs[0]
	// As the app shows the class again, with a number of its own.
	if got.ID != "1" || got.URL != aKeptClass.URL || got.Title != aKeptClass.Title || got.State != queue.JobDone || !got.Collapsed ||
		len(got.Lessons) != 2 || got.Lessons[0].State != "done" || got.Lessons[0].Resolution != "1280x720" ||
		len(got.Resources) != 1 || got.LessonsDone != 2 {
		t.Errorf("what was kept is %+v", got)
	}
}

func TestSaveHistoryKeepsNothingWithoutAFile(t *testing.T) {
	// A service made by a test has no file to keep the list in, and doesn't
	// go looking for one in the user's files.
	s := &Service{queue: nothingLoads()}
	s.saveHistory()
	s.restoreHistory()
	if views := s.queue.Views(); len(views) != 0 {
		t.Errorf("%d classes came from nowhere: %+v", len(views), views)
	}
}
