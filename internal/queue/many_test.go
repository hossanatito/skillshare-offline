package queue

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestAddresses(t *testing.T) {
	cases := map[string][]string{
		"https://www.skillshare.com/en/classes/a/42\nhttps://www.skillshare.com/en/classes/b/43": {
			"https://www.skillshare.com/en/classes/a/42", "https://www.skillshare.com/en/classes/b/43"},
		// A text box that dropped the line break.
		"https://www.skillshare.com/en/classes/a/42https://www.skillshare.com/en/classes/b/43": {
			"https://www.skillshare.com/en/classes/a/42", "https://www.skillshare.com/en/classes/b/43"},
		"see skillshare.com/classes/a/42, and www.skillshare.com/en/classes/b/43.": {
			"skillshare.com/classes/a/42", "www.skillshare.com/en/classes/b/43"},
		"(https://example.com/x) 'https://www.skillshare.com/en/user/ada'": {
			"https://example.com/x", "https://www.skillshare.com/en/user/ada"},
		"no address here": nil,
		"":                nil,
	}
	for text, want := range cases {
		if got := Addresses(text); !reflect.DeepEqual(got, want) {
			t.Errorf("Addresses(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestAddManyAddsWhatItCanAndSaysWhatItCouldNot(t *testing.T) {
	h := newHarness(t)
	h.classes[urlA] = class(42, "Watercolor Basics", 2)
	h.classes[urlB] = class(43, "Drawing From Scratch", 1)
	h.classes[urlC] = class(44, "Hand Lettering", 1)
	h.add(urlA) // already in the list
	other := "https://www.skillshare.com/en/classes/film-photography/45"
	h.classes[other] = class(45, "Film Photography", 1)

	text := urlB + "\n" + urlA + "\nhttps://www.skillshare.com/en/user/ada\nhttps://www.skillshare.com/en/browse/art\n" + urlC + " " + urlB + "\n" + other
	got, err := h.q.AddMany(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	want := []AddResult{
		{URL: urlB, ID: "2"},
		{URL: urlA, Duplicate: true, Error: ErrDuplicate.Error()},
		{URL: "https://www.skillshare.com/en/user/ada", Error: "a teacher's profile; add it on its own to pick its classes"},
		{URL: "https://www.skillshare.com/en/browse/art", Error: "not the address of a class"},
		{URL: urlC, ID: "3"},
		{URL: urlB, Duplicate: true, Error: "already earlier in the list you pasted"},
		{URL: other, ID: "4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AddMany =\n%+v\nwant\n%+v", got, want)
	}
	views := h.q.Views()
	if len(views) != 4 {
		t.Fatalf("%d classes in the list, want 4", len(views))
	}
	for i, title := range []string{"Watercolor Basics", "Drawing From Scratch", "Hand Lettering", "Film Photography"} {
		if views[i].Title != title || views[i].State != JobReady {
			t.Errorf("class %d is %q, %s; want %q, ready", i+1, views[i].Title, views[i].State, title)
		}
	}
}

func TestAddManyReportsALoadThatFailed(t *testing.T) {
	h := newHarness(t)
	h.failLoading(errors.New("class not found (ID: 42)"))
	got, err := h.q.AddMany(context.Background(), urlA)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "1" || got[0].Error != "class not found (ID: 42)" {
		t.Errorf("AddMany = %+v", got)
	}
	h.waitForStates(JobFailed)
}

func TestAddManyWithoutAnAddress(t *testing.T) {
	h := newHarness(t)
	if _, err := h.q.AddMany(context.Background(), "hello there"); !errors.Is(err, ErrNoAddress) {
		t.Errorf("AddMany of no address gave %v, want ErrNoAddress", err)
	}
}
