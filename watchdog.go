package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// A hang watchdog: the game loop (and the window, when there is one) beat
// once per frame. If either stops beating for hangAfter while the other
// goroutines keep running, every goroutine's stack is written to a file and
// to stderr, so a freeze that logs nothing can still be traced.

const hangAfter = 10 * time.Second

type watchdog struct {
	mu       sync.Mutex
	beats    []*atomic.Int64 // unix nanoseconds of the last beat
	names    []string
	active   []func() bool // nil, or whether a stall counts right now
	reported atomic.Bool
	after    time.Duration // stall that counts as a hang
}

var hangDog = &watchdog{after: hangAfter}

// beat returns a function that marks one more frame for the named loop.
// active, if not nil, says whether the loop is expected to run right now
// (a minimised window, for example, may not be).
func (w *watchdog) beat(name string, active func() bool) func() {
	b := &atomic.Int64{}
	b.Store(time.Now().UnixNano())
	w.mu.Lock()
	defer w.mu.Unlock()
	w.beats = append(w.beats, b)
	w.names = append(w.names, name)
	w.active = append(w.active, active)
	if len(w.beats) == 1 {
		go w.watch()
	}
	return func() { b.Store(time.Now().UnixNano()) }
}

func (w *watchdog) watch() {
	for range time.Tick(time.Second) {
		now := time.Now().UnixNano()
		w.mu.Lock()
		beats, names, active := w.beats, w.names, w.active
		w.mu.Unlock()
		for i, b := range beats {
			if a := active[i]; a != nil && !a() {
				b.Store(now)
				continue
			}
			if idle := time.Duration(now - b.Load()); idle > w.after && !w.reported.Load() {
				w.reported.Store(true)
				w.dump(names[i], idle)
			}
		}
	}
}

func (w *watchdog) dump(name string, idle time.Duration) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, len(buf)*2)
	}
	head := fmt.Sprintf("CLI SPACE: the %s has not finished a frame for %.0f s; it looks stuck.\n"+
		"Please report this file. Stacks of all goroutines (%s, %s/%s):\n\n",
		name, idle.Seconds(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
	path := filepath.Join(os.TempDir(), fmt.Sprintf("cli-space-hang-%s.txt", time.Now().Format("20060102-150405")))
	if err := os.WriteFile(path, append([]byte(head), buf...), 0o644); err == nil {
		fmt.Fprintf(os.Stderr, "\r\nCLI SPACE looks stuck: stacks written to %s\r\n", path)
	} else {
		fmt.Fprintf(os.Stderr, "\r\n%s%s\r\n", head, buf)
	}
}
