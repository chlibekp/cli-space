package main

import "math"

// City building shapes and facade shading.
//
// Each lot of a city block becomes a few convex parts: stacked boxes for
// setbacks, tiered towers with chamfered corners and spires, gabled houses
// and barns, low-pitched warehouse roofs, and rooftop plant rooms and water
// tanks. Parts are intersected analytically (Cyrus-Beck clipping against up
// to ten planes), so shadows and reflections see the same shapes.

const (
	pBox      uint8 = iota
	pGableX         // ridge along X
	pGableY         // ridge along Y
	pChamfer        // box with 45° cut corners
	pSpire          // thin mast with an aviation light
	pRoofUnit       // rooftop plant / water tank (box)
)

type gPart struct {
	kind           uint8
	x0, y0, x1, y1 float64
	z0, z1         float64 // walls from z0 to z1
	rh             float64 // gable roof height above z1
	ch             float64 // chamfer size
	tile           uint8   // roof covering: 0 flat, 1 tiles, 2 slate, 3 metal
}

type gParts struct {
	p [8]gPart
	n int
}

func (ps *gParts) add(p gPart) {
	if ps.n < len(ps.p) {
		ps.p[ps.n] = p
		ps.n++
	}
}

// lotParts builds the parts of one lot. (x0..y1, ht) is the lot's footprint
// and nominal height as chosen by the block layout.
func lotParts(kind uint8, x0, y0, x1, y1, ht float64, ls uint32, tower bool, ps *gParts) {
	ps.n = 0
	r := func(k uint) float64 { return hashf(ls >> k) }
	w, d := x1-x0, y1-y0
	switch {
	case tower:
		// three tiers, chamfered half the time, often a spire
		k := pBox
		ch := 0.0
		if r(3) < 0.5 {
			k, ch = pChamfer, math.Min(w, d)*0.18
		}
		h1, h2 := ht*(0.5+0.1*r(5)), ht*(0.8+0.08*r(7))
		ps.add(gPart{kind: k, x0: x0, y0: y0, x1: x1, y1: y1, z1: h1, ch: ch})
		i2 := math.Min(w, d) * 0.1
		ps.add(gPart{kind: k, x0: x0 + i2, y0: y0 + i2, x1: x1 - i2, y1: y1 - i2, z0: h1, z1: h2, ch: ch * 0.8})
		i3 := math.Min(w, d) * 0.22
		ps.add(gPart{kind: k, x0: x0 + i3, y0: y0 + i3, x1: x1 - i3, y1: y1 - i3, z0: h2, z1: ht, ch: ch * 0.6})
		cx, cy := (x0+x1)/2, (y0+y1)/2
		ps.add(gPart{kind: pRoofUnit, x0: cx - 4, y0: cy - 3, x1: cx + 4, y1: cy + 3, z0: ht, z1: ht + 4})
		if r(9) < 0.6 {
			sh := 15 + 35*r(11)
			ps.add(gPart{kind: pSpire, x0: cx - 0.4, y0: cy - 0.4, x1: cx + 0.4, y1: cy + 0.4, z0: ht + 4, z1: ht + 4 + sh})
		}
	case kind == luDense || kind == luMid:
		if ht > 22 && r(3) < 0.55 {
			// setback: the top floors step in
			hb := math.Round(ht*(0.6+0.15*r(5))/3.3) * 3.3
			ps.add(gPart{x0: x0, y0: y0, x1: x1, y1: y1, z1: hb})
			in := 2 + 2*r(7)
			ps.add(gPart{x0: x0 + in, y0: y0 + in, x1: x1 - in, y1: y1 - in, z0: hb, z1: ht})
		} else if kind == luMid && r(13) < 0.3 && w < 26 && d < 26 {
			// older mid-rise with a pitched roof
			k := pGableY
			if w > d {
				k = pGableX
			}
			ps.add(gPart{kind: k, x0: x0, y0: y0, x1: x1, y1: y1, z1: ht, rh: math.Min(w, d) * 0.32, tile: uint8(1 + (ls>>17)%2)})
			return
		} else {
			ps.add(gPart{x0: x0, y0: y0, x1: x1, y1: y1, z1: ht})
		}
		// rooftop plant room and sometimes a water tank
		if w > 10 && d > 10 {
			ux := x0 + 2 + (w-9)*r(15)
			uy := y0 + 2 + (d-8)*r(17)
			ps.add(gPart{kind: pRoofUnit, x0: ux, y0: uy, x1: ux + 5, y1: uy + 4, z0: ht, z1: ht + 2.6 + 1.5*r(19)})
			if r(21) < 0.35 {
				tx := x0 + 2 + (w-6)*r(23)
				ty := y0 + 2 + (d-6)*r(25)
				ps.add(gPart{kind: pRoofUnit, x0: tx, y0: ty, x1: tx + 2.6, y1: ty + 2.6, z0: ht + 1.5, z1: ht + 4.5})
			}
		}
	case kind == luSuburb:
		// house: walls plus a tiled gable roof (with eaves), sometimes a garage
		k := pGableY
		if w > d {
			k = pGableX
		}
		ps.add(gPart{x0: x0, y0: y0, x1: x1, y1: y1, z1: ht - 2.2})
		ov := 0.45
		ps.add(gPart{kind: k, x0: x0 - ov, y0: y0 - ov, x1: x1 + ov, y1: y1 + ov, z0: ht - 2.2, z1: ht - 2.2, rh: 2.2 + 1.3*r(5), tile: uint8(1 + (ls>>9)%3)})
		if r(11) < 0.5 {
			gx := x1 + 0.3
			if r(13) < 0.5 {
				gx = x0 - 3.5
			}
			ps.add(gPart{x0: gx, y0: y0 + 1, x1: gx + 3.2, y1: y0 + 6.5, z1: 2.7})
		}
	case kind == luIndustrial:
		if r(3) < 0.5 {
			k := pGableY
			if w > d {
				k = pGableX
			}
			ps.add(gPart{kind: k, x0: x0, y0: y0, x1: x1, y1: y1, z1: ht, rh: math.Min(w, d) * 0.1, tile: 3})
		} else {
			ps.add(gPart{x0: x0, y0: y0, x1: x1, y1: y1, z1: ht})
			for k := 0; k < 3; k++ {
				ux := x0 + 3 + (w-8)*r(uint(5+2*k))
				uy := y0 + 3 + (d-8)*r(uint(6+2*k))
				ps.add(gPart{kind: pRoofUnit, x0: ux, y0: uy, x1: ux + 3, y1: uy + 3, z0: ht, z1: ht + 1.5 + 2*r(uint(12+k))})
			}
		}
	default: // rural farmhouse / barn
		k := pGableY
		if w > d {
			k = pGableX
		}
		ps.add(gPart{x0: x0, y0: y0, x1: x1, y1: y1, z1: ht - 3})
		ps.add(gPart{kind: k, x0: x0 - 0.4, y0: y0 - 0.4, x1: x1 + 0.4, y1: y1 + 0.4, z0: ht - 3, z1: ht - 3, rh: 3, tile: uint8(1 + (ls>>9)%3)})
	}
}

func (p *gPart) top() float64 {
	if p.kind == pGableX || p.kind == pGableY {
		return p.z1 + p.rh
	}
	return p.z1
}

type gPlane struct {
	nx, ny, nz, d float64
	face          int8
}

// convex clips the ray against planes (inside: n·p <= d) and returns the
// entry distance, the entry plane's index and whether it hit.
func (ry *gRay) convex(oh float64, pl []gPlane) (float64, int, bool) {
	tn, tf := -1e30, 1e30
	ent := -1
	for k := range pl {
		p := &pl[k]
		den := p.nx*ry.vx + p.ny*ry.vy + p.nz*ry.vh
		num := p.d - (p.nx*ry.ox + p.ny*ry.oy + p.nz*oh)
		if den == 0 {
			if num < 0 {
				return 0, 0, false
			}
			continue
		}
		t := num / den
		if den < 0 {
			if t > tn {
				tn, ent = t, k
			}
		} else if t < tf {
			tf = t
		}
		if tn > tf {
			return 0, 0, false
		}
	}
	if tf < 0 || ent < 0 {
		return 0, 0, false
	}
	return tn, ent, true
}

// hitPart intersects one part; returns distance, face (0/1 walls, 2 flat
// roof, 3 sloped roof) and the local normal.
func (ry *gRay) hitPart(oh float64, p *gPart) (float64, int8, Vec3, bool) {
	switch p.kind {
	case pBox, pRoofUnit, pSpire:
		if p.z0 == 0 {
			t, f, ok := ry.box(oh, p.x0, p.y0, p.x1, p.y1, p.z1)
			if !ok {
				return 0, 0, Vec3{}, false
			}
			return t, f, faceN(f, ry), true
		}
		var pl [6]gPlane
		pl[0] = gPlane{1, 0, 0, p.x1, 0}
		pl[1] = gPlane{-1, 0, 0, -p.x0, 0}
		pl[2] = gPlane{0, 1, 0, p.y1, 1}
		pl[3] = gPlane{0, -1, 0, -p.y0, 1}
		pl[4] = gPlane{0, 0, 1, p.z1, 2}
		pl[5] = gPlane{0, 0, -1, -p.z0, 2}
		t, k, ok := ry.convex(oh, pl[:])
		if !ok {
			return 0, 0, Vec3{}, false
		}
		return t, pl[k].face, V(pl[k].nx, pl[k].ny, pl[k].nz), true
	case pChamfer:
		var pl [10]gPlane
		pl[0] = gPlane{1, 0, 0, p.x1, 0}
		pl[1] = gPlane{-1, 0, 0, -p.x0, 0}
		pl[2] = gPlane{0, 1, 0, p.y1, 1}
		pl[3] = gPlane{0, -1, 0, -p.y0, 1}
		pl[4] = gPlane{0, 0, 1, p.z1, 2}
		pl[5] = gPlane{0, 0, -1, -p.z0, 2}
		s := 1 / math.Sqrt2
		// corner cuts: x+y <= x1+y1-ch etc.
		pl[6] = gPlane{s, s, 0, (p.x1 + p.y1 - p.ch) * s, 4}
		pl[7] = gPlane{-s, s, 0, (-p.x0 + p.y1 - p.ch) * s, 4}
		pl[8] = gPlane{s, -s, 0, (p.x1 - p.y0 - p.ch) * s, 4}
		pl[9] = gPlane{-s, -s, 0, (-p.x0 - p.y0 - p.ch) * s, 4}
		t, k, ok := ry.convex(oh, pl[:])
		if !ok {
			return 0, 0, Vec3{}, false
		}
		return t, pl[k].face, V(pl[k].nx, pl[k].ny, pl[k].nz), true
	case pGableX, pGableY:
		var pl [7]gPlane
		pl[0] = gPlane{0, 0, -1, -p.z0, 2}
		n := 0
		if p.kind == pGableY {
			cx, hw := (p.x0+p.x1)/2, (p.x1-p.x0)/2
			a := p.rh / hw
			l := math.Hypot(a, 1)
			pl[1] = gPlane{a / l, 0, 1 / l, (p.z1 + p.rh + a*cx) / l, 3}
			pl[2] = gPlane{-a / l, 0, 1 / l, (p.z1 + p.rh - a*cx) / l, 3}
			pl[3] = gPlane{0, 1, 0, p.y1, 1}
			pl[4] = gPlane{0, -1, 0, -p.y0, 1}
			pl[5] = gPlane{1, 0, 0, p.x1, 0}
			pl[6] = gPlane{-1, 0, 0, -p.x0, 0}
		} else {
			cy, hw := (p.y0+p.y1)/2, (p.y1-p.y0)/2
			a := p.rh / hw
			l := math.Hypot(a, 1)
			pl[1] = gPlane{0, a / l, 1 / l, (p.z1 + p.rh + a*cy) / l, 3}
			pl[2] = gPlane{0, -a / l, 1 / l, (p.z1 + p.rh - a*cy) / l, 3}
			pl[3] = gPlane{1, 0, 0, p.x1, 0}
			pl[4] = gPlane{-1, 0, 0, -p.x0, 0}
			pl[5] = gPlane{0, 1, 0, p.y1, 1}
			pl[6] = gPlane{0, -1, 0, -p.y0, 1}
		}
		n = 7
		t, k, ok := ry.convex(oh, pl[:n])
		if !ok {
			return 0, 0, Vec3{}, false
		}
		return t, pl[k].face, V(pl[k].nx, pl[k].ny, pl[k].nz), true
	}
	return 0, 0, Vec3{}, false
}

// faceN is the local normal of a ground-based box face, facing the ray.
func faceN(f int8, ry *gRay) Vec3 {
	switch f {
	case 0:
		if ry.vx > 0 {
			return V(-1, 0, 0)
		}
		return V(1, 0, 0)
	case 1:
		if ry.vy > 0 {
			return V(0, -1, 0)
		}
		return V(0, 1, 0)
	}
	return V(0, 0, 1)
}

var tileCols = []Col{RGB(0.2, 0.2, 0.21), RGB(0.42, 0.17, 0.09), RGB(0.16, 0.17, 0.19), RGB(0.38, 0.39, 0.4)}

// shadeBuilding returns albedo, emission, specular strength, the world normal
// and whether the surface is glass, for a building hit.
func (gc *groundCtx) shadeBuilding(h *gHit, d Vec3, fpm, night float64, nX, nY Vec3) (alb, emit Col, spec float64, n Vec3, glass bool, ao float64) {
	seed := h.seed
	ln := h.ln
	n = nX.Mul(ln.X).Add(nY.Mul(ln.Y)).Add(gc.U.Mul(ln.Z)).Norm()
	if d.Dot(n) > 0 {
		n = n.Neg()
	}
	ao = 1
	lod := smoothstep(2.5, 0.8, fpm)
	far := smoothstep(5, 20, fpm)
	switch {
	case h.pkind == pSpire:
		alb = RGB(0.3, 0.3, 0.32)
		spec = 0.3
		if h.H > h.z1-1.5 {
			blink := 0.0
			if math.Mod(gc.t+float64(seed%7)*0.3, 1.5) < 0.25 {
				blink = 1
			}
			emit = RGB(1, 0.05, 0.02).Mul((0.3 + 6*blink) * (0.3 + night))
		}
		return
	case h.face == 3:
		// sloped roof: courses of tiles running across the slope
		alb = tileCols[h.tile%uint8(len(tileCols))]
		alb = alb.Mul(0.85 + 0.3*hashf(seed>>3))
		if fpm < 0.5 && h.tile != 3 {
			c := math.Mod(h.H*3.2, 1)
			alb = alb.Mul(0.75 + 0.25*smoothstep(0, 0.25, c))
		}
		if h.tile == 3 {
			spec = 0.25
			c := math.Mod((h.X+h.Y)*1.4, 1)
			alb = alb.Mul(0.85 + 0.15*smoothstep(0.4, 0.5, c))
		}
		alb = alb.Lerp(RGB(0.2, 0.19, 0.185), far*0.5)
		return
	case h.face == 2:
		// flat roof: gravel or membrane, parapet coping at the edge, vents
		roof := roofCols[seed%uint32(len(roofCols))]
		if h.pkind == pRoofUnit {
			roof = RGB(0.42, 0.42, 0.43)
		}
		alb = roof.Mul(0.9 + 0.2*Noise3(h.X*0.7, h.Y*0.7, 1))
		e := math.Min(math.Min(h.X-h.x0, h.x1-h.X), math.Min(h.Y-h.y0, h.y1-h.Y))
		if e < 0.45 && fpm < 2 {
			alb = RGB(0.48, 0.46, 0.43)
		} else if e < 1.0 && fpm < 2 {
			ao = 0.7 // inside the parapet
		}
		if fpm < 1.5 && h.pkind != pRoofUnit && hashf(hash3(int(h.X/4), int(h.Y/4), int(seed&255))) < 0.05 {
			alb = RGB(0.35, 0.36, 0.37) // skylight / vent
			spec = 0.4
		}
		alb = alb.Lerp(RGB(0.2, 0.19, 0.185), far*0.8)
		return
	}
	// walls
	wall := wallCols[(seed>>5)%uint32(len(wallCols))]
	tx, ty := -ln.Y, ln.X
	along := (h.X-h.x0)*tx + (h.Y-h.y0)*ty
	if along < 0 {
		along = -along
	}
	ao = 0.55 + 0.45*smoothstep(0, 6, h.H)
	alb = wall.Lerp(RGB(0.36, 0.33, 0.3), far*0.7)
	if h.pkind == pRoofUnit {
		alb = RGB(0.4, 0.4, 0.41)
		if fpm < 1 && math.Mod(h.H*4, 1) < 0.5 {
			alb = alb.Mul(0.8) // louvres
		}
		return
	}
	house := h.blk != nil && (h.blk.kind == luSuburb || h.blk.kind == luRural)
	fh := 3.3
	cw := 3.0
	if h.glass {
		fh, cw = 3.8, 1.6
	}
	if house {
		fh, cw = 2.8, 3.5
	}
	if h.blk != nil && h.blk.kind == luIndustrial {
		// cladding with a strip of high windows
		alb = alb.Lerp(RGB(0.5, 0.5, 0.5), 0.5)
		if fpm < 1 && math.Mod(along, 1) < 0.08 {
			alb = alb.Mul(0.8)
		}
		if h.H > h.z1-2 && h.H < h.z1-1 {
			alb = RGB(0.05, 0.06, 0.07)
			spec = 0.5
			if night > 0.05 && hashf(seed>>4) < 0.5 {
				emit = RGB(0.8, 0.9, 1).Mul(0.4 * night)
			}
		}
		return
	}
	fl := math.Floor(h.H / fh)
	col := math.Floor(along / cw)
	fu := along/cw - col
	fv := h.H/fh - fl
	shop := !house && h.H < 4.4 && h.blk != nil && (h.blk.kind == luDense || h.blk.kind == luMid)
	win := 0.0
	switch {
	case shop:
		// ground-floor shopfronts: tall glazing, an awning band, piers
		pier := math.Mod(along, 6)
		fh = 4.4
		fv = h.H / 4.4
		if fv > 0.82 && fv < 0.92 {
			aw := []Col{RGB(0.5, 0.08, 0.06), RGB(0.06, 0.25, 0.15), RGB(0.12, 0.15, 0.35), RGB(0.55, 0.45, 0.1)}
			alb = aw[hash3(int(along/6), int(seed&255), 3)%4]
		} else if pier > 0.6 && fv > 0.04 && fv < 0.78 {
			win = 1
		}
	case h.glass:
		// curtain wall: mullions and spandrels
		win = 1
		if fu < 0.06 || fv > 0.9 {
			win = 0.2
		}
	default:
		if h.H > 1.2 {
			win = smoothstep(0.14, 0.2, fu) * smoothstep(0.86, 0.8, fu) * smoothstep(0.22, 0.3, fv) * smoothstep(0.9, 0.84, fv)
			// sill and lintel
			if fv > 0.9 || (fv < 0.22 && fv > 0.17 && fu > 0.12 && fu < 0.88) {
				alb = alb.Mul(1.25)
			}
			// mullion
			if math.Abs(fu-0.5) < 0.02 {
				win *= 0.3
			}
		}
	}
	win = win*lod + 0.38*(1-lod)
	wh := hash3(int(col)+int(seed&1023), int(fl), int(seed>>10))
	glassC := RGB(0.05, 0.065, 0.085)
	if h.glass {
		glassC = []Col{RGB(0.06, 0.1, 0.13), RGB(0.08, 0.09, 0.08), RGB(0.1, 0.09, 0.07)}[seed%3]
	}
	// blinds and curtains: some windows lighter inside
	if b := hashf(wh >> 13); b < 0.25 && !h.glass {
		glassC = glassC.Lerp(RGB(0.4, 0.37, 0.32), 0.5*b*4)
	}
	alb = alb.Lerp(glassC, win)
	spec = 0.15 + 0.6*win
	if h.glass {
		spec = 0.45 + 0.45*win
		glass = true
	}
	if night > 0.03 && win > 0 {
		p := 0.12 + 0.22*float64(h.blk.u)
		if shop {
			p = 0.75
		}
		lit := 0.0
		if hashf(wh) < p {
			lit = 0.3 + 0.7*hashf(wh>>5)
		}
		lit = lit*lod + p*0.4*(1-lod)
		wc := RGB(1, 0.78, 0.5)
		switch v := hashf(wh >> 7); {
		case v < 0.25:
			wc = RGB(0.75, 0.85, 1)
		case v < 0.32:
			wc = RGB(0.6, 0.7, 1).Mul(0.7) // television glow
		}
		if shop {
			wc = RGB(1, 0.85, 0.65).Mul(1.2)
		}
		emit = wc.Mul(lit * win * night * (0.3 + 0.7*lod))
	}
	return
}
