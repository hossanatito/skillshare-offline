package license

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// deviceID derives this computer's identity from its machine ID, hashed so
// the server never sees the ID itself. Where the machine has none to read,
// the random ID made at the first start stands in for it.
func deviceID(machine func() (string, error), install string) string {
	id, err := machine()
	id = strings.TrimSpace(strings.ToLower(id))
	if err != nil || id == "" {
		id = "install:" + install
	}
	sum := sha256.Sum256([]byte("skillshare-offline/device/v1|" + id))
	return base64.RawURLEncoding.EncodeToString(sum[:24])
}
