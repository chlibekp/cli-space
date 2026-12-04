package main

import (
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// TestPlayFuzz plays the game headless with random key presses and fails
// (with every goroutine's stack) if a frame takes too long, to catch hangs.
// Set CLI_SPACE_FUZZ=<frames> to run it; CLI_SPACE_SEED picks the seed.
func TestPlayFuzz(t *testing.T) {
	frames, _ := strconv.Atoi(os.Getenv("CLI_SPACE_FUZZ"))
	if frames == 0 {
		t.Skip("set CLI_SPACE_FUZZ=<frames> to fuzz the game loop")
	}
	seed, _ := strconv.ParseInt(os.Getenv("CLI_SPACE_SEED"), 10, 64)
	if err := loadTextures(); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(seed))
	keys := []string{"w", "a", "s", "d", "q", "e", "r", "f", "x", "space", "shift", "up", "down", "left", "right",
		"g", "y", "b", "c", "n", "m", "t", "h", "z", "tab", "enter", "esc", "1", "2", "3", "4", "5", "6", "7", "8",
		"]", "[", "0", "+", "-", "f4", "f7", "f8", "f9", "v", "j", "k", "l", "i", "u", "o", "p", "pgup", "pgdn", "home", "end"}
	u := NewUniverse()
	g := NewGame(u)
	g.T = &Term{Cols: 80, Rows: 25, Mode: ModeTrue, Native: true, PW: 160, PH: 100}
	g.Spawn(rng.Intn(len(ShipSpecs)), 1+rng.Intn(8))
	g.Title = false
	done := make(chan int)
	go func() {
		last := -1
		for {
			select {
			case f, ok := <-done:
				if !ok {
					return
				}
				last = f
			case <-time.After(20 * time.Second):
				buf := make([]byte, 1<<22)
				n := runtime.Stack(buf, true)
				fmt.Fprintf(os.Stderr, "HANG after frame %d (seed %d)\n%s\n", last, seed, buf[:n])
				os.Exit(2)
			}
		}
	}()
	held := map[string]bool{}
	for f := 0; f < frames; f++ {
		for k := 0; k < rng.Intn(3); k++ {
			key := keys[rng.Intn(len(keys))]
			if held[key] && rng.Intn(2) == 0 {
				g.HandleEvent(Event{Key: key, Release: true, Kitty: true})
				delete(held, key)
			} else {
				g.HandleEvent(Event{Key: key, Kitty: true})
				held[key] = true
			}
		}
		if rng.Intn(4) == 0 {
			g.HandleEvent(Event{Look: true, DX: rng.Float64()*40 - 20, DY: rng.Float64()*20 - 10})
		}
		if g.Quit {
			g.Quit = false
		}
		g.now += 0.05
		g.step(0.05, 1.0/30)
		done <- f
	}
	close(done)
	t.Logf("seed %d: %d frames, ship %s, msgs %v", seed, frames, g.Ship.Spec.Name, g.Msgs)
}
