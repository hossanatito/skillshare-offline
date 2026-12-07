//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

// minimizedFlag starts the app with its window hidden in the tray. Windows
// passes it when it starts the app at sign-in.
const minimizedFlag = "--minimized"

// runKey is where Windows looks for what to start when the user signs in,
// and runValue the app's entry there.
const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Skillshare Offline"
)

// setStartWithWindows adds the app to what Windows starts at sign-in, or
// takes it off. Adding it again writes the program's path as it is now, so
// an app that was moved is found at its new place.
func setStartWithWindows(on bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("opening the list of programs Windows starts: %w", err)
	}
	defer key.Close()
	if !on {
		if err := key.DeleteValue(runValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("taking the app off the list of programs Windows starts: %w", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := key.SetStringValue(runValue, startCommand(exe)); err != nil {
		return fmt.Errorf("adding the app to the list of programs Windows starts: %w", err)
	}
	return nil
}

// startCommand is the command Windows runs at sign-in.
func startCommand(exe string) string {
	return `"` + exe + `" ` + minimizedFlag
}
