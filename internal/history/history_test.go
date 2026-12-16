package history

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/mamonaco1973/latency-tray/internal/probe"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestAppendAndReadRange(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const u = "https://a.example/"
	times := []string{
		"2026-12-14T23:59:30Z", // previous day file
		"2026-12-15T00:00:00Z",
		"2026-12-15T12:00:00Z",
		"2026-12-16T08:00:00Z",
	}
	for i, ts := range times {
		if err := s.Append(probe.Result{Time: at(ts), URL: u, TotalMs: float64(i), Up: true}); err != nil {
			t.Fatal(err)
		}
	}
	// A different URL in the same files must be filtered out.
	if err := s.Append(probe.Result{Time: at("2026-12-15T12:00:01Z"), URL: "https://b.example/"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Read(u, at("2026-12-14T23:00:00Z"), at("2026-12-15T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TotalMs != 0 || got[1].TotalMs != 1 {
		t.Fatalf("range read (to is exclusive): %+v", got)
	}

	all, _ := s.Read(u, at("2026-12-01T00:00:00Z"), at("2026-12-31T00:00:00Z"))
	if len(all) != 4 {
		t.Fatalf("want 4, got %d", len(all))
	}
	if !sort.SliceIsSorted(all, func(i, j int) bool { return all[i].Time.Before(all[j].Time) }) {
		t.Fatal("not sorted")
	}
	every, _ := s.Read("", at("2026-12-01T00:00:00Z"), at("2026-12-31T00:00:00Z"))
	if len(every) != 5 {
		t.Fatalf("empty url should read all, got %d", len(every))
	}
}

func TestReadSkipsTornLines(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	r := probe.Result{Time: at("2026-12-16T10:00:00Z"), URL: "u", Up: true}
	_ = s.Append(r)
	f, _ := os.OpenFile(filepath.Join(dir, "history-2026-12-16.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"t":"2026-12-16T10:00:30Z","url":"u","to` + "\n")
	f.Close()
	_ = s.Append(probe.Result{Time: at("2026-12-16T10:01:00Z"), URL: "u"})

	got, err := s.Read("u", at("2026-12-16T00:00:00Z"), at("2026-12-17T00:00:00Z"))
	if err != nil || len(got) != 2 {
		t.Fatalf("want 2 good lines, got %d (%v)", len(got), err)
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	now := at("2026-12-16T09:00:00Z")
	for d := 0; d < 20; d++ {
		_ = s.Append(probe.Result{Time: now.AddDate(0, 0, -d), URL: "u"})
	}
	// Files that are not history must survive.
	os.WriteFile(filepath.Join(dir, "latency-tray.log"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "history-notadate.jsonl"), []byte("x"), 0o600)

	removed, err := s.Prune(now, 14)
	if err != nil {
		t.Fatal(err)
	}
	// Keep today and the 14 days before it (2026-12-02 .. 2026-12-16).
	if len(removed) != 5 {
		t.Fatalf("removed %d files: %v", len(removed), removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "history-2026-12-02.jsonl")); err != nil {
		t.Fatal("cutoff day should be kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "history-2026-12-01.jsonl")); !os.IsNotExist(err) {
		t.Fatal("day before cutoff should be gone")
	}
	for _, keep := range []string{"latency-tray.log", "history-notadate.jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("%s removed", keep)
		}
	}
	if r, _ := s.Prune(now, 0); r != nil {
		t.Fatal("keepDays 0 must keep everything")
	}
}
