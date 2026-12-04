//go:build (darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window)

package main

import (
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUShadersParse(t *testing.T) {
	for name, src := range map[string]string{"scene": gpuSceneKage, "compose": gpuComposeKage, "bright": gpuBrightKage, "blur": gpuBlurKage, "final": gpuFinalKage, "cloud": gpuCloudKage} {
		if _, err := ebiten.NewShader([]byte(src)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
