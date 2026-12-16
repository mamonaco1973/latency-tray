//go:build !windows

package graphwin

import "io"

// Supported reports whether the WebView2 window exists on this OS.
const Supported = false

// Run is the child entry point; outside Windows it always falls back.
func Run(id, dataDir string, stdin io.Reader, logf func(string, ...any)) int {
	return ExitFallback
}

// Focus does nothing outside Windows.
func Focus(string) bool { return false }
