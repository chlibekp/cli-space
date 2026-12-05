package main

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------
// Landing aids: radar altimeter, vertical speed, tapes and ground proximity
// warnings for flight close to a solid surface.

// GPWS states
const (
	gpwsNone = iota
	gpwsSafe
	gpwsSink
	gpwsPull
)

type landInfo struct {
	ok      bool
	agl     float64 // m above the ground or roof below
	roof    float64 // height of the roof/tree below (m), 0 over open ground
	vs      float64 // vertical speed, m/s (+ up)
	gs      float64 // ground speed, m/s
	tti     float64 // time to impact at the current sink rate (s), Inf if climbing
	state   int
	callout string
}

// roofBelow returns the height of the building or tree directly below a point
// (world position relative to the body centre, km), 0 over open ground.
func (gc *groundCtx) roofBelow(pw Vec3) float64 {
	_, top := gc.groundAndTop(pw)
	return top
}

// groundAndTop returns the ground height and the height of whatever stands on
// it (building, tree) at a point (m; both the ground over open ground).
func (gc *groundCtx) groundAndTop(pw Vec3) (float64, float64) {
	if gc == nil || !gc.on3D || gc.blk == nil {
		if gc != nil && gc.b != nil {
			h := gc.b.terrainAt(pw.Norm()) * 1000
			return h, h
		}
		return 0, 0
	}
	d := pw.Sub(gc.G).Mul(1000)
	e, n := d.Dot(gc.E), d.Dot(gc.N)
	X := gc.X0 + gc.cr*gc.sx*e - gc.sr*n
	Y := gc.Y0 + gc.sr*gc.sx*e + gc.cr*n
	i, j := int(math.Floor(X/gB)), int(math.Floor(Y/gB))
	ground := gc.terr(X, Y, 2)
	bk := gc.block(i, j)
	if bk == nil || bk.maxH <= 0 {
		return ground, ground
	}
	var ry gRay
	ry.ox, ry.oy = X, Y
	ry.set(0, 0, -1)
	top := ground + 400.0
	var h gHit
	if gc.hitBlock(i, j, bk, &ry, top, 400, false, &h) {
		return ground, max(ground, top-h.t)
	}
	return ground, ground
}

func (g *Game) landingInfo() landInfo {
	var li landInfo
	s := g.Ship
	b := s.Ref
	if b == nil || !b.Solid() || b.Kind == KStar || s.QS != QIdle {
		return li
	}
	alt := s.Altitude() * 1000
	if alt > 30000 {
		return li
	}
	li.ok = true
	up := s.Rel.Norm()
	v := s.RelVel.Sub(s.airVel()).Mul(1000)
	li.vs = v.Dot(up)
	li.gs = v.Sub(up.Mul(li.vs)).Len()
	li.roof = b.terrainAt(s.Rel) * 1000
	if gc := curGround; gc != nil && gc.b == b {
		li.roof = gc.roofBelow(s.Rel)
	}
	li.agl = max(0, alt-li.roof)
	if s.Landed {
		li.agl, li.vs, li.gs = 0, 0, 0
	}
	li.tti = math.Inf(1)
	if li.vs < -0.3 {
		li.tti = li.agl / -li.vs
	}
	switch {
	case s.Landed:
	case li.vs < -8 && li.tti < 5 && li.agl < 3000:
		li.state, li.callout = gpwsPull, "PULL UP"
	case li.vs < -5 && li.tti < 14 && li.agl < 3000:
		li.state, li.callout = gpwsSink, "SINK RATE"
	case li.agl < 60 && li.vs > -5 && li.vs < 0.5 && li.gs < 30:
		li.state = gpwsSafe
	}
	return li
}

// drawLandingHUD draws the altitude and vertical speed tapes near the centre.
func (g *Game) drawLandingHUD(li landInfo) {
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	if W < 70 || H < 22 {
		return
	}
	cx, cy := W/2, H/2
	half := clampI(H/5, 5, 9)
	ax := cx + clampI(W/5, 16, 34)
	vx := cx - clampI(W/5, 16, 34)
	dim := cDim
	put := func(x, y int, s string, c [3]uint8) {
		for _, ch := range s {
			if x >= 0 && x < W && y >= 0 && y < H {
				ov.Set(x, y, ch, c)
			}
			x++
		}
	}
	// --- altitude tape (radar altitude)
	alt := li.agl
	steps := []float64{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000}
	span := max(alt*0.7, 25)
	st := steps[len(steps)-1]
	for _, s := range steps {
		if s*float64(half) >= span {
			st = s
			break
		}
	}
	for k := -half; k <= half; k++ {
		if alt+float64(-k)*st < -st*0.5 {
			continue
		}
		ov.Set(ax, cy+k, '│', dim)
	}
	lo := math.Floor((alt-st*float64(half))/st) * st
	for v := lo; v <= alt+st*float64(half)+0.5; v += st {
		if v < 0 {
			continue
		}
		y := cy - int(math.Round((v-alt)/st))
		if y < cy-half || y > cy+half {
			continue
		}
		if v == 0 {
			put(ax, y, "┤▓▓▓ GND", cWarn)
			continue
		}
		ov.Set(ax, y, '┤', cHUD)
		if int(math.Round(v/st))%2 == 0 {
			put(ax+2, y, fmtAlt(v), dim)
		}
	}
	// readout box
	ac := cHUD
	if li.state == gpwsPull {
		ac = cBad
	} else if li.state == gpwsSink {
		ac = cWarn
	}
	lab := fmt.Sprintf("◀%7s", fmtAlt(alt))
	put(ax+1, cy, lab, ac)
	for i := 0; i < len([]rune(lab)); i++ {
		ov.SetBG(ax+1+i, cy, [3]uint8{4, 14, 26})
	}
	put(ax-1, cy-half-1, "RADAR ALT", dim)
	if li.roof > 0.5 {
		put(ax-1, cy+half+1, fmt.Sprintf("ROOF %3.0f m", li.roof), dim)
	}

	// --- vertical speed indicator
	vsMax := 60.0
	pos := func(v float64) int {
		f := math.Copysign(math.Sqrt(min(math.Abs(v)/vsMax, 1)), v)
		return cy - int(math.Round(f*float64(half)))
	}
	for k := -half; k <= half; k++ {
		ov.Set(vx, cy+k, '│', dim)
	}
	for _, v := range []float64{-50, -20, -5, 0, 5, 20, 50} {
		y := pos(v)
		ov.Set(vx, y, '├', dim)
		if v != 0 {
			put(vx-4, y, fmt.Sprintf("%3.0f", math.Abs(v)), dim)
		}
	}
	vc := cGood
	switch {
	case li.vs < -12:
		vc = cBad
	case li.vs < -5:
		vc = cWarn
	}
	py := pos(li.vs)
	for y := min(py, cy); y <= max(py, cy); y++ {
		ov.Set(vx+1, y, '█', vc)
	}
	arrow := "▲"
	if li.vs < 0 {
		arrow = "▼"
	}
	vl := fmt.Sprintf("%s %5.1f m/s", arrow, math.Abs(li.vs))
	put(vx-len([]rune(vl))-1+2, cy+half+1, vl, vc)
	put(vx-4, cy-half-1, "V/S", dim)

	// --- status line under the reticle
	line := fmt.Sprintf("GS %s", fmtGS(li.gs))
	if !math.IsInf(li.tti, 1) && li.tti < 600 {
		line += fmt.Sprintf("   IMPACT %s", fmtDur(li.tti))
	}
	put(cx-len([]rune(line))/2, cy+half+2, line, dim)

	// --- warnings
	blink := math.Mod(g.R.T*2, 1) < 0.6
	switch li.state {
	case gpwsPull:
		if blink {
			msg := "▲ PULL UP ▲"
			put(cx-len([]rune(msg))/2, cy-half-2, msg, cBad)
		}
	case gpwsSink:
		msg := "SINK RATE"
		put(cx-len(msg)/2, cy-half-2, msg, cWarn)
	case gpwsSafe:
		msg := "DESCENT RATE GOOD — touchdown under 5 m/s"
		put(cx-len([]rune(msg))/2, cy-half-2, msg, cGood)
	}
}

func fmtAlt(m float64) string {
	switch {
	case m < 1000:
		return fmt.Sprintf("%.0f m", m)
	case m < 10000:
		return fmt.Sprintf("%.2f km", m/1000)
	}
	return fmt.Sprintf("%.1f km", m/1000)
}

func fmtGS(ms float64) string {
	if ms < 1000 {
		return fmt.Sprintf("%.0f m/s", ms)
	}
	return fmt.Sprintf("%.2f km/s", ms/1000)
}
