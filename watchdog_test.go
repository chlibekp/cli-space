package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatchdogReportsStall(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	w := &watchdog{after: 1500 * time.Millisecond}
	busy := w.beat("busy loop", nil)
	idle := false
	w.beat("hidden window", func() bool { return idle })
	stop := time.After(4 * time.Second)
	// "busy loop" keeps beating for a while, then stalls
	for i := 0; i < 5; i++ {
		busy()
		time.Sleep(100 * time.Millisecond)
	}
	<-stop
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), "cli-space-hang-*.txt"))
	if len(files) != 1 {
		t.Fatalf("want one hang report, got %v", files)
	}
	b, _ := os.ReadFile(files[0])
	if !strings.Contains(string(b), "the busy loop has not finished a frame") || !strings.Contains(string(b), "TestWatchdogReportsStall") {
		t.Fatalf("unexpected report:\n%.400s", b)
	}
}
