//go:build !windows

package cloudflare

import "os/exec"

// hideWindow is nothing here: no program gets a window of its own.
func hideWindow(*exec.Cmd) {}
