package skillshare

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SignInExpiry is when the sign-in a cookies file carries runs out, as far
// as the file can say.
type SignInExpiry struct {
	// Known says the file gives expiry dates for the cookies that may sign
	// in. A raw Cookie header, or a file of session cookies only, gives none.
	Known bool
	// Expires is the latest of those dates: the sign-in lasts no longer.
	Expires time.Time
}

// Expired reports whether the sign-in has run out at now.
func (e SignInExpiry) Expired(now time.Time) bool {
	return e.Known && !e.Expires.After(now)
}

// ExpiresWithin reports whether the sign-in runs out within d of now, and
// hasn't yet.
func (e SignInExpiry) ExpiresWithin(now time.Time, d time.Duration) bool {
	return e.Known && e.Expires.After(now) && !e.Expires.After(now.Add(d))
}

// notSignIn are the starts of names of cookies that never sign anyone in:
// analytics, consent and bot checks. They often outlive or die before the
// sign-in, so their dates say nothing about it.
var notSignIn = []string{
	"_ga", "_gid", "_gat", "_gcl", "_fbp", "_fbc", "_uet", "_hj", "_pin", "_tt", "_rdt", "_scid", "_clck", "_clsk",
	"amp_", "amplitude", "ajs_", "optimizely", "optanon", "__stripe", "intercom", "__cf", "cf_", "_dd_s", "datadog",
	"__utm", "_derived_epik", "muid", "_sp_", "osano",
}

// ReadSignInExpiry reads when the sign-in of a cookies.txt runs out. Only
// skillshare.com cookies count, and of those only the ones that may sign in
// (not analytics or consent). A cookie with no date lasts as long as the
// browser stays open, which says nothing once it is in a file, so it is
// left out.
func ReadSignInExpiry(content string) SignInExpiry {
	var e SignInExpiry
	if !isNetscapeFormat(strings.Split(content, "\n")) {
		return e
	}
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, httpOnlyPrefix) {
			line = strings.TrimPrefix(line, httpOnlyPrefix)
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 || !isSkillshareDomain(fields[0]) || !maySignIn(fields[5]) {
			continue
		}
		secs, err := strconv.ParseFloat(strings.TrimSpace(fields[4]), 64)
		if err != nil || secs <= 0 {
			continue
		}
		at := time.Unix(int64(secs), 0)
		if !e.Known || at.After(e.Expires) {
			e.Known, e.Expires = true, at
		}
	}
	return e
}

func maySignIn(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return false
	}
	for _, prefix := range notSignIn {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// ErrNotSignedIn says Skillshare didn't take the cookies as a signed-in
// member's.
var ErrNotSignedIn = errors.New("Skillshare didn't accept the sign-in: export cookies.txt again while signed in")

// CheckSignIn asks Skillshare for a video of the class, the way a download
// does, and reports whether the cookies were accepted. It asks for the last
// lesson with a video, since the first ones are often free previews that
// anyone may watch. It returns ErrNotSignedIn when Skillshare says no, and
// another error when it couldn't tell.
func (c *Client) CheckSignIn(ctx context.Context, classID int) error {
	data, err := c.FetchClassData(ctx, classID)
	if err != nil {
		if strings.Contains(err.Error(), "authentication failed") {
			return ErrNotSignedIn
		}
		return err
	}
	lessons := data.ToLessons()
	href := ""
	for i := len(lessons) - 1; i >= 0 && href == ""; i-- {
		href = lessons[i].StreamURL
	}
	if href == "" {
		return fmt.Errorf("the class has no video to ask for")
	}
	if strings.HasPrefix(href, "/") {
		href = "https://api.skillshare.com" + href
	}
	resp, err := c.get(ctx, href, "application/json", apiUserAgent, "https://www.skillshare.com/")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrNotSignedIn
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("Skillshare answered with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if _, err := extractStreamURL(body); err != nil {
		// An answer without the video is what a visitor without a
		// membership gets.
		return ErrNotSignedIn
	}
	return nil
}
