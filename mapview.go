package main

import (
	"fmt"
	"math"
)

type mapLabel struct {
	x, y float64
	text string
	c    [3]uint8
	prio int
}

var mapLabels []mapLabel

func orbitPeriodDays(b *Body) float64 {
	o := &b.Orbit
	switch o.Kind {
	case OKepler:
		return 360 / o.Rate[3] * 36525
	case OLunar:
		return 27.321661
	case OCircular:
		return math.Abs(o.Period)
	}
	return 0
}

func (g *Game) renderMap() {
	r := g.R
	r.setupCamera()
	s := g.Ship
	sys := s.Sys
	mapLabels = mapLabels[:0]
	for i := range r.FB {
		r.FB[i] = Col{0.001, 0.002, 0.006}
		r.Depth[i] = math.Inf(1)
	}
	var c Vec3
	cname := "ship"
	switch g.MapCenter {
	case 1:
		c = sys.Star.Pos
		cname = sys.Star.Name
	case 2:
		if g.Target != nil && g.Target.Sys == sys {
			c = g.Target.Pos
			cname = g.Target.Name
		} else {
			c = s.Pos()
		}
	default:
		c = s.Pos()
	}
	// default zoom frames the outermost planet of the system
	maxR := 0.0
	for _, b := range sys.Bodies {
		if b.Parent == sys.Star && (b.Kind == KPlanet || b.Kind == KDwarf) {
			maxR = math.Max(maxR, b.Pos.Sub(sys.Star.Pos).Len())
		}
	}
	span := 80 * AU
	if maxR > 0 {
		span = math.Max(maxR*2.6, 0.05*AU)
	}
	kpp := span / float64(r.W) * g.MapZoom
	cx, cy := float64(r.W)/2, float64(r.H)/2
	proj := func(p Vec3) (float64, float64) {
		return cx + (p.X-c.X)/kpp, cy - (p.Y-c.Y)/kpp/r.Aspect
	}
	// distance rings around the star (AU)
	for _, au := range []float64{0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 100} {
		rp := au * AU / kpp
		if rp < 4 || rp > float64(r.W)*2 {
			continue
		}
		g.mapCircle(sys.Star.Pos, au*AU, proj, Col{0.004, 0.012, 0.02})
		x, y := proj(sys.Star.Pos.Add(V(au*AU, 0, 0)))
		mapLabels = append(mapLabels, mapLabel{x + 1, y, fmt.Sprintf("%g AU", au), [3]uint8{50, 80, 100}, 0})
	}
	for _, b := range sys.Bodies {
		if b.Kind == KCity || b.Parent == nil {
			continue
		}
		P := orbitPeriodDays(b)
		rad := b.Pos.Sub(b.Parent.Pos).Len()
		if P <= 0 || rad/kpp < 3 {
			continue
		}
		col := Col{0.03, 0.08, 0.12}
		if b.Kind == KMoon {
			col = Col{0.02, 0.05, 0.06}
		}
		if b.Kind == KStation {
			col = Col{0.06, 0.04, 0.02}
		}
		if b == g.Target {
			col = Col{0.15, 0.1, 0.02}
		}
		const n = 160
		var px, py float64
		for k := 0; k <= n; k++ {
			t := g.SimT + float64(k)/n*P*86400
			p := b.Parent.Pos.Add(b.relPos(t))
			x, y := proj(p)
			if k > 0 {
				r.line(px, py, x, y, col)
			}
			px, py = x, y
		}
	}
	for _, b := range sys.Bodies {
		if b.Kind == KCity {
			continue
		}
		x, y := proj(b.Pos)
		rp := math.Max(0.6, b.Radius/kpp)
		var col Col
		switch b.Kind {
		case KStar:
			col = Blackbody(b.Temp).Mul(3)
			rp = math.Max(rp, 1.5)
		case KStation:
			col = RGB(1, 0.6, 0.2)
		default:
			sm := surfaceSample(b, V(1, 0, 0), 1, g.SimT, 1)
			col = sm.Albedo.Mul(1.2).Lerp(RGB(1, 1, 1), 0.2)
			if b.Kind == KPlanet || b.Kind == KDwarf {
				rp = math.Max(rp, 1.2)
			}
		}
		r.disc(x, y, rp, col)
		// label if the orbit is resolved
		orbitPx := 1e9
		if b.Parent != nil {
			orbitPx = b.Pos.Sub(b.Parent.Pos).Len() / kpp
		}
		prio := 0
		switch b.Kind {
		case KStar:
			prio = 5
		case KPlanet, KDwarf:
			prio = 4
		case KMoon:
			prio = 2
		case KStation:
			prio = 1
		}
		if b == g.Target {
			prio = 9
		}
		if orbitPx > 12 || b == g.Target || b.Kind == KStar {
			lc := cLabel
			if b == g.Target {
				lc = cTarget
			}
			mapLabels = append(mapLabels, mapLabel{x + rp + 1, y, b.Name, lc, prio})
		}
	}
	// other star systems at large scales
	if kpp*float64(r.W) > 0.05*LY {
		here := sys.Pos.Add(c)
		for _, o := range g.U.Systems {
			if o == sys {
				continue
			}
			p := o.Pos.Add(o.Star.Pos).Sub(here).Add(c)
			x, y := proj(p)
			r.disc(x, y, 1, Blackbody(o.Star.Temp).Mul(2))
			lc := [3]uint8{255, 230, 170}
			if g.Target != nil && g.Target.Sys == o {
				lc = cTarget
			}
			mapLabels = append(mapLabels, mapLabel{x + 2, y, fmt.Sprintf("%s (%.1f ly)", o.Name, o.Pos.Sub(sys.Pos).Len()/LY), lc, 3})
		}
		// show Sol from outside
	}
	// ship
	x, y := proj(s.Pos())
	f := s.Q.Fwd()
	r.line(x, y, x+f.X*4, y-f.Y*4/r.Aspect, Col{0.2, 1.5, 0.6})
	r.disc(x, y, 1.2, RGB(0.3, 3, 1))
	mapLabels = append(mapLabels, mapLabel{x + 2, y + 2, "YOU", cGood, 10})
	g.mapScale = kpp
	g.mapCenterName = cname
}

func (g *Game) drawMapLabels() {
	ov := g.Ov
	// highest priority first
	for p := 10; p >= 0; p-- {
		for _, l := range mapLabels {
			if l.prio != p {
				continue
			}
			x, y := g.toCell(l.x, l.y)
			if x < 0 || y < 0 || x >= g.T.Cols || y >= g.T.Rows {
				continue
			}
			if !g.free(x, y, len([]rune(l.text))) {
				continue
			}
			ov.Text(x, y, l.text, l.c)
		}
	}
	cell := g.mapScale * float64(g.R.W) / float64(g.T.Cols)
	hdr := fmt.Sprintf(" SYSTEM MAP · %s · 1 cell ≈ %s · centre: %s · +/- zoom · Y re-centre · Tab close ", g.Ship.Sys.Name, fmtDist(cell), g.mapCenterName)
	x := (g.T.Cols - len([]rune(hdr))) / 2
	ov.Fill(x, 6, x+len([]rune(hdr)), 7, cPanel)
	ov.Text(x, 6, hdr, cHUD)
}

func (r *Renderer) line(x0, y0, x1, y1 float64, c Col) {
	dx, dy := x1-x0, y1-y0
	n := int(math.Max(math.Abs(dx), math.Abs(dy))) + 1
	if n > 4000 {
		return
	}
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		x, y := int(x0+dx*t), int(y0+dy*t)
		if x >= 0 && y >= 0 && x < r.W && y < r.H {
			r.FB[y*r.W+x] = r.FB[y*r.W+x].Add(c)
		}
	}
}

func (r *Renderer) disc(x, y, rad float64, c Col) {
	ry := rad / r.Aspect
	for py := int(y - ry - 1); py <= int(y+ry+1); py++ {
		for px := int(x - rad - 1); px <= int(x+rad+1); px++ {
			if px < 0 || py < 0 || px >= r.W || py >= r.H {
				continue
			}
			dx := (float64(px) + 0.5 - x) / rad
			dy := (float64(py) + 0.5 - y) / math.Max(ry, 0.5)
			if dx*dx+dy*dy <= 1.0 {
				r.FB[py*r.W+px] = c
			}
		}
	}
}

func (g *Game) mapCircle(center Vec3, rad float64, proj func(Vec3) (float64, float64), c Col) {
	const n = 180
	var px, py float64
	for k := 0; k <= n; k++ {
		a := float64(k) / n * 2 * math.Pi
		x, y := proj(center.Add(V(math.Cos(a)*rad, math.Sin(a)*rad, 0)))
		if k > 0 {
			g.R.line(px, py, x, y, c)
		}
		px, py = x, y
	}
}
