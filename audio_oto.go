//go:build (darwin || windows) && !noaudio

package main

import (
	"encoding/binary"
	"errors"
	"math"
	"time"

	"github.com/ebitengine/oto/v3"
)

type synthReader struct {
	s   *Synth
	buf []float32
}

func (r *synthReader) Read(p []byte) (int, error) {
	n := len(p) / 8 * 2 // stereo float32 frames
	if n == 0 {
		return 0, nil
	}
	if cap(r.buf) < n {
		r.buf = make([]float32, n)
	}
	b := r.buf[:n]
	r.s.Render(b)
	for i, v := range b {
		binary.LittleEndian.PutUint32(p[i*4:], math.Float32bits(v))
	}
	return n * 4, nil
}

func startAudioBackend(s *Synth) (func(), error) {
	op := &oto.NewContextOptions{
		SampleRate:   sampleRate,
		ChannelCount: 2,
		Format:       oto.FormatFloat32LE,
		BufferSize:   0,
	}
	ctx, ready, err := oto.NewContext(op)
	if err != nil {
		return nil, err
	}
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		return nil, errors.New("audio device did not start")
	}
	pl := ctx.NewPlayer(&synthReader{s: s})
	pl.SetBufferSize(sampleRate / 12 * 8) // ~80 ms
	pl.Play()
	otoCtx = ctx
	return func() { pl.Pause() }, nil
}

var otoCtx *oto.Context // keep the device context alive for the whole run
