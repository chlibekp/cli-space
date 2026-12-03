//go:build noaudio || !(darwin || windows || linux)

package main

import "errors"

func startAudioBackend(s *Synth) (func(), error) {
	return nil, errors.New("built without audio")
}
