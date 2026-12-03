//go:build !((darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window))

package main

import (
	"errors"
	"runtime"
)

const windowSupported = false

func runWindow(g *Game, fps float64) error {
	return errors.New("this build has no window support (on Linux build with -tags window)")
}

// windowHint explains how to get the window build, if there is one.
func windowHint() string {
	if runtime.GOOS == "darwin" {
		return "No window: install Xcode command line tools (xcode-select --install), then go build again"
	}
	return ""
}
