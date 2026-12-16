// Package history stores probe results as JSON lines, one file per UTC day:
//
//	<dir>/history-YYYY-MM-DD.jsonl
//
// Each Append opens, writes one line and closes the file, so no handle is
// held open and several app instances (one per URL) can share the folder.
package history

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/probe"
)

const (
	prefix = "history-"
	suffix = ".jsonl"
	layout = "2006-01-02"
)

// Store reads and writes history files in one folder.
type Store struct {
	Dir string
	mu  sync.Mutex
}

// New returns a Store for dir, creating the folder if needed.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

func (s *Store) path(day time.Time) string {
	return filepath.Join(s.Dir, prefix+day.UTC().Format(layout)+suffix)
}

// Append writes r as one line to the file for r's UTC day.
func (s *Store) Append(r probe.Result) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path(r.Time), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// One Write call per line keeps lines whole when two instances append.
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Read returns results for url with from <= t < to, oldest first. An empty
// url returns every URL. Lines that do not parse (for example a line cut
// short by a crash) are skipped.
func (s *Store) Read(url string, from, to time.Time) ([]probe.Result, error) {
	var out []probe.Result
	first := from.UTC().Truncate(24 * time.Hour)
	for day := first; day.Before(to); day = day.Add(24 * time.Hour) {
		f, err := os.Open(s.path(day))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			var r probe.Result
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			if (url == "" || r.URL == url) && !r.Time.Before(from) && r.Time.Before(to) {
				out = append(out, r)
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return out, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// Prune deletes history files for UTC days more than keepDays before now.
// keepDays <= 0 keeps everything. It returns the names it removed.
func (s *Store) Prune(now time.Time, keepDays int) ([]string, error) {
	if keepDays <= 0 {
		return nil, nil
	}
	cutoff := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -keepDays)
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		day, err := time.Parse(layout, strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix))
		if err != nil {
			continue
		}
		if day.Before(cutoff) {
			if err := os.Remove(filepath.Join(s.Dir, name)); err != nil {
				return removed, fmt.Errorf("prune %s: %w", name, err)
			}
			removed = append(removed, name)
		}
	}
	return removed, nil
}
