package monitor

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/history"
	"github.com/mamonaco1973/latency-tray/internal/probe"
	"github.com/mamonaco1973/latency-tray/internal/stats"
)

type fakeProber struct {
	mu   sync.Mutex
	up   bool
	n    int
	now  func() time.Time
	done chan struct{}
}

func (f *fakeProber) Probe(context.Context) probe.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	r := probe.Result{Time: f.now().UTC(), URL: "u", Up: f.up, TotalMs: 20}
	if !f.up {
		r.ErrClass = probe.ClassTimeout
	}
	if f.done != nil {
		select {
		case f.done <- struct{}{}:
		default:
		}
	}
	return r
}

func newMonitor(t *testing.T, fp *fakeProber) *Monitor {
	st, err := history.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Monitor{
		URL: "u", Interval: time.Hour, RetentionDays: 14,
		Thresholds: stats.Thresholds{WarnMs: 500, FailThreshold: 3, RecentWindow: 5 * time.Minute},
		Prober:     fp, Store: st, Now: fp.now,
	}
}

func TestStatusTransitions(t *testing.T) {
	clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fp := &fakeProber{up: true, now: func() time.Time { return clock }}
	m := newMonitor(t, fp)
	ctx := context.Background()

	m.ProbeOnce(ctx)
	if s := m.Snapshot(); s.Status != stats.Green || s.UptimeHour != 100 {
		t.Fatalf("%+v", s)
	}
	fp.up = false
	for i, want := range []stats.Status{stats.Amber, stats.Amber, stats.Red} {
		clock = clock.Add(30 * time.Second)
		m.ProbeOnce(ctx)
		if s := m.Snapshot(); s.Status != want {
			t.Fatalf("failure %d: %v, want %v", i+1, s.Status, want)
		}
	}
	m.SetPaused(true)
	if m.Snapshot().Status != stats.Grey {
		t.Fatal("paused should be grey")
	}
}

func TestHistorySurvivesRestart(t *testing.T) {
	clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fp := &fakeProber{up: true, now: func() time.Time { return clock }}
	m := newMonitor(t, fp)
	m.ProbeOnce(context.Background())

	// A new monitor on the same folder loads the last hour on Run.
	fp2 := &fakeProber{up: true, now: func() time.Time { return clock.Add(time.Minute) }, done: make(chan struct{}, 1)}
	m2 := newMonitor(t, fp2)
	m2.Store = m.Store
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m2.Run(ctx)
	<-fp2.done
	time.Sleep(20 * time.Millisecond)
	if s := m2.Snapshot(); s.CountHour != 2 {
		t.Fatalf("want 2 probes in the last hour after restart, got %d", s.CountHour)
	}
}

func TestPauseStopsProbing(t *testing.T) {
	clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fp := &fakeProber{up: true, now: func() time.Time { return clock }, done: make(chan struct{}, 1)}
	m := newMonitor(t, fp)
	m.SetPaused(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	time.Sleep(50 * time.Millisecond)
	m.ProbeNow()
	time.Sleep(50 * time.Millisecond)
	fp.mu.Lock()
	n := fp.n
	fp.mu.Unlock()
	if n != 0 {
		t.Fatalf("paused monitor probed %d times", n)
	}
	m.SetPaused(false)
	select {
	case <-fp.done:
	case <-time.After(2 * time.Second):
		t.Fatal("resume should probe immediately")
	}
}
