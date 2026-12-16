// Package monitor runs the probe loop: probe, store, log, and tell the tray.
package monitor

import (
	"context"
	"sync"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/applog"
	"github.com/mamonaco1973/latency-tray/internal/history"
	"github.com/mamonaco1973/latency-tray/internal/probe"
	"github.com/mamonaco1973/latency-tray/internal/stats"
)

// window is how much history the monitor keeps in memory for the tray.
const window = time.Hour

// Prober is the part of probe.Prober the monitor needs.
type Prober interface {
	Probe(ctx context.Context) probe.Result
}

// Snapshot is what the tray shows.
type Snapshot struct {
	Status     stats.Status
	Paused     bool
	Last       *probe.Result // nil before the first probe
	UptimeHour float64       // % of probes up in the last hour
	CountHour  int
}

// Monitor owns the probe loop.
type Monitor struct {
	URL           string
	Interval      time.Duration
	RetentionDays int
	Thresholds    stats.Thresholds
	Prober        Prober
	Store         *history.Store
	Log           *applog.Logger
	OnUpdate      func(Snapshot) // called from the loop goroutine
	Now           func() time.Time

	mu       sync.Mutex
	recent   []probe.Result
	paused   bool
	kick     chan struct{}
	prunedOn string
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Run probes until ctx ends. The first probe runs immediately.
func (m *Monitor) Run(ctx context.Context) {
	m.mu.Lock()
	if m.kick == nil {
		m.kick = make(chan struct{}, 1)
	}
	m.mu.Unlock()

	now := m.now()
	if rs, err := m.Store.Read(m.URL, now.Add(-window), now.Add(time.Minute)); err == nil {
		m.mu.Lock()
		m.recent = rs
		m.mu.Unlock()
	} else {
		m.Log.Printf("history read error: %v", err)
	}
	m.prune(now)
	m.notify()

	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
		if m.Paused() {
			continue // Resume kicks the loop
		}
		m.ProbeOnce(ctx)
		t.Reset(m.Interval)
	}
}

// ProbeOnce runs one probe and records it.
func (m *Monitor) ProbeOnce(ctx context.Context) probe.Result {
	r := m.Prober.Probe(ctx)
	if ctx.Err() != nil {
		return r // shutting down; don't record a cancelled probe
	}
	if err := m.Store.Append(r); err != nil {
		m.Log.Printf("history write error: %v", err)
	}
	if r.Up {
		m.Log.Printf("probe up status=%d total=%.0fms dns=%.0f tcp=%.0f tls=%.0f ttfb=%.0f ip=%s proxy=%s",
			r.Status, r.TotalMs, r.DNSMs, r.ConnectMs, r.TLSMs, r.TTFBMs, r.RemoteIP, r.Proxy)
	} else {
		m.Log.Printf("probe down class=%s status=%d total=%.0fms proxy=%s err=%q",
			r.ErrClass, r.Status, r.TotalMs, r.Proxy, r.ErrMsg)
	}

	now := m.now()
	m.mu.Lock()
	m.recent = append(m.recent, r)
	cut := 0
	for cut < len(m.recent) && now.Sub(m.recent[cut].Time) > window {
		cut++
	}
	m.recent = append([]probe.Result(nil), m.recent[cut:]...)
	m.mu.Unlock()

	m.prune(now)
	m.notify()
	return r
}

// prune removes old history once per UTC day.
func (m *Monitor) prune(now time.Time) {
	day := now.UTC().Format("2006-01-02")
	if m.prunedOn == day {
		return
	}
	m.prunedOn = day
	removed, err := m.Store.Prune(now, m.RetentionDays)
	if err != nil {
		m.Log.Printf("retention error: %v", err)
	}
	for _, f := range removed {
		m.Log.Printf("retention: deleted %s", f)
	}
}

// ProbeNow asks the loop to probe immediately.
func (m *Monitor) ProbeNow() {
	m.mu.Lock()
	k := m.kick
	m.mu.Unlock()
	if k == nil {
		return
	}
	select {
	case k <- struct{}{}:
	default:
	}
}

// SetPaused pauses or resumes probing. Resuming probes immediately.
func (m *Monitor) SetPaused(p bool) {
	m.mu.Lock()
	changed := m.paused != p
	m.paused = p
	m.mu.Unlock()
	if !changed {
		return
	}
	if p {
		m.Log.Printf("paused")
	} else {
		m.Log.Printf("resumed")
		m.ProbeNow()
	}
	m.notify()
}

// Paused reports whether probing is paused.
func (m *Monitor) Paused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused
}

// Snapshot returns the current tray state.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{
		Status: stats.Evaluate(m.recent, m.now(), m.Thresholds, m.paused),
		Paused: m.paused,
	}
	if n := len(m.recent); n > 0 {
		last := m.recent[n-1]
		s.Last = &last
		sum := stats.Summarize(m.recent)
		s.UptimeHour, s.CountHour = sum.UptimePct, sum.Count
	}
	return s
}

func (m *Monitor) notify() {
	if m.OnUpdate != nil {
		m.OnUpdate(m.Snapshot())
	}
}
