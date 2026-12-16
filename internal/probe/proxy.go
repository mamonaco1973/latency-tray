package probe

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-ieproxy"
	"golang.org/x/net/http/httpproxy"
)

// SystemProxy returns a proxy function that follows the Windows user proxy
// settings (PAC / auto-detect first, then the static proxy), and falls back
// to HTTPS_PROXY / HTTP_PROXY / NO_PROXY when Windows has no proxy for the URL.
// On other platforms go-ieproxy reports no Windows settings, so only the
// environment is used.
//
// Settings are re-read at most every refresh so a laptop that changes
// networks picks up the new proxy without a restart, without evaluating the
// PAC script on every probe.
func SystemProxy(refresh time.Duration) func(*http.Request) (*url.URL, error) {
	var (
		mu      sync.Mutex
		at      time.Time
		key     string
		cached  *url.URL
		decided bool
	)
	return func(req *http.Request) (*url.URL, error) {
		mu.Lock()
		defer mu.Unlock()
		k := req.URL.Scheme + "://" + req.URL.Host
		if decided && k == key && time.Since(at) < refresh {
			return cached, nil
		}
		u, err := resolve(req)
		if err != nil {
			return nil, err
		}
		cached, key, at, decided = u, k, time.Now(), true
		return u, nil
	}
}

func resolve(req *http.Request) (*url.URL, error) {
	conf := ieproxy.ReloadConf()
	if conf.Automatic.Active {
		if host := conf.Automatic.FindProxyForURL(req.URL.String()); host != "" {
			return parseProxy(host)
		}
	}
	if conf.Static.Active {
		cfg := httpproxy.Config{
			HTTPProxy:  pick(conf.Static.Protocols, "http"),
			HTTPSProxy: pick(conf.Static.Protocols, "https"),
			NoProxy:    conf.Static.NoProxy,
		}
		if u, err := cfg.ProxyFunc()(req.URL); u != nil || err != nil {
			return u, err
		}
	}
	return http.ProxyFromEnvironment(req)
}

func pick(m map[string]string, scheme string) string {
	if v, ok := m[scheme]; ok {
		return v
	}
	return m[""]
}

// parseProxy accepts "host:port" (as WinHTTP returns it) or a full URL.
func parseProxy(s string) (*url.URL, error) {
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return url.Parse(s)
}
