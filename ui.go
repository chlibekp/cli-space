package main

import (
	"fmt"
	"math"
	"strings"
)

// ---------------------------------------------------------------------------
// UI drawing primitives for the systems console: framed panels, text on panel
// backgrounds, sub-cell bars, a half-block pixel canvas and a braille plotter.

var (
	uiBG     = [3]uint8{5, 11, 18}
	uiPanel  = [3]uint8{9, 19, 30}
	uiFrame  = [3]uint8{42, 86, 112}
	uiTitle  = [3]uint8{110, 215, 255}
	uiLabel  = [3]uint8{130, 160, 178}
	uiValue  = [3]uint8{232, 240, 246}
	uiDim    = [3]uint8{70, 95, 110}
	uiGood   = [3]uint8{90, 235, 140}
	uiWarn   = [3]uint8{255, 182, 60}
	uiBad    = [3]uint8{255, 75, 70}
	uiAccent = [3]uint8{255, 214, 102}
	uiSel    = [3]uint8{28, 64, 92}
	uiCyan   = [3]uint8{80, 200, 255}
	uiViolet = [3]uint8{190, 140, 255}
)

func mixC(a, b [3]uint8, t float64) [3]uint8 {
	t = clamp(t, 0, 1)
	return [3]uint8{
		uint8(float64(a[0]) + (float64(b[0])-float64(a[0]))*t),
		uint8(float64(a[1]) + (float64(b[1])-float64(a[1]))*t),
		uint8(float64(a[2]) + (float64(b[2])-float64(a[2]))*t),
	}
}

func scaleC(a [3]uint8, k float64) [3]uint8 {
	return [3]uint8{uint8(clamp(float64(a[0])*k, 0, 255)), uint8(clamp(float64(a[1])*k, 0, 255)), uint8(clamp(float64(a[2])*k, 0, 255))}
}

// heatColor maps 0..1 to a blue-green-amber-red ramp.
func heatColor(t float64) [3]uint8 {
	t = clamp(t, 0, 1)
	switch {
	case t < 0.5:
		return mixC(uiCyan, uiGood, t*2)
	case t < 0.8:
		return mixC(uiGood, uiWarn, (t-0.5)/0.3)
	default:
		return mixC(uiWarn, uiBad, (t-0.8)/0.2)
	}
}

// txt writes text with an explicit background colour.
func txt(ov *Overlay, x, y int, s string, fg, bg [3]uint8) int {
	for _, r := range s {
		if x >= 0 && y >= 0 && x < ov.W && y < ov.H {
			c := &ov.Cells[y*ov.W+x]
			c.Ch, c.FG, c.BG, c.HasBG = r, fg, bg, true
		}
		x++
	}
	return x
}

// rtxt writes right-aligned text ending at column x (exclusive).
func rtxt(ov *Overlay, x, y int, s string, fg, bg [3]uint8) {
	txt(ov, x-len([]rune(s)), y, s, fg, bg)
}

func fillRect(ov *Overlay, x0, y0, w, h int, bg [3]uint8) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			if x >= 0 && y >= 0 && x < ov.W && y < ov.H {
				c := &ov.Cells[y*ov.W+x]
				c.Ch, c.BG, c.HasBG = ' ', bg, true
			}
		}
	}
}

// box draws a framed panel with a title and returns the inner rectangle.
func box(ov *Overlay, x, y, w, h int, title string) (int, int, int, int) {
	fillRect(ov, x, y, w, h, uiPanel)
	for i := x + 1; i < x+w-1; i++ {
		txt(ov, i, y, "─", uiFrame, uiPanel)
		txt(ov, i, y+h-1, "─", uiFrame, uiPanel)
	}
	for j := y + 1; j < y+h-1; j++ {
		txt(ov, x, j, "│", uiFrame, uiPanel)
		txt(ov, x+w-1, j, "│", uiFrame, uiPanel)
	}
	txt(ov, x, y, "╭", uiFrame, uiPanel)
	txt(ov, x+w-1, y, "╮", uiFrame, uiPanel)
	txt(ov, x, y+h-1, "╰", uiFrame, uiPanel)
	txt(ov, x+w-1, y+h-1, "╯", uiFrame, uiPanel)
	if title != "" {
		t := " " + title + " "
		if len([]rune(t)) > w-4 {
			t = string([]rune(t)[:max(0, w-4)])
		}
		txt(ov, x+2, y, t, uiTitle, uiPanel)
	}
	return x + 2, y + 1, w - 4, h - 2
}

// hbar draws a horizontal bar with 1/8 cell resolution.
func hbar(ov *Overlay, x, y, w int, f float64, fg, bg [3]uint8) {
	parts := []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}
	f = clamp(f, 0, 1)
	n := f * float64(w)
	full := int(n)
	frac := int((n - float64(full)) * 8)
	track := scaleC(fg, 0.18)
	for i := 0; i < w; i++ {
		ch := ' '
		c := fg
		b := mixC(bg, track, 1)
		switch {
		case i < full:
			ch = '█'
		case i == full && frac > 0:
			ch = parts[frac]
		default:
			ch = ' '
		}
		txt(ov, x+i, y, string(ch), c, b)
	}
}

// segBar draws a segmented bar (like an LED meter) coloured by a ramp.
func segBar(ov *Overlay, x, y, w int, f float64, ramp func(float64) [3]uint8) {
	f = clamp(f, 0, 1)
	for i := 0; i < w; i++ {
		t := (float64(i) + 0.5) / float64(w)
		c := ramp(t)
		if t > f {
			c = scaleC(c, 0.2)
		}
		txt(ov, x+i, y, "▮", c, uiPanel)
	}
}

func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

func pct(f float64) string { return fmt.Sprintf("%3.0f%%", f*100) }

func fmtMW(mw float64) string {
	a := math.Abs(mw)
	switch {
	case a >= 100:
		return fmt.Sprintf("%.0f MW", mw)
	case a >= 1:
		return fmt.Sprintf("%.1f MW", mw)
	default:
		return fmt.Sprintf("%.0f kW", mw*1000)
	}
}

func fmtKN(kn float64) string {
	if kn >= 10000 {
		return fmt.Sprintf("%.1f MN", kn/1000)
	}
	return fmt.Sprintf("%.0f kN", kn)
}

func fmtKg(kg float64) string {
	if kg >= 10000 {
		return fmt.Sprintf("%.1f t", kg/1000)
	}
	return commas(kg) + " kg"
}

func fmtK(k float64) string { return fmt.Sprintf("%4.0f K", k) }

// ---------------------------------------------------------------------------
// Half-block pixel canvas (each cell = 2 vertical pixels)

type Canvas struct {
	X, Y, W, H int // cells
	Px         [][3]uint8
}

func NewCanvas(x, y, w, h int, bg [3]uint8) *Canvas {
	c := &Canvas{X: x, Y: y, W: max(w, 1), H: max(h, 1)}
	c.Px = make([][3]uint8, c.W*c.H*2)
	for i := range c.Px {
		c.Px[i] = bg
	}
	return c
}

func (c *Canvas) PW() int { return c.W }
func (c *Canvas) PH() int { return c.H * 2 }

func (c *Canvas) Set(x, y int, col [3]uint8) {
	if x < 0 || y < 0 || x >= c.W || y >= c.H*2 {
		return
	}
	c.Px[y*c.W+x] = col
}

func (c *Canvas) Get(x, y int) [3]uint8 {
	if x < 0 || y < 0 || x >= c.W || y >= c.H*2 {
		return [3]uint8{}
	}
	return c.Px[y*c.W+x]
}

func (c *Canvas) Blend(x, y int, col [3]uint8, a float64) {
	c.Set(x, y, mixC(c.Get(x, y), col, a))
}

func (c *Canvas) Add(x, y int, col [3]uint8, a float64) {
	o := c.Get(x, y)
	c.Set(x, y, [3]uint8{
		uint8(math.Min(255, float64(o[0])+float64(col[0])*a)),
		uint8(math.Min(255, float64(o[1])+float64(col[1])*a)),
		uint8(math.Min(255, float64(o[2])+float64(col[2])*a)),
	})
}

func (c *Canvas) Rect(x0, y0, x1, y1 int, col [3]uint8) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c.Set(x, y, col)
		}
	}
}

func (c *Canvas) Line(x0, y0, x1, y1 float64, col [3]uint8) {
	dx, dy := x1-x0, y1-y0
	n := int(math.Max(math.Abs(dx), math.Abs(dy))) + 1
	if n > 2000 {
		n = 2000
	}
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		c.Set(int(math.Round(x0+dx*t)), int(math.Round(y0+dy*t)), col)
	}
}

func (c *Canvas) Disc(cx, cy, r float64, col [3]uint8) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			if dx*dx+dy*dy <= r*r {
				c.Set(x, y, col)
			}
		}
	}
}

func (c *Canvas) Ring(cx, cy, r float64, col [3]uint8) {
	n := int(r*8) + 16
	for i := 0; i < n; i++ {
		a := float64(i) / float64(n) * 2 * math.Pi
		c.Set(int(cx+math.Cos(a)*r), int(cy+math.Sin(a)*r), col)
	}
}

// Tri fills a triangle (pixel coordinates).
func (c *Canvas) Tri(ax, ay, bx, by, cx, cy float64, col [3]uint8) {
	minx := int(math.Floor(math.Min(ax, math.Min(bx, cx))))
	maxx := int(math.Ceil(math.Max(ax, math.Max(bx, cx))))
	miny := int(math.Floor(math.Min(ay, math.Min(by, cy))))
	maxy := int(math.Ceil(math.Max(ay, math.Max(by, cy))))
	minx, miny = max(minx, 0), max(miny, 0)
	maxx, maxy = min(maxx, c.W-1), min(maxy, c.H*2-1)
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if math.Abs(area) < 1e-9 {
		return
	}
	for y := miny; y <= maxy; y++ {
		for x := minx; x <= maxx; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			w0 := ((bx-px)*(cy-py) - (by-py)*(cx-px)) / area
			w1 := ((cx-px)*(ay-py) - (cy-py)*(ax-px)) / area
			w2 := 1 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				c.Set(x, y, col)
			}
		}
	}
}

// Glow adds a soft radial glow.
func (c *Canvas) Glow(cx, cy, r float64, col [3]uint8, a float64) {
	for y := int(cy - r); y <= int(cy+r); y++ {
		for x := int(cx - r); x <= int(cx+r); x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Sqrt(dx*dx+dy*dy) / r
			if d < 1 {
				c.Add(x, y, col, a*(1-d)*(1-d))
			}
		}
	}
}

func (c *Canvas) Blit(ov *Overlay) {
	for cy := 0; cy < c.H; cy++ {
		for cx := 0; cx < c.W; cx++ {
			x, y := c.X+cx, c.Y+cy
			if x < 0 || y < 0 || x >= ov.W || y >= ov.H {
				continue
			}
			top := c.Px[(2*cy)*c.W+cx]
			bot := c.Px[(2*cy+1)*c.W+cx]
			cell := &ov.Cells[y*ov.W+x]
			cell.HasBG = true
			cell.BG = bot
			if top == bot {
				cell.Ch = ' '
			} else {
				cell.Ch = '▀'
				cell.FG = top
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Braille plotter (each cell = 2x4 dots)

type Braille struct {
	X, Y, W, H int
	bits       []uint8
	col        [][3]uint8
}

func NewBraille(x, y, w, h int) *Braille {
	b := &Braille{X: x, Y: y, W: max(w, 1), H: max(h, 1)}
	b.bits = make([]uint8, b.W*b.H)
	b.col = make([][3]uint8, b.W*b.H)
	return b
}

func (b *Braille) DW() int { return b.W * 2 }
func (b *Braille) DH() int { return b.H * 4 }

var brailleBit = [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

func (b *Braille) Dot(x, y int, col [3]uint8) {
	if x < 0 || y < 0 || x >= b.W*2 || y >= b.H*4 {
		return
	}
	i := (y/4)*b.W + x/2
	b.bits[i] |= brailleBit[y%4][x%2]
	b.col[i] = col
}

func (b *Braille) Line(x0, y0, x1, y1 float64, col [3]uint8) {
	dx, dy := x1-x0, y1-y0
	n := int(math.Max(math.Abs(dx), math.Abs(dy))) + 1
	if n > 4000 {
		n = 4000
	}
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		b.Dot(int(math.Round(x0+dx*t)), int(math.Round(y0+dy*t)), col)
	}
}

func (b *Braille) Circle(cx, cy, rx, ry float64, col [3]uint8, dash int) {
	n := int(math.Max(rx, ry)*6) + 24
	for i := 0; i < n; i++ {
		if dash > 0 && (i/dash)%2 == 1 {
			continue
		}
		a := float64(i) / float64(n) * 2 * math.Pi
		b.Dot(int(math.Round(cx+math.Cos(a)*rx)), int(math.Round(cy+math.Sin(a)*ry)), col)
	}
}

func (b *Braille) Blit(ov *Overlay, bg [3]uint8) {
	for cy := 0; cy < b.H; cy++ {
		for cx := 0; cx < b.W; cx++ {
			i := cy*b.W + cx
			if b.bits[i] == 0 {
				continue
			}
			txt(ov, b.X+cx, b.Y+cy, string(rune(0x2800+int(b.bits[i]))), b.col[i], bg)
		}
	}
}

// ---------------------------------------------------------------------------
// Graph: framed braille time series plot

type plotSeries struct {
	S     *Series
	Col   [3]uint8
	Name  string
	Scale float64
}

// graph draws series into the inner rectangle (x,y,w,h) with an auto range.
func graph(ov *Overlay, x, y, w, h int, unit string, series []plotSeries, fixMin, fixMax float64) {
	if w < 12 || h < 3 {
		return
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for i := 0; i < s.S.Len(); i++ {
			v := s.S.At(i) * sc1(s.Scale)
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	if !math.IsNaN(fixMin) {
		lo = math.Min(lo, fixMin)
	}
	if !math.IsNaN(fixMax) {
		hi = math.Max(hi, fixMax)
	}
	if math.IsInf(lo, 0) {
		lo, hi = 0, 1
	}
	if hi-lo < 1e-9 {
		hi = lo + 1
	}
	pad := (hi - lo) * 0.08
	if !math.IsNaN(fixMin) && lo >= fixMin {
		lo = math.Max(fixMin, lo-pad)
	} else {
		lo -= pad
	}
	hi += pad
	// axis labels
	lab := func(v float64) string {
		a := math.Abs(v)
		switch {
		case a >= 10000:
			return fmt.Sprintf("%.0fk", v/1000)
		case a >= 100:
			return fmt.Sprintf("%.0f", v)
		case a >= 10:
			return fmt.Sprintf("%.1f", v)
		default:
			return fmt.Sprintf("%.2f", v)
		}
	}
	lw := 6
	rtxt(ov, x+lw-1, y, lab(hi), uiDim, uiPanel)
	rtxt(ov, x+lw-1, y+h-1, lab(lo), uiDim, uiPanel)
	if h > 4 {
		rtxt(ov, x+lw-1, y+h/2, lab((hi+lo)/2), uiDim, uiPanel)
	}
	px := x + lw
	pw := w - lw
	for j := 0; j < h; j++ {
		txt(ov, px-1, y+j, "┤", uiFrame, uiPanel)
	}
	b := NewBraille(px, y, pw, h)
	// faint grid
	for gx := 0; gx < b.DW(); gx += 8 {
		for gy := 0; gy < b.DH(); gy += 6 {
			b.Dot(gx, gy, scaleC(uiFrame, 0.8))
		}
	}
	for _, s := range series {
		n := s.S.Len()
		if n < 2 {
			continue
		}
		var lx, ly float64
		for i := 0; i < n; i++ {
			v := s.S.At(i) * sc1(s.Scale)
			fx := float64(b.DW()-1) * float64(i+histLen-n) / float64(histLen-1)
			fy := float64(b.DH()-1) * (1 - (v-lo)/(hi-lo))
			if i > 0 {
				b.Line(lx, ly, fx, fy, s.Col)
			}
			lx, ly = fx, fy
		}
	}
	b.Blit(ov, uiPanel)
	// legend
	lx := px + 1
	for _, s := range series {
		if s.Name == "" {
			continue
		}
		lx = txt(ov, lx, y, "━ ", s.Col, uiPanel)
		lx = txt(ov, lx, y, s.Name+"  ", uiLabel, uiPanel)
	}
	rtxt(ov, x+w, y+h-1, unit+" · 2 min", uiDim, uiPanel)
}

func sc1(s float64) float64 {
	if s == 0 {
		return 1
	}
	return s
}

func padR(s string, n int) string {
	r := []rune(s)
	if len(r) >= n {
		return string(r[:n])
	}
	return s + strings.Repeat(" ", n-len(r))
}

// kvRow draws "label ........ value" across width w, shortening the label
// (never the value) when the two do not fit.
func kvRow(ov *Overlay, x, y, w int, k, v string, kc, vc [3]uint8) {
	vr := len([]rune(v))
	room := w - vr - 1
	kr := []rune(k)
	if room < 1 {
		rtxt(ov, x+w, y, v, vc, uiPanel)
		return
	}
	if len(kr) > room {
		if room > 1 {
			kr = append(kr[:room-1], '.')
		} else {
			kr = kr[:room]
		}
	}
	txt(ov, x, y, string(kr), kc, uiPanel)
	rtxt(ov, x+w, y, v, vc, uiPanel)
}
