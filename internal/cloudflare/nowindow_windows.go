//go:build windows

package cloudflare

import (
	"os/exec"
	"syscall"
)

// createNoWindow is Windows' CREATE_NO_WINDOW, the flag that runs a console
// program without a console window. Package syscall leaves it unnamed; the
// number is the one in WinBase.h.
const createNoWindow = 0x08000000

// hideWindow keeps a program from showing a window of its own. ffmpeg is a
// console program: started by the desktop app, which has no console, it is
// given one to run in, which flashes up for every lesson that is saved.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
