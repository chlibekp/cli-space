package main

import (
	"math/bits"
	"os"
	"runtime"
	"strings"
	"sync"
)

// ---------------------------------------------------------------------------
// Sub-cell pixels. A terminal cell can only show two colours (foreground and
// background), but block glyphs split it into 2x2 (quadrants), 2x3 (sextants)
// or 2x4 (octants) dots. Each cell's dots are fitted with the best split
// into two colours, which gives 2-4x the pixels of plain half blocks.

const (
	PxHalf = iota // 1x2 half blocks ▀ (works everywhere)
	PxQuad        // 2x2 quadrants ▚ (Unicode 1.1, all fonts)
	PxSext        // 2x3 sextants (Unicode 13: drawn built in by kitty, WezTerm, Ghostty, foot)
	PxOct         // 2x4 octants (Unicode 16: very recent terminals only)
	numPx
)

var pxNames = []string{"1×2 half blocks", "2×2 quadrants", "2×3 sextants", "2×4 octants"}
var pxDims = [numPx][2]int{{1, 2}, {2, 2}, {2, 3}, {2, 4}}

// cellAspect is the height/width ratio of a terminal cell.
const cellAspect = 2.0

// PixelDims returns the pixels per cell (x, y) for the current settings.
func (t *Term) PixelDims() (int, int) {
	if t.Mode == ModeASCII || t.Mode == ModeMono {
		return 1, 1
	}
	d := pxDims[clampI(t.Px, 0, numPx-1)]
	return d[0], d[1]
}

// detectPx picks the densest mode the terminal is known to draw well.
func detectPx() int {
	tp := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	term := strings.ToLower(os.Getenv("TERM"))
	switch {
	case os.Getenv("KITTY_WINDOW_ID") != "", strings.Contains(term, "kitty"),
		tp == "wezterm", tp == "ghostty", strings.Contains(term, "ghostty"),
		strings.HasPrefix(term, "foot"):
		return PxSext
	}
	return PxQuad
}

func parsePx(s string) (int, bool) {
	switch strings.ToLower(s) {
	case "", "auto":
		return detectPx(), true
	case "1", "half", "1x2":
		return PxHalf, true
	case "2", "quad", "2x2":
		return PxQuad, true
	case "3", "sext", "sextant", "2x3":
		return PxSext, true
	case "4", "oct", "octant", "2x4":
		return PxOct, true
	}
	return 0, false
}

var quadRunes = [16]rune{' ', '▘', '▝', '▀', '▖', '▌', '▞', '▛', '▗', '▚', '▐', '▜', '▄', '▙', '▟', '█'}

// glyph tables: rune for a dot mask (bit i = dot i, row-major); swap means
// the rune draws the complement, so foreground and background trade places.
type glyph struct {
	r    rune
	swap bool
}

var glyphTab [numPx][]glyph

func init() {
	// half blocks: dot 0 top, dot 1 bottom
	glyphTab[PxHalf] = []glyph{{' ', false}, {'▀', false}, {'▄', false}, {'█', false}}
	q := make([]glyph, 16)
	for m := range q {
		q[m] = glyph{quadRunes[m], false}
	}
	glyphTab[PxQuad] = q
	// sextants: U+1FB00.. in mask order, skipping the two half blocks
	s := make([]glyph, 64)
	for m := range s {
		switch m {
		case 0:
			s[m] = glyph{' ', false}
		case 63:
			s[m] = glyph{'█', false}
		case 21:
			s[m] = glyph{'▌', false}
		case 42:
			s[m] = glyph{'▐', false}
		default:
			i := m - 1
			if m > 21 {
				i--
			}
			if m > 42 {
				i--
			}
			s[m] = glyph{rune(0x1FB00 + i), false}
		}
	}
	glyphTab[PxSext] = s
	// octants: U+1CD00.. in mask order, skipping the 26 patterns that already
	// exist elsewhere. Of those, use the well-known block elements and draw
	// the rest as the complement with the colours swapped.
	o := make([]glyph, 256)
	direct := map[int]rune{0: ' ', 255: '█', 0xC0: '▂', 0xFC: '▆'}
	expand := func(qm int) int { // quadrant mask -> octant mask
		m := 0
		if qm&1 != 0 {
			m |= 0x05
		}
		if qm&2 != 0 {
			m |= 0x0A
		}
		if qm&4 != 0 {
			m |= 0x50
		}
		if qm&8 != 0 {
			m |= 0xA0
		}
		return m
	}
	for qm := 1; qm < 15; qm++ {
		direct[expand(qm)] = quadRunes[qm]
	}
	excluded := map[int]bool{0x03: true, 0x3F: true, 0x01: true, 0x02: true, 0x40: true, 0x80: true, 0x14: true, 0x28: true}
	for m := range direct {
		excluded[m] = true
	}
	next := 0x1CD00
	for m := 0; m < 256; m++ {
		if excluded[m] {
			continue
		}
		o[m] = glyph{rune(next), false}
		next++
	}
	for m := 0; m < 256; m++ {
		if r, ok := direct[m]; ok {
			o[m] = glyph{r, false}
		} else if excluded[m] {
			c := 255 ^ m
			if r, ok := direct[c]; ok {
				o[m] = glyph{r, true}
			} else {
				o[m] = o[c]
				o[m].swap = true
			}
		}
	}
	glyphTab[PxOct] = o
}

// cellFit is the result of fitting one cell.
type cellFit struct {
	g      glyph
	fg, bg [3]uint8
	plain  bool // uniform: background only
}

// channel weights for the fit error (green matters most to the eye)
const wR, wG, wB = 0.9, 1.3, 0.6

// fitCell finds the 2-colour split of n dots that minimises the squared error.
// Dot 0 is always background; the remaining 2^(n-1) splits are walked in Gray
// code order so each step moves one dot between the two groups.
func fitCell(px *[8][3]float32, n int) (mask int, fg, bg [3]float32, gain float32) {
	var tw [3]float32 // weighted total
	var tu [3]float32
	for i := 0; i < n; i++ {
		tu[0] += px[i][0]
		tu[1] += px[i][1]
		tu[2] += px[i][2]
	}
	tw = [3]float32{tu[0] * wR, tu[1] * wG, tu[2] * wB}
	var sa [3]float32 // weighted sum of group A (foreground)
	na := 0
	nf := float32(n)
	base := (tw[0]*tu[0] + tw[1]*tu[1] + tw[2]*tu[2]) / nf // uniform score
	best := base
	bestMask := 0
	m := 0
	for k := 1; k < 1<<(n-1); k++ {
		b := bits.TrailingZeros(uint(k)) + 1
		p := &px[b]
		if m&(1<<b) == 0 {
			m |= 1 << b
			sa[0] += p[0]
			sa[1] += p[1]
			sa[2] += p[2]
			na++
		} else {
			m &^= 1 << b
			sa[0] -= p[0]
			sa[1] -= p[1]
			sa[2] -= p[2]
			na--
		}
		// score = sum over groups of |S|^2/n (weighted); higher is better
		sb0, sb1, sb2 := tu[0]-sa[0], tu[1]-sa[1], tu[2]-sa[2]
		fa := float32(na)
		fb := nf - fa
		sc := (wR*sa[0]*sa[0]+wG*sa[1]*sa[1]+wB*sa[2]*sa[2])/fa + (wR*sb0*sb0+wG*sb1*sb1+wB*sb2*sb2)/fb
		if sc > best {
			best, bestMask = sc, m
		}
	}
	gain = best - base
	if bestMask == 0 {
		mean := [3]float32{tu[0] / nf, tu[1] / nf, tu[2] / nf}
		return 0, mean, mean, 0
	}
	var a [3]float32
	c := 0
	for i := 0; i < n; i++ {
		if bestMask&(1<<i) != 0 {
			a[0] += px[i][0]
			a[1] += px[i][1]
			a[2] += px[i][2]
			c++
		}
	}
	fc := float32(c)
	fg = [3]float32{a[0] / fc, a[1] / fc, a[2] / fc}
	r := nf - fc
	bg = [3]float32{(tu[0] - a[0]) / r, (tu[1] - a[1]) / r, (tu[2] - a[2]) / r}
	return bestMask, fg, bg, gain
}

func to8(c [3]float32) [3]uint8 {
	return [3]uint8{uint8(c[0] + 0.5), uint8(c[1] + 0.5), uint8(c[2] + 0.5)}
}

// fitCells fits every cell of the framebuffer (in parallel).
func (t *Term) fitCells(fb []Col, w, h, sx, sy int) []cellFit {
	cols, rows := t.Cols, t.Rows
	if cap(t.fits) < cols*rows {
		t.fits = make([]cellFit, cols*rows)
	}
	fits := t.fits[:cols*rows]
	px := clampI(t.Px, 0, numPx-1)
	tab := glyphTab[px]
	n := sx * sy
	// minimum improvement over a flat colour before a glyph is used (about
	// 3 levels rms), which keeps smooth areas quiet and the output small
	thr := float32(n) * 9 * (wR + wG + wB)
	workers := runtime.NumCPU()
	var wg sync.WaitGroup
	chunk := (rows + workers*2 - 1) / (workers * 2)
	for y0 := 0; y0 < rows; y0 += chunk {
		y1 := min(y0+chunk, rows)
		wg.Add(1)
		go func(y0, y1 int) {
			defer wg.Done()
			var dots [8][3]float32
			for y := y0; y < y1; y++ {
				for x := 0; x < cols; x++ {
					for j := 0; j < sy; j++ {
						for i := 0; i < sx; i++ {
							X, Y := x*sx+i, y*sy+j
							var c [3]uint8
							if X < w && Y < h {
								c = Tonemap(fb[Y*w+X])
							}
							dots[j*sx+i] = [3]float32{float32(c[0]), float32(c[1]), float32(c[2])}
						}
					}
					f := &fits[y*cols+x]
					mask, fg, bg, gain := fitCell(&dots, n)
					if mask == 0 || gain < thr {
						var s [3]float32
						for i := 0; i < n; i++ {
							s[0] += dots[i][0]
							s[1] += dots[i][1]
							s[2] += dots[i][2]
						}
						fn := float32(n)
						*f = cellFit{plain: true, bg: to8([3]float32{s[0] / fn, s[1] / fn, s[2] / fn})}
						continue
					}
					g := tab[mask]
					if g.swap {
						fg, bg = bg, fg
					}
					*f = cellFit{g: g, fg: to8(fg), bg: to8(bg)}
				}
			}
		}(y0, y1)
	}
	wg.Wait()
	return fits
}
