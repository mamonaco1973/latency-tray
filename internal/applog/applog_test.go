package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "app.log")
	l := New(p, 200)
	for i := 0; i < 20; i++ {
		l.Printf("event %d", i)
	}
	cur, _ := os.ReadFile(p)
	old, err := os.ReadFile(p + ".1")
	if err != nil {
		t.Fatal("expected a rotated file")
	}
	if len(cur) > 200 || len(old) > 200 {
		t.Fatalf("files too big: %d %d", len(cur), len(old))
	}
	if !strings.Contains(string(cur), "event 19") {
		t.Fatalf("latest line missing: %s", cur)
	}
	var nilLogger *Logger
	nilLogger.Printf("no panic")
}
