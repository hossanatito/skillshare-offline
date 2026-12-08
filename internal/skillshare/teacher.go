package skillshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Profile is a teacher's profile, with the classes it shows.
type Profile struct {
	Name     string         `json:"name"`
	Username string         `json:"username"`
	URL      string         `json:"url"`
	Classes  []ProfileClass `json:"classes"`
}

// ProfileClass is one class on a teacher's profile.
type ProfileClass struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	// URL is the class's address, without the tracking part.
	URL   string `json:"url"`
	Image string `json:"image,omitempty"`
	// Duration is as the site writes it, such as "1h 42m".
	Duration string `json:"duration,omitempty"`
	Seconds  int    `json:"seconds,omitempty"`
	Students string `json:"students,omitempty"`
	// Section is the heading the teacher put the class under.
	Section string `json:"section,omitempty"`
}

// teacherURLRe matches a teacher's profile address and captures the name
// in it: skillshare.com/en/user/<name>, with or without the language part.
var teacherURLRe = regexp.MustCompile(`(?i)skillshare\.com/(?:[a-z]{2}(?:-[a-z]{2})?/)?user/([A-Za-z0-9_.-]+)`)

// ErrNotTeacherURL is returned for an address that is no teacher's profile.
var ErrNotTeacherURL = errors.New("not the address of a teacher's profile")

// ParseTeacherURL returns the name in a teacher's profile address.
func ParseTeacherURL(address string) (string, error) {
	m := teacherURLRe.FindStringSubmatch(address)
	if m == nil {
		return "", ErrNotTeacherURL
	}
	return m[1], nil
}

// maxProfilePage is the most of a profile page that is read. The pages are
// around a megabyte.
const maxProfilePage = 16 << 20

// ErrBlocked is returned when Skillshare's bot protection (Cloudflare) turns
// the app away from the website. The API the downloads use is not behind it.
var ErrBlocked = errors.New("Skillshare's bot protection turned the app away from the website")

// FetchTeacher reads the profile page of the teacher whose name is given and
// lists the classes on it.
//
// The website is behind Cloudflare, unlike the API. A profile is public, so
// it is asked for without the sign-in first: cookies.txt holds the
// cf_clearance cookie of the browser it was exported from, and Cloudflare
// refuses that cookie from any other program. Only when that is refused is
// the sign-in tried as well.
func (c *Client) FetchTeacher(ctx context.Context, username string) (*Profile, error) {
	page := "https://www.skillshare.com/en/user/" + url.PathEscape(username)
	body, status, err := c.getPage(ctx, page, false)
	if err == nil && status == http.StatusForbidden && c.cookies != "" {
		body, status, err = c.getPage(ctx, page, true)
	}
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("Skillshare has no teacher called %q", username)
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrBlocked, status)
	default:
		return nil, fmt.Errorf("HTTP %d reading the teacher's profile", status)
	}
	teacher, err := ParseTeacherPage(body)
	if err != nil {
		if isChallenge(body) {
			return nil, ErrBlocked
		}
		return nil, err
	}
	if teacher.Username == "" {
		teacher.Username = username
	}
	if teacher.URL == "" {
		teacher.URL = page
	}
	return teacher, nil
}

// getPage asks for a page of the website the way a browser opening it
// does, with the sign-in or without, and returns what came back.
func (c *Client) getPage(ctx context.Context, page string, signedIn bool) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return nil, 0, err
	}
	h := req.Header
	h.Set("User-Agent", webUserAgent)
	h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	h.Set("Accept-Language", "en-US,en;q=0.9")
	h.Set("Upgrade-Insecure-Requests", "1")
	h.Set("Sec-Fetch-Dest", "document")
	h.Set("Sec-Fetch-Mode", "navigate")
	h.Set("Sec-Fetch-Site", "none")
	h.Set("Sec-Fetch-User", "?1")
	if signedIn {
		SetCookieIfSafe(req, c.cookies)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProfilePage))
	if err != nil {
		return nil, 0, err
	}
	return body, resp.StatusCode, nil
}

// isChallenge reports whether a page is Cloudflare's "checking your
// browser" page rather than the one asked for.
func isChallenge(page []byte) bool {
	return bytes.Contains(page, []byte("challenge-platform")) || bytes.Contains(page, []byte("cf-chl"))
}

// bootstrapMark is where the page's data starts: the site writes it into a
// script as SS.serverBootstrap = {...};
var bootstrapMark = regexp.MustCompile(`SS\.serverBootstrap\s*=\s*`)

// profilePage is the part of the page's data that is used.
type profilePage struct {
	PageData struct {
		BaseURL          string          `json:"baseUrl"`
		IsProfilePrivate json.RawMessage `json:"isProfilePrivate"`
		Sidebar          struct {
			FullName string `json:"fullName"`
		} `json:"sidebar"`
		Sections []struct {
			Type     string `json:"type"`
			Title    string `json:"title"`
			Entities []struct {
				Content json.RawMessage `json:"content"`
			} `json:"entities"`
		} `json:"sections"`
	} `json:"pageData"`
}

// pageClass is a class as the profile page describes it.
type pageClass struct {
	Title                 string          `json:"title"`
	URL                   string          `json:"url"`
	Image                 string          `json:"image"`
	TotalSessionsDuration string          `json:"totalSessionsDuration"`
	TotalSecondsDuration  int             `json:"totalSecondsDuration"`
	NumStudents           json.RawMessage `json:"numStudents"`
	IsPublished           *bool           `json:"isPublished"`
}

// ParseTeacherPage lists the classes on a teacher's profile page, each once,
// in the order the page shows them.
func ParseTeacherPage(html []byte) (*Profile, error) {
	loc := bootstrapMark.FindIndex(html)
	if loc == nil {
		return nil, errors.New("the page has no list of classes; Skillshare may have changed it")
	}
	var page profilePage
	dec := json.NewDecoder(bytes.NewReader(html[loc[1]:]))
	if err := dec.Decode(&page); err != nil {
		return nil, fmt.Errorf("couldn't read the page's list of classes: %w", err)
	}
	data := page.PageData
	if private := strings.Trim(string(data.IsProfilePrivate), `"`); private == "1" || private == "true" {
		return nil, errors.New("this teacher's profile is private")
	}

	teacher := &Profile{Name: data.Sidebar.FullName, URL: data.BaseURL, Classes: []ProfileClass{}}
	if name, err := ParseTeacherURL(data.BaseURL); err == nil {
		teacher.Username = name
	}
	seen := map[int]bool{}
	for _, section := range data.Sections {
		if section.Type != "classes" {
			continue
		}
		for _, entity := range section.Entities {
			var pc pageClass
			if json.Unmarshal(entity.Content, &pc) != nil {
				continue
			}
			if pc.IsPublished != nil && !*pc.IsPublished {
				continue
			}
			address := strings.SplitN(pc.URL, "?", 2)[0]
			id, err := ParseCourseURL(address)
			if err != nil {
				// Without an address there's nothing to add.
				continue
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			teacher.Classes = append(teacher.Classes, ProfileClass{
				ID:       id,
				Title:    pc.Title,
				URL:      address,
				Image:    pc.Image,
				Duration: pc.TotalSessionsDuration,
				Seconds:  pc.TotalSecondsDuration,
				Students: plainText(pc.NumStudents),
				Section:  section.Title,
			})
		}
	}
	return teacher, nil
}

// plainText is a JSON string or number as text: "11,287" or 42.
func plainText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}
