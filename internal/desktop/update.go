package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// ReleasesAPI is where GitHub tells which release of the app is the latest.
const ReleasesAPI = "https://api.github.com/repos/hossanatito/skillshare-offline/releases/latest"

// Release is a newer version of the app.
type Release struct {
	// Version is the release's tag, like "v0.2.0".
	Version string `json:"version"`
	// URL is the release's page, where its files are.
	URL string `json:"url"`
}

// CheckUpdate returns the latest release when it is newer than current, and
// nil otherwise. A development build ("dev") doesn't ask. An error means
// GitHub couldn't be reached or didn't make sense; the app shows nothing
// then.
func CheckUpdate(ctx context.Context, client *http.Client, apiURL, current string) (*Release, error) {
	latest, ok := parseVersion(current)
	if !ok {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	// GitHub answers requests without a User-Agent with 403.
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "skillshare-offline/"+current)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var body struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("GitHub's answer made no sense: %w", err)
	}
	offer, ok := parseVersion(body.TagName)
	if !ok || !newer(offer, latest) {
		return nil, nil
	}
	if !strings.HasPrefix(body.HTMLURL, "https://") {
		return nil, fmt.Errorf("the release page is not an https address: %q", body.HTMLURL)
	}
	return &Release{Version: body.TagName, URL: body.HTMLURL}, nil
}

// parseVersion reads a tag like "v1.2.3". What follows a dash, as in the
// "v1.2.3-4-g1a2b3c" that git describe makes between releases, is ignored.
// The second result is false for anything that isn't a version.
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	for i, part := range strings.Split(s, ".") {
		if i > 2 {
			return v, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, s != ""
}

// newer says whether a comes after b.
func newer(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
