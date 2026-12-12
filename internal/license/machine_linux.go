package license

import (
	"errors"
	"os"
	"strings"
)

// machineID is the ID systemd or D-Bus gave this installation.
func machineID() (string, error) {
	for _, f := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if raw, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(raw)) != "" {
			return string(raw), nil
		}
	}
	return "", errors.New("no machine id")
}
