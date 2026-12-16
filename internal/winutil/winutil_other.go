//go:build !windows

package winutil

// Non-Windows stand-ins so the code builds and tests run elsewhere.
// v0.1 targets Windows only.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// SingleInstance is not enforced outside Windows.
func SingleInstance(string) (func(), bool, error) { return func() {}, false, nil }

// RunEntry is a no-op outside Windows.
type RunEntry struct{ Name, Command string }

// NewRunEntry returns a RunEntry that cannot be enabled.
func NewRunEntry(url string, args []string) (*RunEntry, error) {
	return &RunEntry{Name: AppName + "-" + ID(url)}, nil
}

// Enabled is always false outside Windows.
func (r *RunEntry) Enabled() bool { return false }

// SetEnabled is not supported outside Windows.
func (r *RunEntry) SetEnabled(bool) error {
	return errors.New("start at login is only supported on Windows")
}

// Open uses the desktop's opener.
func Open(target string) error {
	cmd := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmd = "open"
	}
	return exec.Command(cmd, target).Start()
}

// Alert prints to stderr.
func Alert(title, msg string) { fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg) }
