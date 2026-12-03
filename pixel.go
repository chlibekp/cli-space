package main

// Native pixel output: the rendered HDR image is tone mapped straight to
// RGBA pixels (no character cells), and the HUD overlay is composited on top
// as translucent glass panels with anti-aliased text. The window does the
// same on the GPU; this software path is used for -shot PNGs.

import (
	"image"
	"image/color"
	"image/draw"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// panelAlpha is the opacity of HUD panel backgrounds over the 3D picture.
const panelAlpha = 0.74

// tonemapRGBA converts the HDR framebuffer to 8-bit RGBA (alpha 255).
func tonemapRGBA(fb []Col, w, h int, dst []byte) { Post.postRGBA(fb, w, h, dst) }

func tonemapPlain(fb []Col, w, h int, dst []byte) {
	var wg sync.WaitGroup
	n := 8
	for k := 0; k < n; k++ {
		y0, y1 := h*k/n, h*(k+1)/n
		wg.Add(1)
		go func() {
			defer wg.Done()
			for y := y0; y < y1; y++ {
				o := y * w
				for x := 0; x < w; x++ {
					c := Tonemap(fb[o+x])
					p := dst[(o+x)*4 : (o+x)*4+4 : (o+x)*4+4]
					p[0], p[1], p[2], p[3] = c[0], c[1], c[2], 255
				}
			}
		}()
	}
	wg.Wait()
}

// overlayLayer fills a 2x12-per-cell RGBA layer with the overlay's panel
// backgrounds (translucent) and block glyphs (opaque). Text glyphs are drawn
// separately. Premultiplied alpha.
func overlayLayer(ov *Overlay, pix []byte) {
	lw := ov.W * 2
	for i := range pix {
		pix[i] = 0
	}
	for y := 0; y < ov.H; y++ {
		for x := 0; x < ov.W; x++ {
			c := &ov.Cells[y*ov.W+x]
			if c.Ch == 0 && !c.HasBG {
				continue
			}
			m, isBlock := blockGrid[c.Ch]
			if !isBlock || c.Ch == ' ' {
				m = 0
			}
			if m == 0 && !c.HasBG {
				continue
			}
			ba := float64(panelAlpha)
			if !c.HasBG {
				ba = 0
			}
			for r := 0; r < 12; r++ {
				o := ((y*12+r)*lw + x*2) * 4
				for k := 0; k < 2; k++ {
					p := pix[o+k*4 : o+k*4+4 : o+k*4+4]
					if m&(1<<(r*2+k)) != 0 {
						p[0], p[1], p[2], p[3] = c.FG[0], c.FG[1], c.FG[2], 255
					} else if ba > 0 {
						p[0], p[1], p[2], p[3] = uint8(float64(c.BG[0])*ba), uint8(float64(c.BG[1])*ba), uint8(float64(c.BG[2])*ba), uint8(255*ba)
					}
				}
			}
		}
	}
}

// isTextGlyph reports whether a cell's character is drawn with the font (or
// as a procedural line glyph) rather than as a block pattern.
func isTextGlyph(r rune) bool {
	if r == 0 || r == ' ' {
		return false
	}
	_, isBlock := blockGrid[r]
	return !isBlock
}

// composeShot builds the final PNG image for -shot in native mode: the scene
// scaled to the output size plus the HUD.
func composeShot(r *Renderer, ov *Overlay, sw, sh int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, sw, sh))
	scene := image.NewRGBA(image.Rect(0, 0, r.W, r.H))
	tonemapRGBA(r.FB, r.W, r.H, scene.Pix)
	if f := r.W / sw; f >= 2 && r.H/sh == f {
		// supersampled: average f×f blocks
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				var acc [3]int
				for j := 0; j < f; j++ {
					o := ((y*f+j)*r.W + x*f) * 4
					for i := 0; i < f; i++ {
						acc[0] += int(scene.Pix[o+i*4])
						acc[1] += int(scene.Pix[o+i*4+1])
						acc[2] += int(scene.Pix[o+i*4+2])
					}
				}
				d := img.Pix[(y*sw+x)*4:]
				n := f * f
				d[0], d[1], d[2], d[3] = uint8(acc[0]/n), uint8(acc[1]/n), uint8(acc[2]/n), 255
			}
		}
	} else if r.W == sw && r.H == sh {
		copy(img.Pix, scene.Pix)
	} else {
		for y := 0; y < sh; y++ {
			sy := min(y*r.H/sh, r.H-1)
			for x := 0; x < sw; x++ {
				sx := min(x*r.W/sw, r.W-1)
				copy(img.Pix[(y*sw+x)*4:(y*sw+x)*4+4], scene.Pix[(sy*r.W+sx)*4:])
			}
		}
	}
	if ov == nil || ov.W == 0 {
		return img
	}
	cw, ch := sw/ov.W, sh/ov.H
	ox, oy := (sw-ov.W*cw)/2, (sh-ov.H*ch)/2
	layer := make([]byte, ov.W*2*ov.H*12*4)
	overlayLayer(ov, layer)
	lw := ov.W * 2
	for y := 0; y < ov.H*ch; y++ {
		ly := y * 12 / ch
		for x := 0; x < ov.W*cw; x++ {
			lx := x * 2 / cw
			p := layer[(ly*lw+lx)*4:]
			a := int(p[3])
			if a == 0 {
				continue
			}
			d := img.Pix[((oy+y)*sw+ox+x)*4:]
			for k := 0; k < 3; k++ {
				d[k] = uint8(int(p[k]) + int(d[k])*(255-a)/255)
			}
		}
	}
	f, err := opentype.Parse(monoTTF)
	if err != nil {
		return img
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(ch) * 0.8, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return img
	}
	cell := image.NewAlpha(image.Rect(0, 0, cw, ch))
	m := face.Metrics()
	asc, desc := m.Ascent.Ceil(), m.Descent.Ceil()
	base := (ch-(asc+desc))/2 + asc
	for y := 0; y < ov.H; y++ {
		for x := 0; x < ov.W; x++ {
			c := ov.Cells[y*ov.W+x]
			if !isTextGlyph(c.Ch) {
				continue
			}
			for i := range cell.Pix {
				cell.Pix[i] = 0
			}
			if !drawSpecial(cell, c.Ch) {
				d := font.Drawer{Dst: cell, Src: image.White, Face: face, Dot: fixed.P(0, base)}
				d.DrawString(string(c.Ch))
			}
			src := image.NewUniform(color.RGBA{c.FG[0], c.FG[1], c.FG[2], 255})
			draw.DrawMask(img, image.Rect(ox+x*cw, oy+y*ch, ox+(x+1)*cw, oy+(y+1)*ch), src, image.Point{}, cell, image.Point{}, draw.Over)
		}
	}
	return img
}
