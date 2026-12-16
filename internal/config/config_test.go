package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFlagsAndDefaults(t *testing.T) {
	c, _, err := Load([]string{"-url", "https://x.example/health", "-interval", "5s", "-fresh=false"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Interval != 5*time.Second || c.Fresh || c.Timeout != 10*time.Second || c.WarnMs != 500 ||
		c.FailThreshold != 3 || c.RetentionDays != 14 || c.Graph != "window" {
		t.Fatalf("%+v", c)
	}
	if c.Host() != "x.example" {
		t.Fatal(c.Host())
	}
}

func TestFileOverridesFlags(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"url":"https://file.example/","interval":"1m","warn-ms":250,"fresh":false,"graph":"browser"}`), 0o600)
	c, _, err := Load([]string{"-url", "https://flag.example/", "-interval", "5s", "-fail-threshold", "7"}, p)
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://file.example/" || c.Interval != time.Minute || c.WarnMs != 250 || c.Fresh || c.Graph != "browser" {
		t.Fatalf("file values should win: %+v", c)
	}
	if c.FailThreshold != 7 {
		t.Fatalf("flag value absent from file should stay: %+v", c)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"urll":"x"}`), 0o600)
	for name, tc := range map[string]struct {
		args []string
		file string
	}{
		"missing url":   {nil, ""},
		"ftp url":       {[]string{"-url", "ftp://x/"}, ""},
		"relative url":  {[]string{"-url", "/health"}, ""},
		"tiny interval": {[]string{"-url", "https://x/", "-interval", "10ms"}, ""},
		"threshold 0":   {[]string{"-url", "https://x/", "-fail-threshold", "0"}, ""},
		"unknown flag":  {[]string{"-url", "https://x/", "-insecure"}, ""},
		"unknown key":   {[]string{"-url", "https://x/"}, bad},
		"stray arg":     {[]string{"-url", "https://x/", "extra"}, ""},
		"bad graph":     {[]string{"-url", "https://x/", "-graph", "native"}, ""},
	} {
		if _, _, err := Load(tc.args, tc.file); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, _, err := Load([]string{"-url", "https://x/"}, filepath.Join(dir, "absent.json")); err != nil {
		t.Errorf("absent config.json is fine: %v", err)
	}
	if _, v, err := Load([]string{"-version"}, ""); !v || err != nil {
		t.Errorf("-version: %v %v", v, err)
	}
}
