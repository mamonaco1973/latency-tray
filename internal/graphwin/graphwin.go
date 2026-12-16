// Package graphwin shows the graph page in its own window using the
// Microsoft Edge WebView2 runtime, and falls back to the default browser.
//
// The window runs in a child process (the same exe started with
// -graph-window). That keeps WebView2 out of the tray process: if the
// runtime is missing or fails, the tray keeps running and opens the browser
// instead. The tray passes the page URL to the child on stdin (not on the
// command line), and the child closes its window when stdin closes, so it
// never outlives the tray.
package graphwin

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/mamonaco1973/latency-tray/internal/applog"
)

// Flag starts the exe in graph-window mode: exe -graph-window <id>.
const Flag = "-graph-window"

// ExitFallback is the child's exit code when the window cannot be shown
// (no WebView2 runtime, or WebView2 failed). The tray then uses the browser.
const ExitFallback = 3

// Launcher opens the graph from the tray.
type Launcher struct {
	ID       string                    // per-URL id, names the window class
	PageURL  string                    // http://127.0.0.1:<port>/<token>/
	Browser  bool                      // true: always use the default browser
	Open     func(target string) error // opens the default browser
	Log      *applog.Logger
	exe      func() (string, error)
	mu       sync.Mutex
	stdin    io.WriteCloser
	running  bool
	fallback bool // window failed once; use the browser from now on
}

// Show focuses the open window, starts one, or opens the browser.
func (l *Launcher) Show() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Browser || l.fallback {
		l.browser()
		return
	}
	if l.running {
		Focus(l.ID)
		return
	}
	if err := l.start(); err != nil {
		l.Log.Printf("graph window: %v; opening browser", err)
		l.fallback = true
		l.browser()
	}
}

func (l *Launcher) browser() {
	if err := l.Open(l.PageURL); err != nil {
		l.Log.Printf("open graph in browser: %v", err)
	}
}

func (l *Launcher) start() error {
	if !Supported {
		return errors.New("not supported on this OS")
	}
	exeFn := l.exe
	if exeFn == nil {
		exeFn = os.Executable
	}
	exe, err := exeFn()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, Flag, l.ID)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if _, err := io.WriteString(in, l.PageURL+"\n"); err != nil {
		in.Close()
		return err
	}
	l.stdin, l.running = in, true
	go func() {
		err := cmd.Wait()
		l.mu.Lock()
		defer l.mu.Unlock()
		l.running = false
		l.stdin.Close()
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == ExitFallback {
			l.Log.Printf("graph window unavailable (WebView2); opening browser")
			l.fallback = true
			l.browser()
		} else if err != nil {
			l.Log.Printf("graph window exited: %v", err)
		}
	}()
	return nil
}

// Close closes the window, if open (the child exits when stdin closes).
func (l *Launcher) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stdin != nil {
		l.stdin.Close()
	}
}

// readPageURL reads the page URL the tray sends and checks it points at the
// local graph server, so the window can never be used for another site.
func readPageURL(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	u := strings.TrimSpace(line)
	if !strings.HasPrefix(u, "http://127.0.0.1:") {
		return "", errors.New("refusing non-loopback graph URL")
	}
	return u, nil
}
