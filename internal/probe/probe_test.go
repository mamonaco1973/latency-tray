package probe

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// target is an httptest server whose delay and status can be changed.
type target struct {
	delay  atomic.Int64 // nanoseconds
	status atomic.Int32
}

func (t *target) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if d := time.Duration(t.delay.Load()); d > 0 {
		select {
		case <-time.After(d):
		case <-r.Context().Done():
			return
		}
	}
	w.WriteHeader(int(t.status.Load()))
	fmt.Fprint(w, "ok")
}

func newTarget(tls bool) (*target, *httptest.Server) {
	t := &target{}
	t.status.Store(200)
	if tls {
		return t, httptest.NewTLSServer(t)
	}
	return t, httptest.NewServer(t)
}

func trustPool(srv *httptest.Server) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return pool
}

func TestProbeUpTLSFresh(t *testing.T) {
	_, srv := newTarget(true)
	defer srv.Close()
	p := New(Options{URL: srv.URL, Timeout: 2 * time.Second, Fresh: true, RootCAs: trustPool(srv)})

	for i := 0; i < 2; i++ {
		r := p.Probe(context.Background())
		if !r.Up || r.ErrClass != "" || r.Status != 200 {
			t.Fatalf("probe %d: want up, got %+v", i, r)
		}
		if r.ConnectMs <= 0 || r.TLSMs <= 0 || r.TTFBMs <= 0 || r.TotalMs <= 0 {
			t.Fatalf("probe %d: fresh probe should time every phase: %+v", i, r)
		}
		if r.Reused {
			t.Fatalf("probe %d: fresh probe reused a connection", i)
		}
		if r.RemoteIP != "127.0.0.1" {
			t.Fatalf("remote ip = %q", r.RemoteIP)
		}
	}
}

func TestProbeKeepAliveReuses(t *testing.T) {
	_, srv := newTarget(true)
	defer srv.Close()
	p := New(Options{URL: srv.URL, Timeout: 2 * time.Second, Fresh: false, RootCAs: trustPool(srv)})
	p.Probe(context.Background())
	r := p.Probe(context.Background())
	if !r.Up || !r.Reused || r.TLSMs != 0 || r.ConnectMs != 0 {
		t.Fatalf("second probe should reuse the connection: %+v", r)
	}
}

func TestProbeSlowAndTimeout(t *testing.T) {
	tg, srv := newTarget(false)
	defer srv.Close()
	p := New(Options{URL: srv.URL, Timeout: 300 * time.Millisecond, Fresh: true})

	tg.delay.Store(int64(100 * time.Millisecond))
	r := p.Probe(context.Background())
	if !r.Up || r.TotalMs < 100 || r.TTFBMs < 100 {
		t.Fatalf("slow probe: %+v", r)
	}

	tg.delay.Store(int64(time.Second))
	r = p.Probe(context.Background())
	if r.Up || r.ErrClass != ClassTimeout {
		t.Fatalf("want timeout, got %+v", r)
	}
	if r.TotalMs > 900 {
		t.Fatalf("timeout not enforced: %.0f ms", r.TotalMs)
	}
}

func TestProbe5xxAnd3xx(t *testing.T) {
	tg, srv := newTarget(false)
	defer srv.Close()
	p := New(Options{URL: srv.URL, Timeout: time.Second, Fresh: true})
	for _, code := range []int{500, 503, 302, 404} {
		tg.status.Store(int32(code))
		r := p.Probe(context.Background())
		if r.Up || r.ErrClass != ClassHTTPStatus || r.Status != code {
			t.Fatalf("status %d: %+v", code, r)
		}
	}
}

func TestProbeConnectRefused(t *testing.T) {
	_, srv := newTarget(false)
	u := srv.URL
	srv.Close() // nothing listens on that port now
	r := New(Options{URL: u, Timeout: time.Second, Fresh: true}).Probe(context.Background())
	if r.Up || r.ErrClass != ClassConnect {
		t.Fatalf("want connect, got %+v", r)
	}
}

func TestProbeUntrustedCert(t *testing.T) {
	_, srv := newTarget(true)
	defer srv.Close()
	// No RootCAs: the test server's self-signed cert must be rejected.
	r := New(Options{URL: srv.URL, Timeout: time.Second, Fresh: true}).Probe(context.Background())
	if r.Up || r.ErrClass != ClassTLS {
		t.Fatalf("want tls, got %+v", r)
	}
}

func TestProbeDNSFailure(t *testing.T) {
	r := New(Options{URL: "http://no-such-host.invalid/", Timeout: 3 * time.Second, Fresh: true}).
		Probe(context.Background())
	if r.Up || r.ErrClass != ClassDNS {
		t.Fatalf("want dns, got %+v", r)
	}
}

// fakeProxy answers every request (plain or CONNECT) with 407, like a
// corporate proxy that wants NTLM/Kerberos.
func fakeProxy(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Proxy-Authenticate", "Negotiate")
		w.Header().Add("Proxy-Authenticate", "NTLM")
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestProbeProxy407(t *testing.T) {
	px, hits := fakeProxy(t)
	pu, _ := url.Parse(px.URL)
	proxy := func(*http.Request) (*url.URL, error) { return pu, nil }

	for _, target := range []string{"http://example.test/", "https://example.test/"} {
		r := New(Options{URL: target, Timeout: 2 * time.Second, Fresh: true, Proxy: proxy}).
			Probe(context.Background())
		if r.Up || r.ErrClass != ClassProxyAuth {
			t.Fatalf("%s: want proxy-auth-407, got %+v", target, r)
		}
		if r.Proxy != "http://"+pu.Host {
			t.Fatalf("%s: proxy not recorded: %q", target, r.Proxy)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("proxy hits = %d, want 2", hits.Load())
	}
}

// connectProxy is a minimal forwarding proxy for CONNECT, to show probes
// go through the proxy when one is configured.
func connectProxy(t *testing.T) (*url.URL, *atomic.Int32) {
	var hits atomic.Int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				hits.Add(1)
				up, err := net.Dial("tcp", req.Host)
				if err != nil {
					return
				}
				defer up.Close()
				fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				go func() { _, _ = copyConn(up, c) }()
				_, _ = copyConn(c, up)
			}(c)
		}
	}()
	return &url.URL{Scheme: "http", Host: ln.Addr().String(), User: url.UserPassword("u", "secret")}, &hits
}

func copyConn(dst, src net.Conn) (int64, error) {
	buf := make([]byte, 32*1024)
	var n int64
	for {
		k, err := src.Read(buf)
		if k > 0 {
			if _, werr := dst.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
		}
		if err != nil {
			return n, err
		}
	}
}

func TestProbeThroughProxy(t *testing.T) {
	_, srv := newTarget(true)
	defer srv.Close()
	pu, hits := connectProxy(t)
	p := New(Options{URL: srv.URL, Timeout: 2 * time.Second, Fresh: true, RootCAs: trustPool(srv),
		Proxy: func(*http.Request) (*url.URL, error) { return pu, nil }})
	r := p.Probe(context.Background())
	if !r.Up {
		t.Fatalf("want up through proxy, got %+v", r)
	}
	if hits.Load() != 1 {
		t.Fatalf("proxy not used: hits=%d", hits.Load())
	}
	if r.Proxy != "http://"+pu.Host {
		t.Fatalf("proxy should be recorded without credentials: %q", r.Proxy)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		status   int
		want     string
		viaProxy bool
	}{
		{"ok", nil, 204, "", false},
		{"5xx", nil, 502, ClassHTTPStatus, false},
		{"3xx", nil, 301, ClassHTTPStatus, false},
		{"407 response", nil, 407, ClassProxyAuth, true},
		{"407 connect", &url.Error{Op: "Get", URL: "https://x", Err: errors.New("Proxy Authentication Required")}, 0, ClassProxyAuth, true},
		{"dns", &url.Error{Op: "Get", Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "x"}}}, 0, ClassDNS, false},
		{"refused", &url.Error{Op: "Get", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}, 0, ClassConnect, false},
		{"deadline", &url.Error{Op: "Get", Err: context.DeadlineExceeded}, 0, ClassTimeout, false},
		{"unknown ca", &url.Error{Op: "Get", Err: x509.UnknownAuthorityError{}}, 0, ClassTLS, false},
		{"hostname", x509.HostnameError{Host: "x", Certificate: &x509.Certificate{}}, 0, ClassTLS, false},
		{"tls text", errors.New("remote error: tls: handshake failure"), 0, ClassTLS, false},
		{"proxy dial", errors.New("proxyconnect tcp: dial tcp 10.0.0.1:8080: i/o failure"), 0, ClassConnect, true},
		{"other", errors.New("something odd"), 0, ClassOther, false},
	}
	for _, c := range cases {
		got, msg := Classify(c.err, c.status, c.viaProxy)
		if got != c.want {
			t.Errorf("%s: class = %q, want %q (msg %q)", c.name, got, c.want, msg)
		}
		if c.want != "" && msg == "" {
			t.Errorf("%s: empty message", c.name)
		}
	}
}

func TestParseProxy(t *testing.T) {
	for in, want := range map[string]string{
		"proxy.corp:8080":        "http://proxy.corp:8080",
		"http://proxy.corp:3128": "http://proxy.corp:3128",
		"https://u:p@proxy:8443": "https://proxy:8443",
	} {
		u, err := parseProxy(in)
		if err != nil || RedactProxy(u) != want {
			t.Errorf("%q -> %v %v, want %s", in, u, err, want)
		}
	}
}
