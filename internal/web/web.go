// Package web serves the graph page on 127.0.0.1 only.
//
// Every path is under /<token>/, where token is 32 random bytes made at
// start-up. Other local users and processes cannot read the data without the
// token, and requests whose Host header is not exactly 127.0.0.1:<port> are
// refused (this blocks DNS-rebinding from web pages). All assets are embedded;
// the page loads nothing from the network.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/history"
	"github.com/mamonaco1973/latency-tray/internal/probe"
	"github.com/mamonaco1973/latency-tray/internal/stats"
)

//go:embed assets
var assets embed.FS

// Ranges the page offers.
var Ranges = map[string]time.Duration{
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
}

// Server is the local graph server.
type Server struct {
	URL    string
	Fresh  bool
	WarnMs int
	Store  *history.Store
	Now    func() time.Time

	token string
	addr  string
	srv   *http.Server
}

// Start listens on 127.0.0.1 on a random free port and returns the page URL.
func (s *Server) Start() (string, error) {
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return "", err
	}
	s.token = hex.EncodeToString(tok)
	if s.Now == nil {
		s.Now = time.Now
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.addr = ln.Addr().String()
	s.srv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	go func() { _ = s.srv.Serve(ln) }()
	return s.PageURL(), nil
}

// PageURL is the address to open in the browser.
func (s *Server) PageURL() string { return "http://" + s.addr + "/" + s.token + "/" }

// Close stops the server.
func (s *Server) Close() error {
	if s.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

// Handler returns the HTTP handler. Exported for tests.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-store")

		if r.Host != s.addr {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rest, ok := s.checkToken(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if rest == "api/data" {
			s.serveData(w, r)
			return
		}
		name, ok := pages[rest]
		if !ok {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(assets, "assets/"+name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", contentType(name))
		_, _ = w.Write(b)
	})
}

// pages maps URL paths (after the token) to embedded files. Nothing else is
// served: no directory listings.
var pages = map[string]string{
	"":          "index.html",
	"app.js":    "app.js",
	"app.css":   "app.css",
	"uplot.js":  "vendor/uplot/uPlot.iife.min.js",
	"uplot.css": "vendor/uplot/uPlot.min.css",
}

func contentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".js"):
		return "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	}
	return "application/octet-stream"
}

// checkToken strips "/<token>/" from path in constant time.
func (s *Server) checkToken(path string) (string, bool) {
	path = strings.TrimPrefix(path, "/")
	tok, rest, found := strings.Cut(path, "/")
	if !found || subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
		return "", false
	}
	return rest, true
}

// Series is columnar data for uPlot. Latencies are null for failed probes
// so the lines show a gap rather than the timeout value.
type Series struct {
	T     []int64    `json:"t"` // unix seconds
	Total []*float64 `json:"total"`
	DNS   []*float64 `json:"dns"`
	TCP   []*float64 `json:"tcp"`
	TLS   []*float64 `json:"tls"`
	TTFB  []*float64 `json:"ttfb"`
}

// Failure is one row of the failures table.
type Failure struct {
	T      int64  `json:"t"`
	Class  string `json:"class"`
	Msg    string `json:"msg"`
	Status int    `json:"status,omitempty"`
}

// Data is the /api/data response.
type Data struct {
	URL          string        `json:"url"`
	Range        string        `json:"range"`
	From         int64         `json:"from"`
	To           int64         `json:"to"`
	WarnMs       int           `json:"warn_ms"`
	Summary      stats.Summary `json:"summary"`
	Series       Series        `json:"series"`
	FailureTimes []int64       `json:"failure_times"` // every failure in range, for markers
	Failures     []Failure     `json:"failures"`      // newest 50, for the table
	Text         string        `json:"text"`          // "Copy summary" text
}

func (s *Server) serveData(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	d, ok := Ranges[rng]
	if !ok {
		rng, d = "1h", Ranges["1h"]
	}
	to := s.Now()
	from := to.Add(-d)
	rs, err := s.Store.Read(s.URL, from, to.Add(time.Second))
	if err != nil {
		http.Error(w, "history read failed", http.StatusInternalServerError)
		return
	}
	out := Build(s.URL, rng, from, to, s.WarnMs, s.Fresh, rs)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// Build assembles the response from results (oldest first).
func Build(url, rng string, from, to time.Time, warnMs int, fresh bool, rs []probe.Result) Data {
	d := Data{
		URL: url, Range: rng, From: from.Unix(), To: to.Unix(), WarnMs: warnMs,
		Summary:      stats.Summarize(rs),
		Text:         stats.Text(url, rng, from, to, rs, fresh),
		FailureTimes: []int64{},
		Failures:     []Failure{},
	}
	n := len(rs)
	sr := Series{T: make([]int64, n), Total: make([]*float64, n), DNS: make([]*float64, n),
		TCP: make([]*float64, n), TLS: make([]*float64, n), TTFB: make([]*float64, n)}
	for i, r := range rs {
		sr.T[i] = r.Time.Unix()
		if r.Up {
			sr.Total[i], sr.DNS[i], sr.TCP[i], sr.TLS[i], sr.TTFB[i] = f(r.TotalMs), f(r.DNSMs), f(r.ConnectMs), f(r.TLSMs), f(r.TTFBMs)
		} else {
			d.FailureTimes = append(d.FailureTimes, r.Time.Unix())
		}
	}
	d.Series = sr
	for _, r := range stats.Failures(rs, 50) {
		d.Failures = append(d.Failures, Failure{T: r.Time.Unix(), Class: r.ErrClass, Msg: r.ErrMsg, Status: r.Status})
	}
	return d
}

func f(v float64) *float64 { return &v }
