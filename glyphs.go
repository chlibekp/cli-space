package main

import (
	_ "embed"
	"image"
)

//go:embed assets/DejaVuSansMono.ttf
var monoTTF []byte

// ---------------------------------------------------------------------------
// Procedural glyphs: box drawing and braille are drawn to fill the cell
// exactly, so lines join up between cells like in a good terminal.

// box drawing: weights for left, right, up, down (1 light, 2 heavy, 3 double)
var boxSeg = map[rune][4]uint8{
	'─': {1, 1, 0, 0}, '━': {2, 2, 0, 0}, '│': {0, 0, 1, 1}, '┃': {0, 0, 2, 2},
	'┌': {0, 1, 0, 1}, '┐': {1, 0, 0, 1}, '└': {0, 1, 1, 0}, '┘': {1, 0, 1, 0},
	'├': {0, 1, 1, 1}, '┤': {1, 0, 1, 1}, '┬': {1, 1, 0, 1}, '┴': {1, 1, 1, 0}, '┼': {1, 1, 1, 1},
	'╭': {0, 1, 0, 1}, '╮': {1, 0, 0, 1}, '╯': {1, 0, 1, 0}, '╰': {0, 1, 1, 0},
	'═': {3, 3, 0, 0}, '║': {0, 0, 3, 3}, '╔': {0, 3, 0, 3}, '╗': {3, 0, 0, 3}, '╚': {0, 3, 3, 0}, '╝': {3, 0, 3, 0},
	'╴': {1, 0, 0, 0}, '╶': {0, 1, 0, 0}, '╵': {0, 0, 1, 0}, '╷': {0, 0, 0, 1},
}

func drawSpecial(img *image.Alpha, r rune) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	fill := func(x0, y0, x1, y1 int) {
		for y := max(y0, 0); y < min(y1, h); y++ {
			for x := max(x0, 0); x < min(x1, w); x++ {
				img.Pix[y*img.Stride+x] = 255
			}
		}
	}
	t := max(1, (w+4)/8) // light line thickness
	switch {
	case r >= 0x2800 && r <= 0x28FF: // braille
		bits := int(r - 0x2800)
		pos := [8][2]int{{0, 0}, {0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {0, 3}, {1, 3}}
		d := max(1, w/4)
		for i, p := range pos {
			if bits&(1<<i) != 0 {
				cx := w/4 + p[0]*w/2
				cy := h/8 + p[1]*h/4
				fill(cx-d/2, cy-d/2, cx-d/2+d, cy-d/2+d)
			}
		}
		return true
	case r == '╌': // dashed light horizontal
		cy := h / 2
		for x := 0; x < w; x++ {
			if x%max(2, w/2) < max(1, w/4) {
				fill(x, cy-t/2, x+1, cy-t/2+t)
			}
		}
		return true
	case r >= 0x2589 && r <= 0x258F: // left 7/8 .. 1/8 blocks
		n := 8 - int(r-0x2588)
		fill(0, 0, (w*n+4)/8, h)
		return true
	case r == '▕':
		fill(w-max(1, w/8), 0, w, h)
		return true
	}
	seg, ok := boxSeg[r]
	if !ok {
		return false
	}
	cx, cy := w/2, h/2
	line := func(dir int, wt uint8) {
		th := t
		if wt == 2 {
			th = t * 2
		}
		offs := []int{0}
		if wt == 3 {
			offs = []int{-t, t}
		}
		for _, o := range offs {
			switch dir {
			case 0: // left
				fill(0, cy-th/2+o, cx+th-th/2, cy-th/2+o+th)
			case 1: // right
				fill(cx-th/2, cy-th/2+o, w, cy-th/2+o+th)
			case 2: // up
				fill(cx-th/2+o, 0, cx-th/2+o+th, cy+th-th/2)
			case 3: // down
				fill(cx-th/2+o, cy-th/2, cx-th/2+o+th, h)
			}
		}
	}
	for d, wt := range seg {
		if wt > 0 {
			line(d, wt)
		}
	}
	return true
}

// blockGrid maps block characters to their pixels on a 2x12 grid per cell
// (bit r*2+c), which represents every block glyph the renderer uses.
var blockGrid = map[rune]uint32{}

func init() {
	add := func(r rune, m, sx, sy int) {
		var g uint32
		for row := 0; row < 12; row++ {
			dy := row * sy / 12
			for col := 0; col < 2; col++ {
				dx := col * sx / 2
				if m&(1<<(dy*sx+dx)) != 0 {
					g |= 1 << (row*2 + col)
				}
			}
		}
		blockGrid[r] = g
	}
	for px := 0; px < numPx; px++ {
		d := pxDims[px]
		for m, gl := range glyphTab[px] {
			if gl.swap || gl.r == 0 {
				continue
			}
			if _, ok := blockGrid[gl.r]; ok {
				continue
			}
			add(gl.r, m, d[0], d[1])
		}
	}
	// lower eighths ▁..▇ and the upper eighth ▔
	for n := 1; n <= 7; n++ {
		var g uint32
		rows := (12*n + 4) / 8
		for row := 12 - rows; row < 12; row++ {
			g |= 3 << (row * 2)
		}
		blockGrid[rune(0x2580+n)] = g
	}
	blockGrid['▔'] = 3 | 3<<2
	blockGrid[' '] = 0
}
