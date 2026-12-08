package skillshare

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func cookieLine(domain, name string, expires int64) string {
	return strings.Join([]string{domain, "TRUE", "/", "TRUE", strconv.FormatInt(expires, 10), name, "v"}, "\t")
}

func TestReadSignInExpiry(t *testing.T) {
	session := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC).Unix()
	analytics := time.Date(2028, 6, 1, 0, 0, 0, 0, time.UTC).Unix()
	short := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()
	file := strings.Join([]string{
		"# Netscape HTTP Cookie File",
		cookieLine(".skillshare.com", "_ga", analytics),     // analytics: says nothing
		cookieLine(".skillshare.com", "__cf_bm", analytics), // bot check
		cookieLine(".example.com", "remember", analytics),   // not Skillshare's
		cookieLine(".skillshare.com", "PHPSESSID", 0),       // until the browser closes
		"#HttpOnly_" + cookieLine("www.skillshare.com", "remember_me", session),
		cookieLine(".skillshare.com", "csrf", short),
	}, "\n")
	e := ReadSignInExpiry(file)
	if !e.Known || !e.Expires.Equal(time.Unix(session, 0)) {
		t.Fatalf("ReadSignInExpiry = %+v, want %v", e, time.Unix(session, 0))
	}
	before := time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC)
	if e.Expired(before) || !e.ExpiresWithin(before, 5*24*time.Hour) || e.ExpiresWithin(before, 24*time.Hour) {
		t.Errorf("two days before: expired %v, within 5 days %v, within a day %v",
			e.Expired(before), e.ExpiresWithin(before, 5*24*time.Hour), e.ExpiresWithin(before, 24*time.Hour))
	}
	after := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	if !e.Expired(after) || e.ExpiresWithin(after, 5*24*time.Hour) {
		t.Errorf("after: expired %v, within %v", e.Expired(after), e.ExpiresWithin(after, 5*24*time.Hour))
	}

	for name, content := range map[string]string{
		"raw header":      "PHPSESSID=abc; remember_me=def",
		"session cookies": "# Netscape HTTP Cookie File\n" + cookieLine(".skillshare.com", "PHPSESSID", 0),
		"analytics only":  cookieLine(".skillshare.com", "_ga", analytics),
		"empty":           "",
	} {
		if e := ReadSignInExpiry(content); e.Known || e.Expired(after) {
			t.Errorf("%s: %+v, want nothing known", name, e)
		}
	}
}

func TestCheckSignIn(t *testing.T) {
	class := `{"id":1,"title":"Watercolor","_embedded":{"teacher":{"full_name":"A Teacher"},
		"sessions":{"_embedded":{"sessions":[
			{"title":"First","rank":1,"_links":{"stream":{"href":"/sessions/1/stream"}}},
			{"title":"Last","rank":2,"_links":{"stream":{"href":"/sessions/2/stream"}}}]}}}}`
	var asked []string
	answer := map[string]func(w http.ResponseWriter){}
	_, tr := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path == "/classes/1" {
			w.Write([]byte(class))
			return
		}
		if do, ok := answer[r.URL.Path]; ok {
			do(w)
			return
		}
		http.NotFound(w, r)
	})
	c := NewClient("session=secret", WithTransport(tr))
	cases := []struct {
		name string
		do   func(w http.ResponseWriter)
		want error
	}{
		{"accepted", func(w http.ResponseWriter) {
			w.Write([]byte(`{"url":"https://videodelivery.net/` + uidA + `/manifest/video.m3u8"}`))
		}, nil},
		{"refused", func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }, ErrNotSignedIn},
		{"no video in the answer", func(w http.ResponseWriter) { w.Write([]byte(`{"error":"subscribe"}`)) }, ErrNotSignedIn},
	}
	for _, tc := range cases {
		asked = nil
		answer["/sessions/2/stream"] = tc.do
		err := c.CheckSignIn(context.Background(), 1)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
		if len(asked) != 2 || asked[1] != "/sessions/2/stream" {
			t.Errorf("%s: asked for %v, want the class then the last lesson", tc.name, asked)
		}
	}
	answer["/sessions/2/stream"] = func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }
	if err := c.CheckSignIn(context.Background(), 1); err == nil || errors.Is(err, ErrNotSignedIn) {
		t.Errorf("a broken answer gave %v, want an error that doesn't blame the sign-in", err)
	}
}
