package tray

import (
	"strings"
	"testing"

	"github.com/mamonaco1973/latency-tray/internal/monitor"
	"github.com/mamonaco1973/latency-tray/internal/probe"
)

func TestTooltip(t *testing.T) {
	up := &probe.Result{Up: true, TotalMs: 123.4}
	down := &probe.Result{ErrClass: probe.ClassProxyAuth}
	cases := []struct {
		s    monitor.Snapshot
		want []string
	}{
		{monitor.Snapshot{}, []string{"app.example.com", "Waiting"}},
		{monitor.Snapshot{Last: up, UptimeHour: 99.5, CountHour: 120}, []string{"Last: 123 ms", "Uptime 1h: 99.5%"}},
		{monitor.Snapshot{Last: down, UptimeHour: 50, CountHour: 2}, []string{"failed (proxy-auth-407)"}},
		{monitor.Snapshot{Paused: true, Last: up, CountHour: 1, UptimeHour: 100}, []string{"Paused"}},
	}
	for _, c := range cases {
		got := Tooltip("app.example.com", c.s)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("tooltip %q missing %q", got, w)
			}
		}
	}
	if len(Tooltip(strings.Repeat("h", 300), monitor.Snapshot{})) > 127 {
		t.Error("tooltip must fit 127 chars")
	}
}
