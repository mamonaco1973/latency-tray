// Package winutil holds the few OS calls the app needs: a single-instance
// mutex, the per-user start-at-login entry, opening a URL or folder, and a
// message box. Everything is per-user; nothing needs admin rights.
package winutil

import (
	"crypto/sha256"
	"encoding/hex"
)

// AppName is used for folders, the mutex and the Run value.
const AppName = "latency-tray"

// ID is a short stable id for a URL, used so each monitored URL gets its
// own mutex and its own start-at-login entry.
func ID(url string) string {
	h := sha256.Sum256([]byte(url))
	return hex.EncodeToString(h[:6])
}
