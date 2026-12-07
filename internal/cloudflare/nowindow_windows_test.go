//go:build windows

package cloudflare

import (
	"context"
	"testing"
)

// TestMergeCommandOpensNoWindow checks that the ffmpeg run that saves a
// lesson doesn't open a console window of its own.
func TestMergeCommandOpensNoWindow(t *testing.T) {
	cmd := mergeCommand(context.Background(), "ffmpeg", "video.mp4", "audio.mp4", "lesson.mp4")
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Fatal("ffmpeg would be given a window of its own")
	}
}
