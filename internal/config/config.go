// Package config reads settings from command-line flags and an optional
// config.json. Values present in config.json override the flags, so an
// administrator can change settings without editing shortcuts or the
// start-at-login entry.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config is the effective configuration.
type Config struct {
	URL           string
	Interval      time.Duration
	Timeout       time.Duration
	WarnMs        int
	FailThreshold int
	Fresh         bool
	RetentionDays int
	Graph         string // "window" (WebView2, browser fallback) or "browser"
}

// Defaults returns the built-in defaults.
func Defaults() Config {
	return Config{
		Interval:      30 * time.Second,
		Timeout:       10 * time.Second,
		WarnMs:        500,
		FailThreshold: 3,
		Fresh:         true,
		RetentionDays: 14,
		Graph:         "window",
	}
}

// fileConfig mirrors config.json. Pointers tell "absent" from "zero".
// Keys match the flag names.
type fileConfig struct {
	URL           *string `json:"url"`
	Interval      *string `json:"interval"` // Go duration, e.g. "30s"
	Timeout       *string `json:"timeout"`
	WarnMs        *int    `json:"warn-ms"`
	FailThreshold *int    `json:"fail-threshold"`
	Fresh         *bool   `json:"fresh"`
	RetentionDays *int    `json:"retention-days"`
	Graph         *string `json:"graph"`
}

// Usage is shown for -h and for bad flags.
const Usage = `latency-tray -url https://host/path [flags]

  -url string            URL to GET (required; http or https)
  -interval duration     time between probes (default 30s)
  -timeout duration      per-probe timeout (default 10s)
  -warn-ms int           total time at or above this is "slow" (default 500)
  -fail-threshold int    consecutive failures before the icon turns red (default 3)
  -fresh bool            new connection every probe, so DNS/TCP/TLS are measured (default true)
  -retention-days int    delete history files older than this many days, 0 = keep (default 14)
  -graph string          "window" (own window via WebView2, browser fallback) or "browser" (default window)
  -version               print the version and exit

Values in %APPDATA%\latency-tray\config.json override these flags.`

// ErrHelp is returned for -h / -help.
var ErrHelp = flag.ErrHelp

// Load parses args, then applies configPath if that file exists.
// It returns whether -version was given.
func Load(args []string, configPath string) (Config, bool, error) {
	c := Defaults()
	fs := flag.NewFlagSet("latency-tray", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.URL, "url", c.URL, "")
	fs.DurationVar(&c.Interval, "interval", c.Interval, "")
	fs.DurationVar(&c.Timeout, "timeout", c.Timeout, "")
	fs.IntVar(&c.WarnMs, "warn-ms", c.WarnMs, "")
	fs.IntVar(&c.FailThreshold, "fail-threshold", c.FailThreshold, "")
	fs.BoolVar(&c.Fresh, "fresh", c.Fresh, "")
	fs.IntVar(&c.RetentionDays, "retention-days", c.RetentionDays, "")
	fs.StringVar(&c.Graph, "graph", c.Graph, "")
	version := fs.Bool("version", false, "")
	if err := fs.Parse(args); err != nil {
		return c, false, err
	}
	if fs.NArg() > 0 {
		return c, false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *version {
		return c, true, nil
	}

	if configPath != "" {
		if err := applyFile(&c, configPath); err != nil {
			return c, false, err
		}
	}
	return c, false, c.Validate()
}

func applyFile(c *Config, path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f fileConfig
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if f.URL != nil {
		c.URL = *f.URL
	}
	for _, d := range []struct {
		src *string
		dst *time.Duration
		key string
	}{{f.Interval, &c.Interval, "interval"}, {f.Timeout, &c.Timeout, "timeout"}} {
		if d.src == nil {
			continue
		}
		v, err := time.ParseDuration(*d.src)
		if err != nil {
			return fmt.Errorf("%s: %s: %w", path, d.key, err)
		}
		*d.dst = v
	}
	if f.WarnMs != nil {
		c.WarnMs = *f.WarnMs
	}
	if f.FailThreshold != nil {
		c.FailThreshold = *f.FailThreshold
	}
	if f.Fresh != nil {
		c.Fresh = *f.Fresh
	}
	if f.RetentionDays != nil {
		c.RetentionDays = *f.RetentionDays
	}
	if f.Graph != nil {
		c.Graph = *f.Graph
	}
	return nil
}

// Validate checks the values.
func (c Config) Validate() error {
	if c.URL == "" {
		return errors.New("-url is required")
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("-url must be an absolute http or https URL, got %q", c.URL)
	}
	switch {
	case c.Interval < time.Second:
		return errors.New("-interval must be at least 1s")
	case c.Timeout <= 0:
		return errors.New("-timeout must be positive")
	case c.WarnMs <= 0:
		return errors.New("-warn-ms must be positive")
	case c.FailThreshold < 1:
		return errors.New("-fail-threshold must be at least 1")
	case c.RetentionDays < 0:
		return errors.New("-retention-days must be 0 or more")
	case c.Graph != "window" && c.Graph != "browser":
		return errors.New(`-graph must be "window" or "browser"`)
	}
	return nil
}

// Host returns the URL's host for display.
func (c Config) Host() string {
	if u, err := url.Parse(c.URL); err == nil {
		return u.Host
	}
	return c.URL
}
