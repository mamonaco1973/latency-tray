// Package applog is a tiny size-rotated log file. It records probe results
// and app events only. Each line is opened, appended and closed, so no handle
// stays open and rotation works on Windows.
package applog

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// Logger appends timestamped lines to Path and keeps one rotated file
// (Path + ".1") once Path grows past MaxBytes.
type Logger struct {
	Path     string
	MaxBytes int64
	mu       sync.Mutex
}

// New returns a Logger. maxBytes <= 0 means 1 MiB.
func New(path string, maxBytes int64) *Logger {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	return &Logger{Path: path, MaxBytes: maxBytes}
}

// Printf writes one line. Errors are ignored: logging must never stop probing.
func (l *Logger) Printf(format string, args ...any) {
	if l == nil {
		return
	}
	line := time.Now().UTC().Format("2006-01-02T15:04:05.000Z") + " " + fmt.Sprintf(format, args...) + "\n"
	l.mu.Lock()
	defer l.mu.Unlock()
	if fi, err := os.Stat(l.Path); err == nil && fi.Size()+int64(len(line)) > l.MaxBytes {
		_ = os.Remove(l.Path + ".1")
		_ = os.Rename(l.Path, l.Path+".1")
	}
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}
