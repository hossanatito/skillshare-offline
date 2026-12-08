package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSignInWarning(t *testing.T) {
	ends := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "cookies.txt")
	line := strings.Join([]string{".skillshare.com", "TRUE", "/", "TRUE", strconv.FormatInt(ends.Unix(), 10), "remember_me", "v"}, "\t")
	if err := os.WriteFile(path, []byte("# Netscape HTTP Cookie File\n"+line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		now  time.Time
		want string
	}{
		{ends.Add(-30 * 24 * time.Hour), ""},
		{ends.Add(-36 * time.Hour), "runs out in 2 days"},
		{ends.Add(-time.Hour), "runs out within a day"},
		{ends.Add(time.Hour), "ran out on"},
	}
	for _, c := range cases {
		got := SignInWarning(path, c.now)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("at %s: %q, want it to say %q", c.now, got, c.want)
		}
		if got != "" && !strings.Contains(got, "cookies.txt") {
			t.Errorf("%q doesn't name the file", got)
		}
	}
	if got := SignInWarning(filepath.Join(t.TempDir(), "none.txt"), ends); got != "" {
		t.Errorf("a missing file gave %q", got)
	}
}
