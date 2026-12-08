package skillshare

import (
	"context"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParseTeacherURL(t *testing.T) {
	good := map[string]string{
		"https://www.skillshare.com/en/user/bydylanm":                             "bydylanm",
		"https://www.skillshare.com/en/user/bydylanm?via=card-teacher-popover-en": "bydylanm",
		"https://www.skillshare.com/user/some.one_2/achievements":                 "some.one_2",
		"www.skillshare.com/pt-br/user/ana":                                       "ana",
		"skillshare.com/EN/user/Mixed":                                            "Mixed",
	}
	for in, want := range good {
		if got, err := ParseTeacherURL(in); err != nil || got != want {
			t.Errorf("ParseTeacherURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"",
		"https://www.skillshare.com/en/classes/x/123",
		"https://example.com/en/user/someone",
		"https://www.skillshare.com/en/user/",
	} {
		if _, err := ParseTeacherURL(in); err == nil {
			t.Errorf("ParseTeacherURL(%q) should fail", in)
		}
	}
}

func readProfile(t *testing.T) []byte {
	t.Helper()
	page, err := os.ReadFile("testdata/profile.html")
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestParseTeacherPage(t *testing.T) {
	got, err := ParseTeacherPage(readProfile(t))
	if err != nil {
		t.Fatal(err)
	}
	want := &Profile{
		Name:     "Ada Teacher",
		Username: "adateacher",
		URL:      "https://www.skillshare.com/en/user/adateacher",
		Classes: []ProfileClass{
			{ID: 1111, Title: "Watercolor Basics", URL: "https://www.skillshare.com/en/classes/watercolor-basics/1111",
				Image: "https://static.skillshare.com/uploads/a/original", Duration: "1h 42m", Seconds: 6130, Students: "11,287", Section: "Start here"},
			{ID: 2222, Title: "Gouache & Ink", URL: "https://www.skillshare.com/en/classes/gouache-and-ink/2222",
				Image: "https://static.skillshare.com/uploads/b/original", Duration: "48m", Seconds: 2880, Students: "512", Section: "Start here"},
			{ID: 5555, Title: "Lettering on the iPad", URL: "https://www.skillshare.com/en/classes/lettering-on-the-ipad/5555",
				Duration: "2h 5m", Seconds: 7500, Section: "Digital"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestParseTeacherPageProblems(t *testing.T) {
	page := string(readProfile(t))
	cases := map[string]string{
		"<html>signed out</html>": "no list of classes",
		strings.Replace(page, `"isProfilePrivate":0`, `"isProfilePrivate":1`, 1): "private",
		strings.Replace(page, `"pageData":{`, `"pageData":{,`, 1):                "couldn't read",
	}
	for in, want := range cases {
		if _, err := ParseTeacherPage([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v; want one about %q", err, want)
		}
	}
	empty := `<script>SS.serverBootstrap = {"pageData":{"sections":[]}};</script>`
	got, err := ParseTeacherPage([]byte(empty))
	if err != nil || got.Classes == nil || len(got.Classes) != 0 {
		t.Errorf("no classes: %+v, %v; want an empty list", got, err)
	}
}

func TestFetchTeacher(t *testing.T) {
	var gotPath, gotAccept string
	rs, tr := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAccept = r.URL.EscapedPath(), r.Header.Get("Accept")
		switch r.URL.Path {
		case "/en/user/adateacher":
			w.Write(readProfile(t))
		case "/en/user/broken":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	})
	c := NewClient("session=secret", WithTransport(tr))

	got, err := c.FetchTeacher(context.Background(), "adateacher")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Ada Teacher" || len(got.Classes) != 3 {
		t.Errorf("got %+v", got)
	}
	if !strings.HasPrefix(gotAccept, "text/html") {
		t.Errorf("Accept = %q", gotAccept)
	}
	if cookie, _ := rs.cookieFor("www.skillshare.com"); cookie != "session=secret" {
		t.Errorf("cookie = %q; want the session sent to skillshare.com", cookie)
	}

	if _, err := c.FetchTeacher(context.Background(), "nobody"); err == nil || !strings.Contains(err.Error(), "no teacher called") {
		t.Errorf("missing teacher: %v", err)
	}
	if _, err := c.FetchTeacher(context.Background(), "broken"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("server error: %v", err)
	}
	// A name with a slash in it can't reach another page.
	c.FetchTeacher(context.Background(), "a/../../classes")
	if gotPath != "/en/user/a%2F..%2F..%2Fclasses" {
		t.Errorf("path = %q", gotPath)
	}
}
