package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeGitHub answers like GitHub's API for the latest release.
func fakeGitHub(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("GitHub wants a User-Agent")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCheckUpdateFindsANewerRelease(t *testing.T) {
	server := fakeGitHub(t, http.StatusOK, `{
		"tag_name": "v0.3.0",
		"html_url": "https://github.com/hossanatito/skillshare-offline/releases/tag/v0.3.0",
		"body": "## What changed\n- Lessons can be skipped",
		"prerelease": false
	}`)

	got, err := CheckUpdate(context.Background(), server.Client(), server.URL, "v0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	want := &Release{Version: "v0.3.0", URL: "https://github.com/hossanatito/skillshare-offline/releases/tag/v0.3.0"}
	if got == nil || *got != *want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCheckUpdateIsQuietWithoutSomethingNewer(t *testing.T) {
	const release = `{"tag_name": "v0.2.1", "html_url": "https://github.com/hossanatito/skillshare-offline/releases/tag/v0.2.1"}`
	for name, current := range map[string]string{
		"the same":         "v0.2.1",
		"no v":             "0.2.1",
		"a build between":  "v0.2.1-4-g1a2b3c",
		"the next release": "v0.3.0",
		"not a version":    "403d925",
	} {
		server := fakeGitHub(t, http.StatusOK, release)
		got, err := CheckUpdate(context.Background(), server.Client(), server.URL, current)
		if err != nil || got != nil {
			t.Errorf("%s: got %+v, %v; want nothing", name, got, err)
		}
	}

	// Nor is a release that isn't named like a version.
	server := fakeGitHub(t, http.StatusOK, `{"tag_name": "latest", "html_url": "https://github.com/"}`)
	got, err := CheckUpdate(context.Background(), server.Client(), server.URL, "v0.2.1")
	if err != nil || got != nil {
		t.Errorf("for a tag that is not a version: got %+v, %v; want nothing", got, err)
	}
}

func TestCheckUpdateSkipsDevelopmentBuilds(t *testing.T) {
	asked := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked = true
	}))
	defer server.Close()

	got, err := CheckUpdate(context.Background(), server.Client(), server.URL, "dev")
	if err != nil || got != nil {
		t.Errorf("got %+v, %v; want nothing", got, err)
	}
	if asked {
		t.Error("a development build asked GitHub anyway")
	}
}

func TestCheckUpdateKeepsProblemsToItselfAsErrors(t *testing.T) {
	const fine = `{"tag_name": "v9.0.0", "html_url": "https://github.com/hossanatito/skillshare-offline/releases/tag/v9.0.0"}`
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"rate limited":     {http.StatusForbidden, `{"message": "API rate limit exceeded"}`},
		"not json":         {http.StatusOK, `<html>Something else</html>`},
		"an unsafe link":   {http.StatusOK, `{"tag_name": "v9.0.0", "html_url": "file:///C:/Windows/system32/cmd.exe"}`},
		"not https at all": {http.StatusOK, `{"tag_name": "v9.0.0", "html_url": "http://example.com/upgrade.exe"}`},
	} {
		server := fakeGitHub(t, tc.status, tc.body)
		got, err := CheckUpdate(context.Background(), server.Client(), server.URL, "v0.2.1")
		if err == nil || got != nil {
			t.Errorf("%s: got %+v, %v; want an error and nothing to show", name, got, err)
		}
	}
}

func TestCheckUpdateGivesUpWhenGitHubDoesNotAnswer(t *testing.T) {
	answering := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-answering
	}))
	// Let the handler return before Close waits for it.
	t.Cleanup(func() { close(answering); server.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err := CheckUpdate(ctx, server.Client(), server.URL, "v0.2.1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want %v", err, context.DeadlineExceeded)
	}
}

func TestParseVersion(t *testing.T) {
	for in, want := range map[string][3]int{
		"v1.2.3":           {1, 2, 3},
		"1.2.3":            {1, 2, 3},
		" V0.10.0 ":        {0, 10, 0},
		"v1.2.3-4-g1a2b3c": {1, 2, 3},
		"v1.2":             {1, 2, 0},
	} {
		if got, ok := parseVersion(in); !ok || got != want {
			t.Errorf("parseVersion(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "v", "dev", "403d925", "v1.2.x", "v1.2.3.4", "v1..2", "v-1.2.3"} {
		if got, ok := parseVersion(in); ok {
			t.Errorf("parseVersion(%q) = %v, which should not pass as a version", in, got)
		}
	}
}
