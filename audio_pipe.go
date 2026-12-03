//go:build linux && !noaudio

package main

import (
	"encoding/binary"
	"errors"
	"io"
	"os/exec"
	"time"
)

// On Linux the synth streams 16-bit PCM into whichever player is installed
// (PipeWire, PulseAudio or ALSA), which keeps the build free of cgo.
func startAudioBackend(s *Synth) (func(), error) {
	cands := [][]string{
		{"pw-cat", "--playback", "--format", "s16", "--rate", "44100", "--channels", "2", "--latency", "60ms", "-"},
		{"pacat", "--playback", "--raw", "--format=s16le", "--rate=44100", "--channels=2", "--latency-msec=60"},
		{"aplay", "-q", "-t", "raw", "-f", "S16_LE", "-c", "2", "-r", "44100", "--buffer-time=80000", "-"},
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		w, err := cmd.StdinPipe()
		if err != nil {
			continue
		}
		if err := cmd.Start(); err != nil {
			continue
		}
		done := make(chan struct{})
		go pump(s, w, done)
		return func() {
			close(done)
			w.Close()
			go func() { time.Sleep(200 * time.Millisecond); cmd.Process.Kill() }()
			cmd.Wait()
		}, nil
	}
	return nil, errors.New("no pw-cat, pacat or aplay found")
}

func pump(s *Synth, w io.Writer, done chan struct{}) {
	const frames = 1024
	fb := make([]float32, frames*2)
	out := make([]byte, frames*4)
	for {
		select {
		case <-done:
			return
		default:
		}
		s.Render(fb)
		for i, v := range fb {
			x := int32(v * 32767)
			if x > 32767 {
				x = 32767
			} else if x < -32768 {
				x = -32768
			}
			binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(x)))
		}
		if _, err := w.Write(out); err != nil {
			return
		}
	}
}
