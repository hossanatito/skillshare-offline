//go:build windows

package main

import (
	"reflect"
	"testing"

	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

func TestTeacherViewMarksClassesInTheList(t *testing.T) {
	p := &skillshare.Profile{Name: "Ada", Username: "ada", URL: "https://www.skillshare.com/en/user/ada", Classes: []skillshare.ProfileClass{
		{ID: 1, Title: "One", URL: "u1", Duration: "1h", Students: "10", Section: "A"},
		{ID: 2, Title: "Two", URL: "u2", Section: "B"},
	}}
	got := teacherView(p, map[int]bool{2: true, 3: true})
	want := TeacherView{Name: "Ada", Username: "ada", URL: "https://www.skillshare.com/en/user/ada", Classes: []TeacherClassView{
		{ID: 1, Title: "One", URL: "u1", Duration: "1h", Students: "10", Section: "A"},
		{ID: 2, Title: "Two", URL: "u2", Section: "B", InList: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if empty := teacherView(&skillshare.Profile{}, nil); empty.Classes == nil {
		t.Error("no classes should be an empty list, not null, for the page")
	}
}
