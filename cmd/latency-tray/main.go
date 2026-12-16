// Command latency-tray is a per-user tray app that probes one URL and shows
// latency and uptime. See README.md.
package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/applog"
	"github.com/mamonaco1973/latency-tray/internal/config"
	"github.com/mamonaco1973/latency-tray/internal/graphwin"
	"github.com/mamonaco1973/latency-tray/internal/history"
	"github.com/mamonaco1973/latency-tray/internal/monitor"
	"github.com/mamonaco1973/latency-tray/internal/probe"
	"github.com/mamonaco1973/latency-tray/internal/stats"
	"github.com/mamonaco1973/latency-tray/internal/tray"
	"github.com/mamonaco1973/latency-tray/internal/web"
	"github.com/mamonaco1973/latency-tray/internal/winutil"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

const title = winutil.AppName

func main() {
	os.Exit(run())
}

// dataDir is %LOCALAPPDATA%\latency-tray (history and log; not roamed).
func dataDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, winutil.AppName), nil
}

func run() int {
	// Child process that only shows the graph window (started by the tray).
	if len(os.Args) == 3 && os.Args[1] == graphwin.Flag {
		dir, err := dataDir()
		if err != nil {
			return graphwin.ExitFallback
		}
		log := applog.New(filepath.Join(dir, winutil.AppName+".log"), 1<<20)
		return graphwin.Run(os.Args[2], dir, os.Stdin, log.Printf)
	}

	// %APPDATA%\latency-tray\config.json (roaming settings).
	var cfgPath string
	if dir, err := os.UserConfigDir(); err == nil {
		cfgPath = filepath.Join(dir, winutil.AppName, "config.json")
	}
	cfg, showVersion, err := config.Load(os.Args[1:], cfgPath)
	switch {
	case showVersion:
		winutil.Alert(title, title+" "+version)
		return 0
	case errors.Is(err, flag.ErrHelp):
		winutil.Alert(title, config.Usage)
		return 0
	case err != nil:
		winutil.Alert(title, err.Error()+"\n\n"+config.Usage)
		return 2
	}

	release, already, err := winutil.SingleInstance(cfg.URL)
	if err != nil {
		winutil.Alert(title, "Could not check for another instance: "+err.Error())
		return 1
	}
	if already {
		winutil.Alert(title, title+" is already running for\n"+cfg.URL)
		return 0
	}
	defer release()

	dir, err := dataDir()
	if err != nil {
		winutil.Alert(title, "No local app data folder: "+err.Error())
		return 1
	}
	store, err := history.New(dir)
	if err != nil {
		winutil.Alert(title, "Cannot create data folder: "+err.Error())
		return 1
	}
	log := applog.New(filepath.Join(dir, winutil.AppName+".log"), 1<<20)
	log.Printf("start version=%s url=%s interval=%s timeout=%s warn-ms=%d fail-threshold=%d fresh=%v retention-days=%d graph=%s",
		version, cfg.URL, cfg.Interval, cfg.Timeout, cfg.WarnMs, cfg.FailThreshold, cfg.Fresh, cfg.RetentionDays, cfg.Graph)
	defer log.Printf("exit")

	prober := probe.New(probe.Options{
		URL:       cfg.URL,
		Timeout:   cfg.Timeout,
		Fresh:     cfg.Fresh,
		Proxy:     probe.SystemProxy(5 * time.Minute),
		UserAgent: winutil.AppName + "/" + version,
	})
	mon := &monitor.Monitor{
		URL:           cfg.URL,
		Interval:      cfg.Interval,
		RetentionDays: cfg.RetentionDays,
		Thresholds: stats.Thresholds{
			WarnMs:        float64(cfg.WarnMs),
			FailThreshold: cfg.FailThreshold,
			RecentWindow:  5 * time.Minute,
		},
		Prober: prober,
		Store:  store,
		Log:    log,
	}

	srv := &web.Server{URL: cfg.URL, Fresh: cfg.Fresh, WarnMs: cfg.WarnMs, Store: store}
	page, err := srv.Start()
	if err != nil {
		winutil.Alert(title, "Cannot start the local graph server: "+err.Error())
		return 1
	}
	defer srv.Close()

	run, err := winutil.NewRunEntry(cfg.URL, os.Args[1:])
	if err != nil {
		winutil.Alert(title, err.Error())
		return 1
	}

	graph := &graphwin.Launcher{
		ID:      winutil.ID(cfg.URL),
		PageURL: page,
		Browser: cfg.Graph == "browser",
		Open:    winutil.Open,
		Log:     log,
	}
	defer graph.Close()

	app := &tray.App{
		Host:      cfg.Host(),
		ShowGraph: graph.Show,
		DataDir:   dir,
		Monitor:   mon,
		Autostart: run,
		Open:      winutil.Open,
		Alert:     winutil.Alert,
		Log:       log,
	}
	app.Run()
	return 0
}
