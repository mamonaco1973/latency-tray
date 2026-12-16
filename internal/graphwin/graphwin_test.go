package graphwin

import (
	"bufio"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mamonaco1973/latency-tray/internal/applog"
)

func TestReadPageURL(t *testing.T) {
	ok := "http://127.0.0.1:5555/abc/"
	if got, err := readPageURL(bufio.NewReader(strings.NewReader(ok + "\n"))); err != nil || got != ok {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"https://evil.example/\n", "http://127.0.0.1.evil.example/\n", "file:///c:/\n", "no newline"} {
		if _, err := readPageURL(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBrowserModeAndFallback(t *testing.T) {
	var mu sync.Mutex
	var opened []string
	l := &Launcher{
		ID: "x", PageURL: "http://127.0.0.1:1/t/",
		Open: func(s string) error { mu.Lock(); opened = append(opened, s); mu.Unlock(); return nil },
		Log:  applog.New(filepath.Join(t.TempDir(), "l.log"), 0),
	}
	l.Browser = true
	l.Show()
	if len(opened) != 1 {
		t.Fatal("browser mode should open the browser")
	}
	// Window mode on a platform (or exe) that cannot start the child falls back.
	l.Browser = false
	l.exe = func() (string, error) { return filepath.Join(t.TempDir(), "missing.exe"), nil }
	l.Show()
	if len(opened) != 2 || !l.fallback {
		t.Fatalf("expected browser fallback, opened=%v", opened)
	}
}
