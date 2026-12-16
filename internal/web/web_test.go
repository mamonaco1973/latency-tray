package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/history"
	"github.com/mamonaco1973/latency-tray/internal/probe"
)

func startServer(t *testing.T) (*Server, string) {
	st, err := history.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 10; i++ {
		r := probe.Result{Time: now.Add(-time.Duration(i) * time.Minute), URL: "https://t.example/", Up: i != 3,
			TotalMs: 100, DNSMs: 10, ConnectMs: 20, TLSMs: 30, TTFBMs: 40, Status: 200}
		if !r.Up {
			r.ErrClass, r.ErrMsg, r.Status = probe.ClassHTTPStatus, "HTTP 503", 503
		}
		_ = st.Append(r)
	}
	_ = st.Append(probe.Result{Time: now.Add(-2 * time.Hour), URL: "https://t.example/", Up: true, TotalMs: 1})
	s := &Server{URL: "https://t.example/", Fresh: true, WarnMs: 500, Store: st}
	page, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, page
}

func get(t *testing.T, u string, host string) (int, string, http.Header) {
	req, _ := http.NewRequest("GET", u, nil)
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestLoopbackAndToken(t *testing.T) {
	s, page := startServer(t)
	u, _ := url.Parse(page)
	if !strings.HasPrefix(u.Host, "127.0.0.1:") {
		t.Fatalf("must bind loopback only: %s", u.Host)
	}
	if len(s.token) != 64 {
		t.Fatalf("token length %d", len(s.token))
	}

	code, body, hdr := get(t, page, "")
	if code != 200 || !strings.Contains(body, "<title>latency-tray</title>") {
		t.Fatalf("page: %d", code)
	}
	if !strings.Contains(hdr.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatal("missing CSP")
	}

	base := "http://" + u.Host
	for _, p := range []string{"/", "/index.html", "/api/data", "/" + strings.Repeat("0", 64) + "/", "/" + s.token} {
		if code, _, _ := get(t, base+p, ""); code != http.StatusNotFound {
			t.Errorf("%s without valid token: %d", p, code)
		}
	}
	// No directory listing or unknown files.
	for _, p := range []string{"vendor/", "vendor/uplot/", "../web.go", "assets/index.html"} {
		if code, _, _ := get(t, page+p, ""); code != http.StatusNotFound {
			t.Errorf("%s: %d", p, code)
		}
	}
	// DNS rebinding: wrong Host header.
	if code, _, _ := get(t, page, "evil.example:"+u.Port()); code != http.StatusForbidden {
		t.Errorf("wrong host: %d", code)
	}
	if code, _, _ := get(t, page+"uplot.js", ""); code != 200 {
		t.Errorf("uplot.js: %d", code)
	}
}

func TestData(t *testing.T) {
	_, page := startServer(t)
	_, body, _ := get(t, page+"api/data?range=1h", "")
	var d Data
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	if d.Summary.Count != 10 || d.Summary.UpCount != 9 {
		t.Fatalf("summary: %+v", d.Summary)
	}
	if len(d.Series.T) != 10 || d.Series.Total[6] != nil || *d.Series.Total[0] != 100 {
		t.Fatalf("series: %+v", d.Series)
	}
	if len(d.FailureTimes) != 1 || len(d.Failures) != 1 || d.Failures[0].Class != probe.ClassHTTPStatus {
		t.Fatalf("failures: %+v", d.Failures)
	}
	if !strings.Contains(d.Text, "uptime 90.00%") {
		t.Fatalf("text: %s", d.Text)
	}

	_, body, _ = get(t, page+"api/data?range=24h", "")
	json.Unmarshal([]byte(body), &d)
	if d.Summary.Count != 11 || d.Range != "24h" {
		t.Fatalf("24h: %+v", d.Summary)
	}
	_, body, _ = get(t, page+"api/data?range=bogus", "")
	json.Unmarshal([]byte(body), &d)
	if d.Range != "1h" {
		t.Fatalf("bad range should fall back to 1h: %s", d.Range)
	}
}
