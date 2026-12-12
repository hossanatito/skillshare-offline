//go:build !windows && !linux && !darwin

package license

import "errors"

func machineID() (string, error) { return "", errors.New("no machine id on this system") }
