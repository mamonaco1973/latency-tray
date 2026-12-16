// Package stats turns probe results into uptime, latency percentiles and
// the tray status color.
package stats

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/probe"
)

// Summary describes a set of probe results.
type Summary struct {
	Count     int            `json:"count"`
	UpCount   int            `json:"up_count"`
	UptimePct float64        `json:"uptime_pct"` // 0 when Count is 0
	P50Ms     float64        `json:"p50_ms"`     // latency of successful probes only
	P95Ms     float64        `json:"p95_ms"`
	MaxMs     float64        `json:"max_ms"`
	ByClass   map[string]int `json:"by_class"` // failures per error class
}

// Summarize computes a Summary. Latency figures use successful probes only,
// since a failed probe's time is the timeout or the time to the error.
func Summarize(rs []probe.Result) Summary {
	s := Summary{Count: len(rs), ByClass: map[string]int{}}
	lat := make([]float64, 0, len(rs))
	for _, r := range rs {
		if r.Up {
			s.UpCount++
			lat = append(lat, r.TotalMs)
		} else {
			s.ByClass[r.ErrClass]++
		}
	}
	if s.Count > 0 {
		s.UptimePct = 100 * float64(s.UpCount) / float64(s.Count)
	}
	sort.Float64s(lat)
	s.P50Ms = Percentile(lat, 50)
	s.P95Ms = Percentile(lat, 95)
	if len(lat) > 0 {
		s.MaxMs = lat[len(lat)-1]
	}
	return s
}

// Percentile returns the p-th percentile (nearest-rank) of sorted values,
// or 0 for an empty slice.
func Percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	rank = max(1, min(rank, len(sorted)))
	return sorted[rank-1]
}

// Status is the tray color.
type Status int

const (
	Grey  Status = iota // paused, or no probe yet
	Green               // up and under warn-ms
	Amber               // slow, or a failure in the recent window
	Red                 // fail-threshold consecutive failures
)

func (s Status) String() string {
	return [...]string{"grey", "green", "amber", "red"}[s]
}

// Thresholds decide the Status.
type Thresholds struct {
	WarnMs        float64
	FailThreshold int
	RecentWindow  time.Duration // a failure this recent keeps the icon amber (5m)
}

// Evaluate returns the Status for results ordered oldest first.
func Evaluate(rs []probe.Result, now time.Time, th Thresholds, paused bool) Status {
	if paused || len(rs) == 0 {
		return Grey
	}
	consecutive := 0
	for i := len(rs) - 1; i >= 0 && !rs[i].Up; i-- {
		consecutive++
	}
	if consecutive >= max(1, th.FailThreshold) {
		return Red
	}
	if consecutive > 0 {
		return Amber
	}
	for i := len(rs) - 1; i >= 0 && now.Sub(rs[i].Time) <= th.RecentWindow; i-- {
		if !rs[i].Up {
			return Amber
		}
	}
	if rs[len(rs)-1].TotalMs >= th.WarnMs {
		return Amber
	}
	return Green
}

// Failures returns up to n of the most recent failed results, newest first.
func Failures(rs []probe.Result, n int) []probe.Result {
	var out []probe.Result
	for i := len(rs) - 1; i >= 0 && len(out) < n; i-- {
		if !rs[i].Up {
			out = append(out, rs[i])
		}
	}
	return out
}

// Text is the plain-text summary for a support ticket.
func Text(target, rangeLabel string, from, to time.Time, rs []probe.Result, fresh bool) string {
	s := Summarize(rs)
	var b strings.Builder
	host := target
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		host = u.Host
	}
	fmt.Fprintf(&b, "URL latency summary for %s\n", host)
	fmt.Fprintf(&b, "URL:      %s\n", target)
	fmt.Fprintf(&b, "Range:    last %s (%s to %s UTC)\n", rangeLabel,
		from.UTC().Format("2006-01-02 15:04"), to.UTC().Format("2006-01-02 15:04"))
	mode := "fresh connection each probe (DNS+TCP+TLS+server)"
	if !fresh {
		mode = "reused connection (server time mostly)"
	}
	fmt.Fprintf(&b, "Mode:     %s\n", mode)
	fmt.Fprintf(&b, "Probes:   %d, up %d, uptime %.2f%%\n", s.Count, s.UpCount, s.UptimePct)
	fmt.Fprintf(&b, "Latency:  p50 %.0f ms, p95 %.0f ms, max %.0f ms (successful probes)\n", s.P50Ms, s.P95Ms, s.MaxMs)

	if ph := phaseMedians(rs); ph != "" {
		fmt.Fprintf(&b, "Phases:   %s (median)\n", ph)
	}
	if len(s.ByClass) > 0 {
		classes := make([]string, 0, len(s.ByClass))
		for c, n := range s.ByClass {
			classes = append(classes, fmt.Sprintf("%s %d", c, n))
		}
		sort.Strings(classes)
		fmt.Fprintf(&b, "Failures: %s\n", strings.Join(classes, ", "))
		for _, f := range Failures(rs, 5) {
			fmt.Fprintf(&b, "  %s  %-14s %s\n", f.Time.UTC().Format("2006-01-02 15:04:05"), f.ErrClass, oneLine(f.ErrMsg, 120))
		}
	} else {
		b.WriteString("Failures: none\n")
	}
	if len(rs) > 0 {
		last := rs[len(rs)-1]
		if last.Proxy != "" {
			fmt.Fprintf(&b, "Proxy:    %s\n", last.Proxy)
		}
		if last.RemoteIP != "" {
			fmt.Fprintf(&b, "Peer IP:  %s\n", last.RemoteIP)
		}
	}
	return b.String()
}

func phaseMedians(rs []probe.Result) string {
	var dns, tcp, tlsT, ttfb []float64
	for _, r := range rs {
		if r.Up {
			dns, tcp, tlsT, ttfb = append(dns, r.DNSMs), append(tcp, r.ConnectMs), append(tlsT, r.TLSMs), append(ttfb, r.TTFBMs)
		}
	}
	if len(dns) == 0 {
		return ""
	}
	med := func(v []float64) float64 { sort.Float64s(v); return Percentile(v, 50) }
	return fmt.Sprintf("DNS %.0f ms, TCP %.0f ms, TLS %.0f ms, TTFB %.0f ms", med(dns), med(tcp), med(tlsT), med(ttfb))
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}
