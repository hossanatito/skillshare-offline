package cloudflare

import (
	"strings"
	"testing"
)

func TestWithoutPanic(t *testing.T) {
	got, err := withoutPanic(func() (int, error) { return 7, nil })
	if got != 7 || err != nil {
		t.Errorf("no panic: %d, %v", got, err)
	}
	got, err = withoutPanic(func() (int, error) {
		panic("tls: initPskExt failed: session resumption is enabled")
	})
	if got != 0 || err == nil || !strings.Contains(err.Error(), "initPskExt") {
		t.Errorf("a panic: %d, %v; want an error that says what it was", got, err)
	}
}
