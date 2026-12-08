package library

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeSized(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSizesAndDelete(t *testing.T) {
	out := t.TempDir()
	big := filepath.Join(out, "[42] Watercolor Basics")
	writeSized(t, filepath.Join(big, "01. Welcome.mp4"), 3000)
	writeSized(t, filepath.Join(big, "02. Washes.mp4"), 2000)
	writeSized(t, filepath.Join(big, "02. Washes.en.vtt"), 10)
	writeSized(t, filepath.Join(big, "resources", "guide.pdf"), 500)
	writeSized(t, filepath.Join(big, ".segments_03. Wet.mp4", "seg_0.ts"), 100)
	small := filepath.Join(out, "Renamed by hand")
	writeSized(t, filepath.Join(small, "class.json"), 0)
	if err := os.WriteFile(filepath.Join(small, "class.json"), []byte(`{"id":7,"title":"Hand Lettering"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeSized(t, filepath.Join(small, "01. Strokes.mp4"), 400)
	// Not class folders: never measured, never deleted.
	writeSized(t, filepath.Join(out, "Holiday photos", "beach.jpg"), 9000)
	writeSized(t, filepath.Join(out, "notes.txt"), 9000)

	got, err := Sizes(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []FolderSize{
		{Folder: "[42] Watercolor Basics", Title: "Watercolor Basics", ClassID: 42, Bytes: 5610, Videos: 2},
		{Folder: "Renamed by hand", Title: "Hand Lettering", ClassID: 7, Bytes: int64(400 + len(`{"id":7,"title":"Hand Lettering"}`)), Videos: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Sizes =\n%+v\nwant\n%+v", got, want)
	}

	for _, bad := range []string{"Holiday photos", "..", "", "[42] Watercolor Basics/resources", "missing"} {
		if err := Delete(out, bad); err == nil {
			t.Errorf("Delete(%q) worked", bad)
		}
	}
	if err := Delete(out, "Holiday photos"); !errors.Is(err, ErrNotAClass) {
		t.Errorf("deleting a folder that isn't a class gave %v", err)
	}
	if err := Delete(out, "[42] Watercolor Basics"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(big); !os.IsNotExist(err) {
		t.Errorf("the class folder is still there: %v", err)
	}
	for _, kept := range []string{small, filepath.Join(out, "Holiday photos"), filepath.Join(out, "notes.txt")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s went too: %v", kept, err)
		}
	}
	if missing, err := Sizes(filepath.Join(out, "nope")); err != nil || len(missing) != 0 {
		t.Errorf("Sizes of a missing folder = %v, %v", missing, err)
	}
}
