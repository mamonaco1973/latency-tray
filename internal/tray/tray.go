// Package tray shows the status icon, tooltip and menu.
package tray

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"fyne.io/systray"

	"github.com/mamonaco1973/latency-tray/internal/applog"
	"github.com/mamonaco1973/latency-tray/internal/monitor"
	"github.com/mamonaco1973/latency-tray/internal/stats"
)

// Autostart turns start-at-login on and off.
type Autostart interface {
	Enabled() bool
	SetEnabled(on bool) error
}

// App wires the monitor to the tray.
type App struct {
	Host      string
	PageURL   string
	DataDir   string
	Monitor   *monitor.Monitor
	Autostart Autostart
	Open      func(target string) error // opens a URL or folder with the shell
	Alert     func(title, msg string)
	Log       *applog.Logger

	icons map[stats.Status][]byte
	mu    sync.Mutex
	ready bool
	last  *monitor.Snapshot
	shown stats.Status
	pause *systray.MenuItem
}

// Run shows the tray icon and blocks until Quit. It must be called from
// main (the tray owns the main OS thread).
func (a *App) Run() {
	a.icons = Icons()
	a.Monitor.OnUpdate = a.update
	ctx, cancel := context.WithCancel(context.Background())
	systray.Run(func() { a.onReady(ctx) }, cancel)
}

func (a *App) onReady(ctx context.Context) {
	systray.SetIcon(a.icons[stats.Grey])
	systray.SetTitle("latency-tray")
	systray.SetTooltip("latency-tray: " + a.Host + "\nstarting…")

	head := systray.AddMenuItem(a.Host, "Monitored URL host")
	head.Disable()
	systray.AddSeparator()
	show := systray.AddMenuItem("Show graph", "Open the graph in your browser")
	a.pause = systray.AddMenuItem("Pause", "Stop probing until resumed")
	now := systray.AddMenuItem("Probe now", "Run a probe immediately")
	folder := systray.AddMenuItem("Open data folder", "History and log files")
	login := systray.AddMenuItemCheckbox("Start at login", "Run for this user at sign-in", a.Autostart.Enabled())
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "Exit latency-tray")

	a.mu.Lock()
	a.ready = true
	last := a.last
	a.mu.Unlock()
	if last != nil {
		a.update(*last)
	}

	go func() {
		for {
			select {
			case <-show.ClickedCh:
				if err := a.Open(a.PageURL); err != nil {
					a.Log.Printf("open graph: %v", err)
				}
			case <-a.pause.ClickedCh:
				a.Monitor.SetPaused(!a.Monitor.Paused())
			case <-now.ClickedCh:
				a.Monitor.ProbeNow()
			case <-folder.ClickedCh:
				if err := a.Open(a.DataDir); err != nil {
					a.Log.Printf("open data folder: %v", err)
				}
			case <-login.ClickedCh:
				on := !login.Checked()
				if err := a.Autostart.SetEnabled(on); err != nil {
					a.Log.Printf("start at login: %v", err)
					a.Alert("latency-tray", "Could not change Start at login: "+err.Error())
					continue
				}
				if on {
					login.Check()
				} else {
					login.Uncheck()
				}
				a.Log.Printf("start at login = %v", on)
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
	go a.Monitor.Run(ctx)
}

func (a *App) update(s monitor.Snapshot) {
	a.mu.Lock()
	a.last = &s
	ready := a.ready
	changed := s.Status != a.shown
	a.shown = s.Status
	a.mu.Unlock()
	if !ready {
		return
	}
	if changed {
		a.Log.Printf("status %s", s.Status)
	}
	systray.SetIcon(a.icons[s.Status])
	systray.SetTooltip(Tooltip(a.Host, s))
	if s.Paused {
		a.pause.SetTitle("Resume")
	} else {
		a.pause.SetTitle("Pause")
	}
}

// Tooltip is the hover text. Windows shows at most 127 characters.
func Tooltip(host string, s monitor.Snapshot) string {
	var b strings.Builder
	b.WriteString(host)
	switch {
	case s.Paused:
		b.WriteString("\nPaused")
	case s.Last == nil:
		b.WriteString("\nWaiting for first probe")
	case s.Last.Up:
		fmt.Fprintf(&b, "\nLast: %.0f ms", s.Last.TotalMs)
	default:
		fmt.Fprintf(&b, "\nLast: failed (%s)", s.Last.ErrClass)
	}
	if s.CountHour > 0 {
		fmt.Fprintf(&b, "\nUptime 1h: %.1f%%", s.UptimeHour)
	}
	out := b.String()
	if len(out) > 127 {
		out = out[:127]
	}
	return out
}
