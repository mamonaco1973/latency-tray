// Package probe sends one HTTP(S) GET to a URL and records how long each
// phase took (DNS, TCP connect, TLS handshake, time to first byte), the
// status code, and a coarse error class.
//
// The only network traffic this package creates is the GET to the configured
// URL, sent directly or through the proxy chosen by the Proxy function.
package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"time"
)

// Result is one probe. It is also the JSON line written to history.
type Result struct {
	Time      time.Time `json:"t"`          // UTC start of the probe
	URL       string    `json:"url"`        // probed URL
	DNSMs     float64   `json:"dns_ms"`     // name lookup (0 if reused or IP literal)
	ConnectMs float64   `json:"connect_ms"` // TCP connect (to the proxy if one is used)
	TLSMs     float64   `json:"tls_ms"`     // TLS handshake with the target
	TTFBMs    float64   `json:"ttfb_ms"`    // request written -> first response byte
	TotalMs   float64   `json:"total_ms"`   // start -> body read (or failure)
	Status    int       `json:"status"`     // HTTP status, 0 if none
	Up        bool      `json:"up"`         // 2xx within the timeout
	ErrClass  string    `json:"err_class,omitempty"`
	ErrMsg    string    `json:"err_msg,omitempty"`
	RemoteIP  string    `json:"remote_ip,omitempty"` // peer of the TCP connection (the proxy, if any)
	Proxy     string    `json:"proxy,omitempty"`     // scheme://host:port of the proxy, credentials removed
	Reused    bool      `json:"reused,omitempty"`    // connection was reused (fresh=false)
}

// Options configures a Prober.
type Options struct {
	URL     string
	Timeout time.Duration
	// Fresh disables keep-alives so every probe pays DNS + TCP + TLS.
	Fresh bool
	// Proxy picks the proxy for a request. nil means no proxy.
	Proxy func(*http.Request) (*url.URL, error)
	// RootCAs is for tests only. nil (always, in the app) means the
	// operating system's trust store, which on Windows is the Windows
	// certificate store, including enterprise TLS-inspection roots.
	RootCAs *x509.CertPool
	// UserAgent sent with each probe.
	UserAgent string
}

// maxBody caps how much of the response body is read, so a large page
// does not turn a probe into a download.
const maxBody = 1 << 20

// Prober runs probes against one URL.
type Prober struct {
	opts   Options
	client *http.Client
}

type proxyRecKey struct{}

// New returns a Prober. It never disables certificate verification.
func New(o Options) *Prober {
	p := &Prober{opts: o}
	tr := &http.Transport{
		Proxy:               p.proxyFor,
		DisableKeepAlives:   o.Fresh,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        1,
		IdleConnTimeout:     2 * time.Minute,
		TLSHandshakeTimeout: o.Timeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    o.RootCAs,
		},
	}
	p.client = &http.Client{
		Transport: tr,
		// Never follow redirects: the app talks only to the configured URL.
		// A 3xx is recorded as an http-status failure.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return p
}

// proxyFor wraps the configured proxy function and records which proxy was
// picked, so the Result can report it.
func (p *Prober) proxyFor(req *http.Request) (*url.URL, error) {
	if p.opts.Proxy == nil {
		return nil, nil
	}
	u, err := p.opts.Proxy(req)
	if rec, ok := req.Context().Value(proxyRecKey{}).(*string); ok && u != nil {
		*rec = RedactProxy(u)
	}
	return u, err
}

// RedactProxy returns scheme://host:port with any credentials removed.
func RedactProxy(u *url.URL) string {
	s := u.Scheme
	if s == "" {
		s = "http"
	}
	return s + "://" + u.Host
}

// Probe performs one GET and returns its Result. It does not return an
// error: failures are part of the Result.
func (p *Prober) Probe(ctx context.Context) Result {
	start := time.Now()
	r := Result{Time: start.UTC(), URL: p.opts.URL}
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

	var (
		dnsStart, connStart, tlsStart, wrote time.Time
		proxyUsed                            string
	)
	trace := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			if !dnsStart.IsZero() {
				r.DNSMs = ms(time.Since(dnsStart))
			}
		},
		ConnectStart: func(_, _ string) {
			if connStart.IsZero() {
				connStart = time.Now()
			}
		},
		ConnectDone: func(_, _ string, err error) {
			if err == nil && !connStart.IsZero() {
				r.ConnectMs = ms(time.Since(connStart))
			}
		},
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(_ tls.ConnectionState, _ error) {
			if !tlsStart.IsZero() {
				r.TLSMs = ms(time.Since(tlsStart))
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			r.Reused = info.Reused
			if addr, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
				r.RemoteIP = addr.IP.String()
			}
		},
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote = time.Now() },
		GotFirstResponseByte: func() {
			if !wrote.IsZero() {
				r.TTFBMs = ms(time.Since(wrote))
			}
		},
	}

	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	ctx = context.WithValue(ctx, proxyRecKey{}, &proxyUsed)
	ctx = httptrace.WithClientTrace(ctx, trace)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.opts.URL, nil)
	if err != nil {
		r.ErrClass, r.ErrMsg = ClassOther, err.Error()
		return r
	}
	if p.opts.UserAgent != "" {
		req.Header.Set("User-Agent", p.opts.UserAgent)
	}
	// Ask caches (including proxies) not to answer for the server.
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := p.client.Do(req)
	if err == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		r.Status = resp.StatusCode
	}
	r.TotalMs = ms(time.Since(start))
	r.Proxy = proxyUsed
	r.ErrClass, r.ErrMsg = Classify(err, r.Status, proxyUsed != "")
	r.Up = r.ErrClass == ""
	return r
}
