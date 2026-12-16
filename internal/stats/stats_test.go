package stats

import (
	"strings"
	"testing"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/probe"
)

var t0 = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func up(sec int, ms float64) probe.Result {
	return probe.Result{Time: t0.Add(time.Duration(sec) * time.Second), Up: true, TotalMs: ms, Status: 200}
}

func down(sec int, class string) probe.Result {
	return probe.Result{Time: t0.Add(time.Duration(sec) * time.Second), ErrClass: class, ErrMsg: "x", TotalMs: 10000}
}

func TestPercentile(t *testing.T) {
	v := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for p, want := range map[float64]float64{0: 1, 10: 1, 50: 5, 90: 9, 95: 10, 100: 10} {
		if got := Percentile(v, p); got != want {
			t.Errorf("p%v = %v, want %v", p, got, want)
		}
	}
	if Percentile(nil, 50) != 0 {
		t.Error("empty should be 0")
	}
	if Percentile([]float64{42}, 95) != 42 {
		t.Error("single value")
	}
}

func TestSummarize(t *testing.T) {
	var rs []probe.Result
	for i := 1; i <= 18; i++ {
		rs = append(rs, up(i*30, float64(i*10)))
	}
	rs = append(rs, down(600, probe.ClassTimeout), down(630, probe.ClassDNS))
	s := Summarize(rs)
	if s.Count != 20 || s.UpCount != 18 {
		t.Fatalf("counts: %+v", s)
	}
	if s.UptimePct != 90 {
		t.Fatalf("uptime = %v", s.UptimePct)
	}
	// latencies 10..180; failures (10000 ms) must not count.
	if s.P50Ms != 90 || s.P95Ms != 180 || s.MaxMs != 180 {
		t.Fatalf("percentiles: %+v", s)
	}
	if s.ByClass[probe.ClassTimeout] != 1 || s.ByClass[probe.ClassDNS] != 1 {
		t.Fatalf("by class: %v", s.ByClass)
	}
	if e := Summarize(nil); e.UptimePct != 0 || e.Count != 0 {
		t.Fatalf("empty: %+v", e)
	}
}

func TestEvaluate(t *testing.T) {
	th := Thresholds{WarnMs: 500, FailThreshold: 3, RecentWindow: 5 * time.Minute}
	now := t0.Add(20 * time.Minute)
	at := func(min int) int { return min * 60 }

	cases := []struct {
		name   string
		rs     []probe.Result
		paused bool
		want   Status
	}{
		{"no data", nil, false, Grey},
		{"paused", []probe.Result{up(at(19), 50)}, true, Grey},
		{"fast", []probe.Result{up(at(18), 50), up(at(19), 50)}, false, Green},
		{"slow", []probe.Result{up(at(18), 50), up(at(19), 800)}, false, Amber},
		{"exactly warn", []probe.Result{up(at(19), 500)}, false, Amber},
		{"one failure now", []probe.Result{up(at(18), 50), down(at(19), "dns")}, false, Amber},
		{"two failures", []probe.Result{down(at(18), "dns"), down(at(19), "dns")}, false, Amber},
		{"threshold failures", []probe.Result{up(at(1), 50), down(at(17), "dns"), down(at(18), "dns"), down(at(19), "dns")}, false, Red},
		{"recovered, failure 3 min ago", []probe.Result{down(at(17), "tls"), up(at(19), 50)}, false, Amber},
		{"recovered, failure 10 min ago", []probe.Result{down(at(10), "tls"), up(at(19), 50)}, false, Green},
	}
	for _, c := range cases {
		if got := Evaluate(c.rs, now, th, c.paused); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// FailThreshold 1: a single failure is red.
	if Evaluate([]probe.Result{down(at(19), "dns")}, now, Thresholds{WarnMs: 500, FailThreshold: 1}, false) != Red {
		t.Error("threshold 1")
	}
}

func TestFailuresAndText(t *testing.T) {
	rs := []probe.Result{up(0, 100), down(30, probe.ClassProxyAuth), up(60, 120), down(90, probe.ClassTimeout)}
	f := Failures(rs, 10)
	if len(f) != 2 || f[0].ErrClass != probe.ClassTimeout {
		t.Fatalf("failures newest first: %+v", f)
	}
	if len(Failures(rs, 1)) != 1 {
		t.Fatal("limit")
	}
	txt := Text("https://app.example.com/health", "1h", t0, t0.Add(time.Hour), rs, true)
	for _, want := range []string{"app.example.com", "uptime 50.00%", "proxy-auth-407 1", "timeout 1", "p50 100 ms"} {
		if !strings.Contains(txt, want) {
			t.Errorf("summary missing %q:\n%s", want, txt)
		}
	}
}
