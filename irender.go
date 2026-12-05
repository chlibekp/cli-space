package main

import (
	"math"
)

// IView is what the camera sees from inside an interior.
type IView struct {
	In      *Interior
	Eye     Vec3 // local metres
	R, F, U Vec3 // camera basis, local
	T       float64
	Reflect bool // trace mirror reflections on glossy floors
}

// traceInterior ray traces the interior before the space picture is drawn.
// It keeps the interior's own light, how much of the picture behind shows
// through and the depth of each pixel, and marks the pixels where the space
// picture can be seen at all (r.Vis), so Render traces only those: behind
// walls, floors and closed doors nothing outside is drawn.
func (r *Renderer) traceInterior(v *IView) {
	if v == nil || v.In == nil {
		return
	}
	n := len(r.FB)
	if len(r.IMask) != n {
		r.IMask = make([]bool, n)
	}
	if len(r.iAcc) != n {
		r.iAcc = make([]Col, n)
		r.iTr = make([]Col, n)
		r.iDep = make([]float64, n)
		r.Vis = make([]bool, n)
	}
	trace := func(px, py int) {
		sx := (float64(px) + 0.5 - r.cx) / r.scale
		sy := (r.cy - float64(py) - 0.5) * r.Aspect / r.scale
		d := v.F.Add(v.R.Mul(sx)).Add(v.U.Mul(sy)).Norm()
		i := py*r.W + px
		acc, tr, t, opaque := v.shadeRayT(v.In, v.Eye, d, 0)
		r.iAcc[i] = acc
		r.iTr[i] = tr
		r.IMask[i] = opaque
		r.iDep[i] = math.Inf(1)
		if opaque {
			r.iDep[i] = t * 0.001 * d.Dot(v.F)
		}
	}
	if r.Adaptive && r.W >= 8 && r.H >= 8 {
		r.traceInteriorAdaptive(trace)
	} else {
		r.parallel(r.H, func(y0, y1 int) {
			for py := y0; py < y1; py++ {
				for px := 0; px < r.W; px++ {
					trace(px, py)
				}
			}
		})
	}
	for i := range r.Vis {
		tr := r.iTr[i]
		r.Vis[i] = !r.IMask[i] && tr.R+tr.G+tr.B > 1e-4
	}
	r.visOn = true
}

// traceInteriorAdaptive traces every second pixel in x and y first, then
// fills the pixels in between by interpolation where the surrounding samples
// agree (all solid at a similar depth and colour, or all looking out through
// the same glass) and traces the rest: walls, floors and ceilings are smooth,
// so most of them are filled in, while edges, signs and lights are traced.
func (r *Renderer) traceInteriorAdaptive(trace func(px, py int)) {
	W, H := r.W, r.H
	// pass 1: the coarse grid, including the last row and column
	r.parallel((H+1)/2+1, func(a, z int) {
		for k := a; k < z; k++ {
			py := min(2*k, H-1)
			if 2*k > H-1 && (H-1)%2 == 0 {
				continue
			}
			for px := 0; px < W; px += 2 {
				trace(px, py)
			}
			if (W-1)%2 == 1 {
				trace(W-1, py)
			}
		}
	})
	const tol = 0.04 // relative colour difference
	similar := func(a, b Col) bool {
		la, lb := a.R+a.G+a.B, b.R+b.G+b.B
		m := max(la, lb)*tol + 0.002
		return abs32(a.R-b.R) < m && abs32(a.G-b.G) < m && abs32(a.B-b.B) < m
	}
	gridX := func(x int) bool { return x%2 == 0 || x == W-1 }
	gridY := func(y int) bool { return y%2 == 0 || y == H-1 }
	r.parallel(H, func(y0, y1 int) {
		var cs [4]int
		for py := y0; py < y1; py++ {
			ey := gridY(py)
			for px := 0; px < W; px++ {
				ex := gridX(px)
				if ex && ey {
					continue
				}
				xa, ya := px&^1, py&^1
				xb, yb := min(xa+2, W-1), min(ya+2, H-1)
				nc := 0
				switch {
				case ex:
					cs[0], cs[1], nc = ya*W+px, yb*W+px, 2
				case ey:
					cs[0], cs[1], nc = py*W+xa, py*W+xb, 2
				default:
					cs[0], cs[1], cs[2], cs[3], nc = ya*W+xa, ya*W+xb, yb*W+xa, yb*W+xb, 4
				}
				c0 := cs[0]
				op := r.IMask[c0]
				ok := true
				dlo, dhi := r.iDep[c0], r.iDep[c0]
				for k := 1; k < nc && ok; k++ {
					c := cs[k]
					if r.IMask[c] != op || !similar(r.iAcc[c], r.iAcc[c0]) || !similar(r.iTr[c], r.iTr[c0]) {
						ok = false
					}
					dlo, dhi = min(dlo, r.iDep[c]), max(dhi, r.iDep[c])
				}
				if ok && op && dhi > dlo*1.03 {
					ok = false
				}
				i := py*W + px
				if !ok {
					trace(px, py)
					continue
				}
				var acc, tr Col
				dep := 0.0
				for k := 0; k < nc; k++ {
					acc = acc.Add(r.iAcc[cs[k]])
					tr = tr.Add(r.iTr[cs[k]])
					dep += r.iDep[cs[k]]
				}
				f := 1 / float64(nc)
				r.iAcc[i], r.iTr[i], r.IMask[i] = acc.Mul(f), tr.Mul(f), op
				r.iDep[i] = math.Inf(1)
				if op {
					r.iDep[i] = dep * f
				}
			}
		}
	})
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// drawInterior puts the traced interior (traceInterior) in front of the
// space picture in the framebuffer. Pixels whose rays leave through windows
// or open hangar doors keep the space picture (tinted by the glass).
func (r *Renderer) drawInterior() {
	r.visOn = false
	if len(r.iAcc) != len(r.FB) {
		return
	}
	r.parallel(r.H, func(y0, y1 int) {
		for i := y0 * r.W; i < y1*r.W; i++ {
			if r.ovOn {
				// GPU: the space picture is composited behind on the GPU
				r.FB[i] = r.iAcc[i]
				r.ovTr[i] = r.iTr[i]
			} else {
				r.FB[i] = r.iAcc[i].Add(r.FB[i].MulC(r.iTr[i]))
			}
			if r.IMask[i] {
				r.Depth[i] = r.iDep[i]
			}
		}
	})
}

var glassTint = RGB(0.82, 0.88, 0.9)

// shadeRay follows a ray through see-through boxes and portals and returns the
// colour, the distance to the first opaque surface and whether there was one.
func (v *IView) shadeRay(in *Interior, o, d Vec3, depth int, behind Col) (Col, float64, bool) {
	acc, trans, t, opaque := v.shadeRayT(in, o, d, depth)
	return acc.Add(behind.MulC(trans)), t, opaque
}

// shadeRayT is shadeRay with the space picture left out: it returns the
// interior's own light and how much of the picture behind shows through.
func (v *IView) shadeRayT(in *Interior, o, d Vec3, depth int) (Col, Col, float64, bool) {
	var acc Col
	trans := RGB(1, 1, 1)
	skip := int32(-1)
	travelled := 0.0
	for seg := 0; seg < 8; seg++ {
		h, ok := in.trace(o, d, 1e-4, 5000, skip, false)
		if !ok {
			return acc, trans, 0, false
		}
		b := &in.Boxes[h.box]
		p := o.Add(d.Mul(h.t))
		travelled += h.t
		if b.Flags&FSeeThrough != 0 {
			switch b.Mat {
			case MatGlass:
				n := faceNormal(h.face)
				c := math.Abs(d.Dot(n))
				fr := 0.04 + 0.5*math.Pow(1-c, 5)
				acc = acc.Add(RGB(0.05, 0.065, 0.08).Mul(fr).MulC(trans))
				acc = acc.Add(v.highlights(in, b, p, n, d, 0.6, 300).MulC(trans))
				// rays pass through both faces of the pane: tint once per pane
				trans = trans.MulC(glassTint).Mul(1 - fr)
			case MatHolo:
				acc = acc.Add(holoPattern(b, p, v.T).MulC(trans))
			case MatForce:
				n := faceNormal(h.face)
				u, w := faceUV(h.face, p)
				s := 0.5 + 0.5*math.Sin(w*9+v.T*2.0+math.Sin(u*0.7)*2)
				acc = acc.Add(RGB(0.08, 0.25, 0.4).Mul((0.06 + 0.05*s) * (0.3 + 0.7*math.Abs(d.Dot(n)))).MulC(trans))
				trans = trans.Mul(0.93)
			case MatPortal:
				if b.Link >= 0 && int(b.Link) < len(in.Links) && in.Links[b.Link].On {
					l := in.Links[b.Link]
					o = l.X.Point(p)
					d = l.X.Dir(d)
					in = l.To
					skip = -1
					continue
				}
			}
			o = p
			skip = h.box
			continue
		}
		c := v.shadeSurface(in, h, b, p, d, depth)
		return acc.Add(c.MulC(trans)), Col{}, travelled, true
	}
	return acc, trans, 0, false
}

func holoPattern(b *IBox, p Vec3, t float64) Col {
	scan := 0.6 + 0.4*math.Sin(p.Z*60+t*6)
	fl := 0.85 + 0.15*math.Sin(t*13+p.X*2)
	return b.Emit.Mul(0.05 * scan * fl)
}

// highlights adds glossy reflections of the box's strongest lights.
func (v *IView) highlights(in *Interior, b *IBox, p, n, d Vec3, k, shin float64) Col {
	var s Col
	for _, li := range b.spec {
		if li < 0 || int(li) >= len(in.Lights) {
			continue
		}
		l := &in.Lights[li]
		L := l.Pos.Sub(p)
		dist2 := L.Len2()
		if dist2 > l.Range*l.Range {
			continue
		}
		L = L.Mul(1 / math.Sqrt(dist2))
		if n.Dot(L) <= 0 {
			continue
		}
		hv := L.Sub(d).Norm()
		w := 1 - dist2/(l.Range*l.Range)
		sp := math.Pow(max(0, n.Dot(hv)), shin) * w * w / (dist2*0.15 + 0.5)
		s = s.Add(l.Col.Mul(sp * k))
	}
	return s
}

func (v *IView) shadeSurface(in *Interior, h iHit, b *IBox, p, d Vec3, depth int) Col {
	n := faceNormal(h.face)
	lo, hi := b.Min, b.Max
	if b.Door >= 0 {
		lo, hi = in.boxNow(int(h.box))
	}
	alb, emit, spec, shin := material(b, h.face, p, lo, hi, v.T)
	var irr Col
	if lc, ok := b.lmSample(h.face, lo, hi, p); ok && in.baked.Load() {
		irr = lc
	} else {
		dl, _, _ := in.lightAt(p.Add(n.Mul(0.01)), n, false, 0)
		irr = dl.Add(in.Amb)
	}
	lk, lamp, scr := in.lighting(v.T)
	irr = irr.MulC(lk)
	switch b.Mat {
	case MatLight, MatSign:
		if b.Emit.R+b.Emit.G+b.Emit.B > 0 && !(b.Flags&FNoCollide != 0 && b.Max.Sub(b.Min).Len() < 0.12) {
			emit = emit.Mul(lamp)
		}
	case MatScreen, MatHolo:
		emit = emit.Mul(scr)
	}
	col := alb.MulC(irr).Add(emit)
	if b.Decal >= 0 && h.face == b.DecalFace && int(b.Decal) < len(in.Decals) {
		col = col.Add(decalAt(in, b, h.face, p, lo, hi))
	}
	if spec > 0 {
		col = col.Add(v.highlights(in, b, p, n, d, spec, shin).MulC(lk))
	}
	if b.Gloss > 0 && depth == 0 && v.Reflect {
		c := math.Abs(d.Dot(n))
		fr := float64(b.Gloss) * (0.25 + 0.75*math.Pow(1-c, 4))
		rd := d.Sub(n.Mul(2 * d.Dot(n)))
		rc, _, _ := v.shadeRay(in, p.Add(n.Mul(0.002)), rd, 1, RGB(0.004, 0.005, 0.008))
		col = col.Mul(1 - fr*0.6).Add(rc.Mul(fr))
	}
	return col
}

func decalAt(in *Interior, b *IBox, f int8, p, lo, hi Vec3) Col {
	dc := in.Decals[b.Decal]
	n := faceNormal(f)
	// text runs along the viewer's right: (-n) x Z, or +X for floor/ceiling
	right := n.Neg().Cross(V(0, 0, 1))
	if right.Len2() < 0.5 {
		right = V(1, 0, 0)
	}
	ua, va := faceAxes(f)
	su := axisOf(hi, ua) - axisOf(lo, ua)
	sv := axisOf(hi, va) - axisOf(lo, va)
	fu := (axisOf(p, ua) - axisOf(lo, ua)) / su
	fv := 1 - (axisOf(p, va)-axisOf(lo, va))/sv
	if axisOf(right, ua) < 0 {
		fu = 1 - fu
	}
	if dc.Back {
		fu = 1 - fu
	}
	a := dc.A
	w, hgt := a.Rect.Dx(), a.Rect.Dy()
	x := int(fu * float64(w))
	y := int(fv * float64(hgt))
	if x < 0 || y < 0 || x >= w || y >= hgt {
		return Col{}
	}
	al := float64(a.Pix[y*a.Stride+x]) / 255
	return b.Emit.Mul(al * 1.6)
}

// ---------------------------------------------------------------------------
// Procedural materials. Returns albedo, emission, specular strength, shininess.

func cellHash(a, b int, s uint32) float64 {
	return hashF(uint32(a)*73856093 ^ uint32(b)*19349663 ^ s)
}

func fract(x float64) float64 { return x - math.Floor(x) }

// seam returns 0 on a seam line of width w (metres) of a grid with period p, 1 elsewhere.
func seam(x, p, w float64) float64 {
	f := fract(x/p) * p
	d := min(f, p-f)
	return smoothstep(w*0.5, w, d)
}

func material(b *IBox, f int8, p, lo, hi Vec3, t float64) (Col, Col, float64, float64) {
	u, w := faceUV(f, p)
	base := b.Col
	n := faceNormal(f)
	switch b.Mat {
	case MatPanel:
		pu, pv := 1.25, 0.95
		s := seam(u, pu, 0.025) * seam(w-lo.Z, pv, 0.025)
		iu, iv := int(math.Floor(u/pu)), int(math.Floor((w-lo.Z)/pv))
		vary := 0.93 + 0.12*cellHash(iu, iv, 11)
		// fasteners near the panel corners
		fu, fv := fract(u/pu)*pu, fract((w-lo.Z)/pv)*pv
		cx := min(fu, pu-fu)
		cy := min(fv, pv-fv)
		sc := 1.0
		if math.Hypot(cx-0.07, cy-0.07) < 0.012 {
			sc = 0.55
		}
		// subtle horizontal brushing
		br := 0.985 + 0.015*math.Sin(w*420+cellHash(iu, iv, 3)*6)
		return base.Mul((0.5 + 0.5*s) * vary * sc * br), Col{}, 0.25, 40
	case MatFloor:
		s := seam(u, 1.0, 0.02) * seam(w, 1.0, 0.02)
		iu, iv := int(math.Floor(u)), int(math.Floor(w))
		vary := 0.9 + 0.15*cellHash(iu, iv, 5)
		// diamond tread
		dm := math.Abs(math.Sin((u+w)*55)) * math.Abs(math.Sin((u-w)*55))
		tread := 0.93 + 0.07*dm
		wear := 1 - 0.1*smoothstep(0.6, 1, cellHash(int(u*3), int(w*3), 9))
		return base.Mul((0.45 + 0.55*s) * vary * tread * wear), Col{}, 0.3, 60
	case MatGrate:
		gx := seam(u, 0.06, 0.035)
		gy := seam(w, 0.18, 0.03)
		hole := gx * gy
		if n.Z > 0.5 || n.Z < -0.5 {
			return base.Mul(0.08 + 0.92*(1-hole)), Col{}, 0.4, 50
		}
		return base, Col{}, 0.3, 40
	case MatCeil:
		s := seam(u, 1.2, 0.03) * seam(w, 1.2, 0.03)
		iu, iv := int(math.Floor(u/1.2)), int(math.Floor(w/1.2))
		c := base.Mul(0.55 + 0.45*s)
		if cellHash(iu, iv, 21) < 0.18 {
			// vent slots
			fu, fv := fract(u/1.2), fract(w/1.2)
			if fu > 0.2 && fu < 0.8 && fv > 0.3 && fv < 0.7 && fract(fv*14) < 0.45 {
				c = c.Mul(0.25)
			}
		}
		return c, Col{}, 0.05, 20
	case MatLight:
		fu := (axisOf(p, 0) - lo.X) / max(hi.X-lo.X, 1e-6)
		fv := (axisOf(p, 1) - lo.Y) / max(hi.Y-lo.Y, 1e-6)
		if n.Z == 0 {
			fv = (p.Z - lo.Z) / max(hi.Z-lo.Z, 1e-6)
		}
		edge := smoothstep(0, 0.12, min(min(fu, 1-fu), min(fv, 1-fv)))
		return RGB(0.8, 0.8, 0.8), b.Emit.Mul(0.55 + 0.45*edge), 0, 1
	case MatScreen:
		return RGB(0.02, 0.02, 0.025), screenPattern(b, f, p, lo, hi, t), 0.6, 200
	case MatCarpet:
		nz := cellHash(int(u*40), int(w*40), 7)
		pat := 0.92 + 0.08*math.Sin(u*6)*math.Sin(w*6)
		return base.Mul((0.85 + 0.15*nz) * pat), Col{}, 0, 1
	case MatWood:
		g := 0.85 + 0.15*math.Sin(u*40+math.Sin(w*3)*2+cellHash(int(w*8), 0, 3)*3)
		pl := seam(u, 0.9, 0.006)
		return base.Mul(g * (0.7 + 0.3*pl)), Col{}, 0.35, 80
	case MatHazard:
		s := fract((u + w) / 0.25)
		if s < 0.5 {
			return RGB(0.6, 0.42, 0.03), Col{}, 0.1, 20
		}
		return RGB(0.03, 0.03, 0.03), Col{}, 0.1, 20
	case MatFabric:
		wv := 0.9 + 0.1*math.Sin(u*300)*math.Sin(w*300)
		st := seam(w, 0.25, 0.01)
		return base.Mul(wv * (0.75 + 0.25*st)), Col{}, 0.02, 8
	case MatPlant:
		// overlapping leaf shapes: elongated cells at two scales
		l := cellHash(int(math.Floor(u*14)), int(math.Floor(w*6)), 13)
		l2 := cellHash(int(math.Floor(u*31+3)), int(math.Floor(w*13)), 17)
		vein := 0.85 + 0.15*math.Abs(math.Sin(u*90+w*30))
		g := (0.45 + 0.55*l) * (0.6 + 0.4*l2) * vein
		if l2 < 0.1 {
			g *= 0.25
		}
		return base.Mul(g), Col{}, 0.25, 25
	case MatMetal:
		br := 0.9 + 0.1*math.Sin(u*900+cellHash(int(w*200), 0, 1)*4)
		return base.Mul(br), Col{}, 0.9, 90
	case MatCrate:
		fu := (axisOf(p, 0) - lo.X) / max(hi.X-lo.X, 1e-6)
		fv := (p.Z - lo.Z) / max(hi.Z-lo.Z, 1e-6)
		if n.X != 0 {
			fu = (p.Y - lo.Y) / max(hi.Y-lo.Y, 1e-6)
		}
		if n.Z != 0 {
			fv = (p.Y - lo.Y) / max(hi.Y-lo.Y, 1e-6)
		}
		band := min(min(fu, 1-fu), min(fv, 1-fv))
		c := base
		if band < 0.06 {
			c = c.Mul(0.55)
		} else if fract(fu*6) < 0.08 {
			c = c.Mul(0.75)
		}
		return c, Col{}, 0.15, 30
	case MatRubber:
		return base.Mul(0.9 + 0.1*cellHash(int(u*30), int(w*30), 2)), Col{}, 0.05, 10
	case MatReactor:
		pulse := 0.75 + 0.25*math.Sin(t*2.2)
		bands := 0.6 + 0.4*math.Pow(0.5+0.5*math.Sin(p.Z*7-t*5), 3)
		return RGB(0.3, 0.3, 0.3), b.Emit.Mul(pulse * bands), 0, 1
	case MatSign:
		return base, b.Emit.Mul(0.12), 0.3, 60
	case MatTile:
		s := seam(u, 1.5, 0.012) * seam(w, 1.5, 0.012)
		iu, iv := int(math.Floor(u/1.5)), int(math.Floor(w/1.5))
		vein := 0.94 + 0.06*math.Sin(u*3+w*5+math.Sin(u*11)*1.5+cellHash(iu, iv, 4)*8)
		return base.Mul((0.7 + 0.3*s) * vein * (0.95 + 0.1*cellHash(iu, iv, 8))), Col{}, 0.6, 120
	case MatPipe:
		ring := seam(axisOf(p, longAxis(lo, hi)), 1.6, 0.05)
		return base.Mul(0.6 + 0.4*ring), Col{}, 0.7, 70
	}
	// painted metal
	nz := 0.95 + 0.05*cellHash(int(u*12), int(w*12), 1)
	return base.Mul(nz), Col{}, 0.2, 30
}

func longAxis(lo, hi Vec3) int {
	s := hi.Sub(lo)
	if s.X >= s.Y && s.X >= s.Z {
		return 0
	}
	if s.Y >= s.Z {
		return 1
	}
	return 2
}

// screenPattern draws an animated display: a header bar, rows of text-like
// glyph runs and a live graph.
func screenPattern(b *IBox, f int8, p, lo, hi Vec3, t float64) Col {
	ua, va := faceAxes(f)
	su := axisOf(hi, ua) - axisOf(lo, ua)
	sv := axisOf(hi, va) - axisOf(lo, va)
	fu := (axisOf(p, ua) - axisOf(lo, ua)) / max(su, 1e-6)
	fv := 1 - (axisOf(p, va)-axisOf(lo, va))/max(sv, 1e-6)
	c := b.Emit
	if c.Lum() == 0 {
		c = RGB(0.3, 0.8, 1.0)
	}
	seed := uint32(math.Float64bits(lo.X*7+lo.Y*13+lo.Z*3) >> 20)
	bg := c.Mul(0.04)
	margin := 0.05
	if fu < margin || fu > 1-margin || fv < margin*1.5 || fv > 1-margin*1.5 {
		return RGB(0.004, 0.004, 0.006)
	}
	fu = (fu - margin) / (1 - 2*margin)
	fv = (fv - margin*1.5) / (1 - 3*margin)
	// header bar
	if fv < 0.12 {
		if fu < 0.4 && fv > 0.03 && fv < 0.09 && fract(fu*30) < 0.75 {
			return c.Mul(0.9)
		}
		return c.Mul(0.18)
	}
	layout := hash32(seed) % 3
	if layout == 0 && fu > 0.55 {
		// graph on the right
		x := (fu - 0.55) / 0.45
		y := (fv - 0.12) / 0.88
		val := 0.5 + 0.25*math.Sin(x*9+t*1.3+float64(seed%7)) + 0.12*math.Sin(x*23-t*2.1)
		if math.Abs((1-y)-val) < 0.03 {
			return c.Mul(1.2)
		}
		if fract(x*8) < 0.03 || fract(y*5) < 0.03 {
			return c.Mul(0.12)
		}
		return bg
	}
	if layout == 1 && fu > 0.5 && fv > 0.25 {
		// bar chart
		x := (fu - 0.5) / 0.5
		k := int(x * 8)
		hgt := 0.3 + 0.6*hashF(seed+uint32(k)*31+uint32(t*0.7))
		if fract(x*8) < 0.7 && 1-(fv-0.25)/0.75 < hgt {
			return c.Mul(0.75)
		}
		return bg
	}
	// rows of "text"
	rows := 14.0
	scroll := math.Floor(t * 1.5)
	ry := fv * rows
	row := int(ry + scroll)
	if fract(ry) > 0.62 {
		return bg
	}
	lineLen := 0.25 + 0.7*hashF(seed+uint32(row)*977)
	cw := 0.022
	ci := int(fu / cw)
	if fu > lineLen || fract(fu/cw) > 0.72 {
		return bg
	}
	if hashF(seed+uint32(row)*131+uint32(ci)*7) < 0.22 {
		return bg
	}
	hl := 0.7
	if hash32(seed+uint32(row))%9 == 0 {
		hl = 1.1
	}
	return c.Mul(hl)
}
