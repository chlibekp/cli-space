package main

import "math"

// Simple triangle meshes for ships and stations, built procedurally.
// Mesh units are metres; +Y forward, +X right, +Z up.

type Tri struct {
	A, B, C Vec3
	Col     Col
	Emit    float32 // emissive strength (engines, windows)
	Glass   bool
}

type NavLight struct {
	Pos    Vec3
	Col    Col
	Period float64
	Phase  float64
}

type Mesh struct {
	Tris    []Tri
	Engines []Vec3
	EngineR float64
	EngCol  Col
	Lights  []NavLight
	Radius  float64
	Core    int // triangles before greebles were added
}

func (m *Mesh) tri(a, b, c Vec3, col Col, emit float32, glass bool) {
	m.Tris = append(m.Tris, Tri{a, b, c, col, emit, glass})
}

func (m *Mesh) quad(a, b, c, d Vec3, col Col) {
	m.tri(a, b, c, col, 0, false)
	m.tri(a, c, d, col, 0, false)
}

type Sec struct{ Y, X, Z, W, H float64 }

// loft joins cross sections (super-ellipses) along the forward axis.
func (m *Mesh) loft(secs []Sec, sides int, col Col, emitEnd float32, glass bool) {
	sides *= 2 // smooth-shaded now: rounder hulls
	ring := func(s Sec) []Vec3 {
		pts := make([]Vec3, sides)
		for i := 0; i < sides; i++ {
			a := 2*math.Pi*float64(i)/float64(sides) + math.Pi/float64(sides)
			c, sn := math.Cos(a), math.Sin(a)
			x := math.Copysign(math.Pow(math.Abs(c), 0.7), c)
			z := math.Copysign(math.Pow(math.Abs(sn), 0.7), sn)
			pts[i] = Vec3{s.X + x*s.W, s.Y, s.Z + z*s.H}
		}
		return pts
	}
	prev := ring(secs[0])
	// front cap
	cf := Vec3{secs[0].X, secs[0].Y, secs[0].Z}
	for i := 0; i < sides; i++ {
		m.tri(cf, prev[i], prev[(i+1)%sides], col, 0, glass)
	}
	for k := 1; k < len(secs); k++ {
		cur := ring(secs[k])
		for i := 0; i < sides; i++ {
			j := (i + 1) % sides
			m.tri(prev[i], cur[i], cur[j], col, 0, glass)
			m.tri(prev[i], cur[j], prev[j], col, 0, glass)
		}
		prev = cur
	}
	last := secs[len(secs)-1]
	cb := Vec3{last.X, last.Y, last.Z}
	ec := col
	if emitEnd > 0 {
		ec = RGB(0.5, 0.75, 1.0)
	}
	for i := 0; i < sides; i++ {
		m.tri(cb, prev[(i+1)%sides], prev[i], ec, emitEnd, false)
	}
}

func (m *Mesh) box(c, h Vec3, col Col) {
	p := func(sx, sy, sz float64) Vec3 { return Vec3{c.X + sx*h.X, c.Y + sy*h.Y, c.Z + sz*h.Z} }
	m.quad(p(-1, -1, -1), p(1, -1, -1), p(1, 1, -1), p(-1, 1, -1), col)
	m.quad(p(-1, -1, 1), p(1, -1, 1), p(1, 1, 1), p(-1, 1, 1), col)
	m.quad(p(-1, -1, -1), p(-1, 1, -1), p(-1, 1, 1), p(-1, -1, 1), col)
	m.quad(p(1, -1, -1), p(1, 1, -1), p(1, 1, 1), p(1, -1, 1), col)
	m.quad(p(-1, -1, -1), p(1, -1, -1), p(1, -1, 1), p(-1, -1, 1), col)
	m.quad(p(-1, 1, -1), p(1, 1, -1), p(1, 1, 1), p(-1, 1, 1), col)
}

// slab is a flat tapered plate (wings, fins): root edge r0-r1, tip edge t0-t1, thickness th
// along the given normal.
func (m *Mesh) slab(r0, r1, t1, t0 Vec3, n Vec3, th float64, col Col) {
	o := n.Mul(th / 2)
	a, b, c, d := r0.Add(o), r1.Add(o), t1.Add(o), t0.Add(o)
	e, f, g, h := r0.Sub(o), r1.Sub(o), t1.Sub(o), t0.Sub(o)
	m.quad(a, b, c, d, col)
	m.quad(e, h, g, f, col)
	m.quad(a, e, f, b, col)
	m.quad(b, f, g, c, col)
	m.quad(c, g, h, d, col)
	m.quad(d, h, e, a, col)
}

func (m *Mesh) torus(R, w, h float64, segs int, col Col, windows bool) {
	for i := 0; i < segs; i++ {
		a0 := 2 * math.Pi * float64(i) / float64(segs)
		a1 := 2 * math.Pi * float64(i+1) / float64(segs)
		r0 := Vec3{math.Cos(a0), 0, math.Sin(a0)}
		r1 := Vec3{math.Cos(a1), 0, math.Sin(a1)}
		c0, c1 := r0.Mul(R), r1.Mul(R)
		y := Vec3{0, 1, 0}
		pts := func(c, r Vec3) [4]Vec3 {
			return [4]Vec3{c.Add(r.Mul(-w)).Add(y.Mul(-h)), c.Add(r.Mul(w)).Add(y.Mul(-h)), c.Add(r.Mul(w)).Add(y.Mul(h)), c.Add(r.Mul(-w)).Add(y.Mul(h))}
		}
		p, q := pts(c0, r0), pts(c1, r1)
		for k := 0; k < 4; k++ {
			l := (k + 1) % 4
			cc := col
			var em float32
			if windows && k == 1 && i%2 == 0 {
				cc = RGB(1.0, 0.85, 0.55)
				em = 0.8
			}
			m.tri(p[k], q[k], q[l], cc, em, false)
			m.tri(p[k], q[l], p[l], cc, em, false)
		}
	}
}

// obox is an oriented box: centre c, unit axes u, v, w and half sizes h.
func (m *Mesh) obox(c, u, v, w, h Vec3, col Col) {
	p := func(a, b, d float64) Vec3 {
		return c.Add(u.Mul(a * h.X)).Add(v.Mul(b * h.Y)).Add(w.Mul(d * h.Z))
	}
	m.quad(p(-1, -1, -1), p(1, -1, -1), p(1, 1, -1), p(-1, 1, -1), col)
	m.quad(p(-1, -1, 1), p(1, -1, 1), p(1, 1, 1), p(-1, 1, 1), col)
	m.quad(p(-1, -1, -1), p(-1, 1, -1), p(-1, 1, 1), p(-1, -1, 1), col)
	m.quad(p(1, -1, -1), p(1, 1, -1), p(1, 1, 1), p(1, -1, 1), col)
	m.quad(p(-1, -1, -1), p(1, -1, -1), p(1, -1, 1), p(-1, -1, 1), col)
	m.quad(p(-1, 1, -1), p(1, 1, -1), p(1, 1, 1), p(-1, 1, 1), col)
}

// greeble scatters small hull details (plates, sensor boxes, conduits,
// antennas) over the larger hull faces, deterministically.
func (m *Mesh) greeble() {
	if len(m.Tris) < 30 {
		return
	}
	r := 0.0
	for _, t := range m.Tris {
		r = math.Max(r, math.Max(t.A.Len(), math.Max(t.B.Len(), t.C.Len())))
	}
	P := math.Max(0.5, r/45)
	m.Core = len(m.Tris)
	base := append([]Tri(nil), m.Tris...)
	total := 0.0
	areas := make([]float64, len(base))
	for i, t := range base {
		if t.Glass || t.Emit > 0 {
			continue
		}
		a := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Len() / 2
		if a < P*P*0.5 {
			continue
		}
		areas[i] = a
		total += a
	}
	if total == 0 {
		return
	}
	n := clampI(int(total/(P*P*10)), 20, 420)
	seed := uint32(len(base)*7919 + 17)
	rnd := func() float64 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return float64(seed&0xffffff) / float64(0x1000000)
	}
	dark := RGB(0.16, 0.17, 0.19)
	for k := 0; k < n; k++ {
		x := rnd() * total
		i := 0
		for ; i < len(base)-1; i++ {
			x -= areas[i]
			if x <= 0 && areas[i] > 0 {
				break
			}
		}
		t := base[i]
		a, b := rnd(), rnd()
		if a+b > 1 {
			a, b = 1-a, 1-b
		}
		p := t.A.Add(t.B.Sub(t.A).Mul(a)).Add(t.C.Sub(t.A).Mul(b))
		nn := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Norm()
		// face outward: away from the hull's centre line
		if nn.Dot(p.Sub(V(0, p.Y, 0))) < 0 {
			nn = nn.Neg()
		}
		// tangent frame aligned with the ship's axis where possible
		u := V(0, 1, 0).Sub(nn.Mul(nn.Y))
		if u.Len() < 0.2 {
			u = V(1, 0, 0).Sub(nn.Mul(nn.X))
		}
		u = u.Norm()
		v := nn.Cross(u)
		col := t.Col.Mul(0.75 + 0.3*rnd())
		if rnd() < 0.3 {
			col = dark
		}
		switch q := rnd(); {
		case q < 0.55: // flat plate / box
			h := V(P*(0.4+1.2*rnd()), P*(0.3+0.8*rnd()), P*(0.06+0.2*rnd()))
			m.obox(p.Add(nn.Mul(h.Z*0.6)), u, v, nn, V(h.X, h.Y, h.Z), col)
		case q < 0.85: // conduit run along the hull
			l := P * (0.8 + 1.2*rnd())
			w := P * 0.08
			m.obox(p.Add(nn.Mul(w)), u, v, nn, V(l, w, w), dark)
			m.obox(p.Add(nn.Mul(w)).Add(v.Mul(w*3)), u, v, nn, V(l*0.8, w, w), dark)
		case q < 0.95: // sensor block
			h := P * (0.3 + 0.4*rnd())
			m.obox(p.Add(nn.Mul(h)), u, v, nn, V(h, h, h), col)
		case nn.Z < 0.6: // masts only on top surfaces
			h := P * 0.3
			m.obox(p.Add(nn.Mul(h)), u, v, nn, V(h, h, h), col)
		default: // antenna mast
			l := P * (1.5 + 2.5*rnd())
			w := P * 0.04
			m.obox(p.Add(nn.Mul(l)), u, v, nn, V(w, w, l), dark)
			m.obox(p.Add(nn.Mul(l*1.6)), u, v, nn, V(w*4, w*0.6, w*0.6), dark)
		}
	}
}

func (m *Mesh) finish() *Mesh {
	m.greeble()
	r := 0.0
	for _, t := range m.Tris {
		r = math.Max(r, math.Max(t.A.Len(), math.Max(t.B.Len(), t.C.Len())))
	}
	m.Radius = r
	return m
}

// ---------------------------------------------------------------------------
// Ship designs (original)

var (
	hullGrey  = RGB(0.32, 0.34, 0.37)
	hullDark  = RGB(0.1, 0.11, 0.12)
	hullWhite = RGB(0.68, 0.68, 0.66)
	glassCol  = RGB(0.03, 0.05, 0.08)
	accentOr  = RGB(0.8, 0.32, 0.05)
	accentBl  = RGB(0.08, 0.25, 0.6)
)

func KestrelMesh() *Mesh {
	m := &Mesh{EngineR: 0.9, EngCol: RGB(0.45, 0.7, 1.0)}
	m.loft([]Sec{
		{11, 0, 0, 0.25, 0.2},
		{7, 0, 0.1, 1.3, 0.9},
		{2, 0, 0.3, 2.1, 1.4},
		{-4, 0, 0.2, 2.3, 1.4},
		{-9, 0, 0.1, 1.7, 1.1},
	}, 10, hullGrey, 0, false)
	m.loft([]Sec{
		{6, 0, 0.9, 0.15, 0.1},
		{4, 0, 1.15, 0.8, 0.55},
		{1, 0, 1.3, 0.9, 0.65},
		{-1.5, 0, 1.1, 0.5, 0.3},
	}, 8, glassCol, 0, true)
	for _, s := range []float64{-1, 1} {
		// swept wing
		m.slab(V(s*1.8, 1.5, -0.1), V(s*1.8, -7, -0.1), V(s*10, -8.2, -0.4), V(s*9.6, -5.2, -0.4), V(0, 0, 1), 0.35, hullGrey)
		m.slab(V(s*8.6, -4.8, -0.35), V(s*9.0, -8.0, -0.38), V(s*10, -8.2, -0.4), V(s*9.6, -5.2, -0.4), V(0, 0, 1), 0.4, accentOr)
		// engine nacelle
		m.loft([]Sec{
			{-3, s * 1.5, 0.15, 0.4, 0.4},
			{-5, s * 1.5, 0.15, 0.85, 0.85},
			{-10.3, s * 1.5, 0.15, 0.8, 0.8},
			{-10.6, s * 1.5, 0.15, 0.65, 0.65},
		}, 8, hullDark, 2.5, false)
		m.Engines = append(m.Engines, V(s*1.5, -10.8, 0.15))
		// canted tail fin
		m.slab(V(s*1.2, -4.5, 0.9), V(s*1.2, -9, 0.9), V(s*2.2, -10.2, 3.6), V(s*2.0, -8.2, 3.6), V(1, 0, -0.3).Norm(), 0.25, hullGrey)
		m.Lights = append(m.Lights, NavLight{V(s*10, -8.2, -0.4), RGB(map[bool]float64{true: 0, false: 1}[s > 0], map[bool]float64{true: 1, false: 0}[s > 0], 0), 1.2, 0})
	}
	m.Lights = append(m.Lights, NavLight{V(0, -9.5, 1.2), RGB(1, 1, 1), 1.0, 0.5})
	return m.finish()
}

func WayfarerMesh() *Mesh {
	m := &Mesh{EngineR: 1.8, EngCol: RGB(0.5, 0.75, 1.0)}
	m.loft([]Sec{
		{20, 0, 0, 0.6, 0.5},
		{15, 0, 0.3, 3.8, 2.6},
		{6, 0, 0.6, 5.8, 4.0},
		{-8, 0, 0.6, 6.2, 4.4},
		{-16, 0, 0.4, 4.8, 3.6},
	}, 12, hullWhite, 0, false)
	m.loft([]Sec{
		{17.5, 0, 1.4, 0.4, 0.2},
		{15, 0, 2.4, 2.8, 1.0},
		{11, 0, 3.6, 3.4, 1.3},
		{9, 0, 3.6, 2.6, 0.9},
	}, 10, glassCol, 0, true)
	// dorsal spine and sensor mast
	m.box(V(0, -4, 4.8), V(1.2, 9, 0.8), hullDark)
	m.loft([]Sec{{4, 0, 5.4, 0.1, 0.1}, {3, 0, 6.6, 1.6, 0.25}, {2, 0, 6.6, 1.6, 0.25}}, 10, hullGrey, 0, false)
	for _, s := range []float64{-1, 1} {
		// pylons and nacelles
		m.slab(V(s*5, 2, 0), V(s*5, -8, 0), V(s*7.5, -10, -0.3), V(s*7.5, -2, -0.3), V(0, 0, 1), 0.8, hullGrey)
		m.loft([]Sec{
			{3, s * 8.5, -0.3, 0.6, 0.6},
			{0, s * 8.5, -0.3, 1.9, 1.9},
			{-17, s * 8.5, -0.3, 1.9, 1.9},
			{-18, s * 8.5, -0.3, 1.6, 1.6},
		}, 10, hullWhite, 2.5, false)
		m.box(V(s*8.5, -6, 1.9), V(0.25, 6, 0.15), accentBl)
		m.Engines = append(m.Engines, V(s*8.5, -18.3, -0.3))
		m.Lights = append(m.Lights, NavLight{V(s*10.5, -10, -0.3), RGB(map[bool]float64{true: 0, false: 1}[s > 0], map[bool]float64{true: 1, false: 0}[s > 0], 0), 1.4, 0})
	}
	m.loft([]Sec{{-15, 0, 0.4, 2, 1.6}, {-17, 0, 0.4, 2.2, 1.8}, {-17.4, 0, 0.4, 1.8, 1.4}}, 10, hullDark, 2.5, false)
	m.Engines = append(m.Engines, V(0, -17.6, 0.4))
	m.Lights = append(m.Lights, NavLight{V(0, 3, 6.8), RGB(1, 0.2, 0.1), 2.0, 0.3})
	return m.finish()
}

func AtlasMesh() *Mesh {
	m := &Mesh{EngineR: 2.6, EngCol: RGB(1.0, 0.65, 0.35)}
	cab := RGB(0.55, 0.42, 0.1)
	m.loft([]Sec{
		{44, 0, 0, 2, 1.5},
		{40, 0, 0.5, 5.5, 4},
		{30, 0, 0.5, 6, 4.5},
		{27, 0, 0.5, 4, 3},
	}, 8, cab, 0, false)
	m.loft([]Sec{{43, 0, 2.0, 1, 0.3}, {40.5, 0, 3.5, 4.2, 1.0}, {37, 0, 4.2, 4.5, 0.8}}, 8, glassCol, 0, true)
	m.box(V(0, -4, 0), V(1.6, 32, 1.6), hullDark)
	cols := []Col{RGB(0.6, 0.25, 0.08), RGB(0.12, 0.25, 0.45), RGB(0.4, 0.4, 0.38), RGB(0.15, 0.35, 0.18), RGB(0.6, 0.5, 0.1), RGB(0.45, 0.12, 0.1)}
	k := 0
	for i := 0; i < 4; i++ {
		y := 18 - float64(i)*12.5
		for _, sx := range []float64{-1, 1} {
			for _, sz := range []float64{-1, 1} {
				m.box(V(sx*3.9, y, sz*2.3), V(2.2, 5.8, 2.1), cols[k%len(cols)])
				k++
			}
		}
	}
	m.box(V(0, -38, 0), V(8, 3.5, 5), cab)
	for _, sx := range []float64{-1, 1} {
		for _, sz := range []float64{-1, 1} {
			m.loft([]Sec{{-41, sx * 4.5, sz * 2.4, 2.6, 2.6}, {-44, sx * 4.5, sz * 2.4, 2.8, 2.8}, {-44.5, sx * 4.5, sz * 2.4, 2.4, 2.4}}, 10, hullDark, 2.5, false)
			m.Engines = append(m.Engines, V(sx*4.5, -44.8, sz*2.4))
		}
		m.Lights = append(m.Lights, NavLight{V(sx*8, -38, 5), RGB(map[bool]float64{true: 0, false: 1}[sx > 0], map[bool]float64{true: 1, false: 0}[sx > 0], 0), 1.6, 0})
	}
	m.Lights = append(m.Lights, NavLight{V(0, 44, 0), RGB(1, 1, 1), 0.9, 0})
	return m.finish()
}

// StationMesh builds one of the fictional station designs. Units are metres.
func StationMesh(kind int) *Mesh {
	m := &Mesh{}
	hull := RGB(0.55, 0.56, 0.58)
	panel := RGB(0.04, 0.07, 0.18)
	switch kind {
	case 0: // Meridian: large spinning ring
		m.loft([]Sec{{-190, 0, 0, 20, 20}, {-160, 0, 0, 45, 45}, {160, 0, 0, 45, 45}, {190, 0, 0, 20, 20}}, 10, hull, 0, false)
		m.torus(460, 32, 26, 32, hull, true)
		for i := 0; i < 4; i++ {
			a := float64(i) * math.Pi / 2
			d := Vec3{math.Cos(a), 0, math.Sin(a)}
			c := d.Mul(250)
			h := Vec3{math.Abs(d.X)*205 + 8, 8, math.Abs(d.Z)*205 + 8}
			m.box(c, h, RGB(0.4, 0.4, 0.42))
		}
		for _, s := range []float64{-1, 1} {
			m.box(V(0, s*230, 0), V(10, 10, 10), hull)
			m.box(V(0, s*240, 0), V(380, 4, 60), panel)
			m.Lights = append(m.Lights, NavLight{V(0, s*195, 0), RGB(1, 0.2, 0.1), 1.5, 0})
		}
		// docking bay glow
		m.loft([]Sec{{190, 0, 0, 18, 18}, {195, 0, 0, 16, 16}}, 10, RGB(0.9, 0.9, 1.0), 1.2, false)
	case 1: // Selene Relay: truss with panels and a dish
		m.loft([]Sec{{-80, 0, 0, 15, 15}, {80, 0, 0, 15, 15}}, 8, hull, 0, false)
		m.box(V(0, 0, 0), V(6, 150, 6), RGB(0.35, 0.35, 0.36))
		for _, s := range []float64{-1, 1} {
			m.box(V(s*120, s*110, 0), V(100, 25, 2), panel)
			m.box(V(-s*120, s*110, 0), V(100, 25, 2), panel)
		}
		m.loft([]Sec{{100, 0, 30, 2, 2}, {110, 0, 45, 40, 40}, {112, 0, 48, 40, 40}}, 12, RGB(0.8, 0.8, 0.8), 0, false)
		m.Lights = append(m.Lights, NavLight{V(0, 150, 0), RGB(1, 0.2, 0.1), 1.2, 0})
	default: // Ares Gate / Cassini Deep: twin rings
		m.loft([]Sec{{-260, 0, 0, 30, 30}, {-220, 0, 0, 60, 60}, {220, 0, 0, 60, 60}, {260, 0, 0, 30, 30}}, 12, hull, 0, false)
		for _, y := range []float64{-120, 120} {
			mm := &Mesh{}
			mm.torus(360, 25, 22, 28, RGB(0.5, 0.45, 0.42), true)
			for _, t := range mm.Tris {
				off := V(0, y, 0)
				m.tri(t.A.Add(off), t.B.Add(off), t.C.Add(off), t.Col, t.Emit, t.Glass)
			}
			for i := 0; i < 3; i++ {
				a := float64(i) * 2 * math.Pi / 3
				d := Vec3{math.Cos(a), 0, math.Sin(a)}
				p0 := d.Mul(60).Add(V(0, y, 0))
				p1 := d.Mul(340).Add(V(0, y, 0))
				n := d.Cross(V(0, 1, 0))
				m.slab(p0.Add(V(0, 8, 0)), p0.Add(V(0, -8, 0)), p1.Add(V(0, -8, 0)), p1.Add(V(0, 8, 0)), n, 12, RGB(0.35, 0.35, 0.36))
			}
		}
		m.box(V(0, 0, 0), V(500, 6, 40), panel)
		m.loft([]Sec{{260, 0, 0, 25, 25}, {265, 0, 0, 22, 22}}, 12, RGB(1, 0.8, 0.5), 1.2, false)
		m.Lights = append(m.Lights, NavLight{V(0, 270, 0), RGB(0.2, 1, 0.3), 1.5, 0}, NavLight{V(0, -270, 0), RGB(1, 0.2, 0.1), 1.5, 0.5})
	}
	return m.finish()
}

// ---------------------------------------------------------------------------
// Rasteriser

type cv struct{ x, y, z float64 }

func (r *Renderer) drawMesh(mi MeshInst) {
	m := mi.M
	if m == nil {
		return
	}
	dist := mi.Pos.Len()
	if dist-m.Radius*mi.Scale > 1e5 {
		return
	}
	// lighting
	star := r.Sys.Star
	wpos := r.CamPos.Add(mi.Pos)
	irr, L := starIrradiance(star, wpos)
	sun := Blackbody(star.Temp).Mul(irr * r.Exposure * mi.Lit)
	amb := 0.02*math.Min(r.Exposure, 30) + 0.01
	// planetshine from the nearest large lit body
	var ps Col
	var psDir Vec3
	best := 0.0
	for _, b := range r.Sys.Bodies {
		if b.Kind == KStar || b.Kind == KStation || b.Kind == KCity || b.Radius < 100 {
			continue
		}
		v := b.Pos.Sub(wpos)
		d := v.Len()
		sa := (b.Radius / d) * (b.Radius / d)
		if sa > best {
			best = sa
			psDir = v.Mul(1 / d)
			bi, bl := starIrradiance(star, b.Pos)
			phase := 0.5 + 0.5*bl.Dot(psDir.Neg())
			ps = RGB(0.5, 0.6, 0.8).Mul(math.Min(sa, 1) * b.Albedo * bi * r.Exposure * phase * 0.8)
		}
	}
	if mi.Indoor {
		sun = RGB(1, 0.96, 0.9).Mul(0.9)
		L = mi.KeyDir
		amb = 0.14
		best = 0
	}
	sc := mi.Scale
	for _, t := range m.Tris {
		a := mi.Pos.Add(mi.Q.Rotate(t.A.Mul(sc)))
		b := mi.Pos.Add(mi.Q.Rotate(t.B.Mul(sc)))
		c := mi.Pos.Add(mi.Q.Rotate(t.C.Mul(sc)))
		n := b.Sub(a).Cross(c.Sub(a))
		nl := n.Len()
		if nl == 0 {
			continue
		}
		n = n.Mul(1 / nl)
		if n.Dot(a) > 0 {
			n = n.Neg()
		}
		ndl := math.Max(0, n.Dot(L))
		col := t.Col.MulC(sun.Mul(ndl)).Add(t.Col.Mul(amb))
		if best > 0 {
			col = col.Add(t.Col.MulC(ps.Mul(math.Max(0, n.Dot(psDir)))))
		}
		view := a.Neg().Norm()
		h := L.Add(view).Norm()
		sp := math.Pow(math.Max(0, n.Dot(h)), 40)
		if t.Glass {
			col = col.Add(sun.Mul(sp * 1.5)).Add(RGB(0.02, 0.05, 0.1).Mul(math.Min(r.Exposure, 10)))
		} else {
			col = col.Add(sun.Mul(sp * 0.15))
		}
		if t.Emit > 0 {
			e := float64(t.Emit)
			if t.Col.R < 0.6 || t.Col.B > t.Col.R { // engine nozzles
				e *= 0.25 + 1.5*mi.Glow
				col = col.Add(m.EngColOr().Mul(e))
			} else {
				col = col.Add(t.Col.Mul(e * math.Max(1, math.Min(r.Exposure, 5))))
			}
		}
		r.rasterTri(a, b, c, col)
	}
	// engine plumes
	if mi.Glow > 0.02 {
		for _, e := range m.Engines {
			p := mi.Pos.Add(mi.Q.Rotate(e.Mul(sc)))
			back := mi.Q.Rotate(V(0, -1, 0))
			for k := 0; k < 6; k++ {
				q := p.Add(back.Mul(m.EngineR * sc * float64(k) * 1.2 * mi.Glow))
				r.glowDisc(q, m.EngineR*sc*(1.4-0.18*float64(k)), m.EngColOr().Mul(mi.Glow*(1.3-0.2*float64(k))))
			}
		}
	}
	// navigation lights
	for _, l := range m.Lights {
		if mi.NoLights {
			break
		}
		ph := math.Mod(r.T/l.Period+l.Phase, 1)
		if ph > 0.15 {
			continue
		}
		p := mi.Pos.Add(mi.Q.Rotate(l.Pos.Mul(sc)))
		x, y, z, ok := r.project(p)
		if !ok {
			continue
		}
		ix, iy := int(x), int(y)
		if ix >= 0 && iy >= 0 && ix < r.W && iy < r.H && r.Depth[iy*r.W+ix] >= z*0.98 {
			r.point(p, 3, l.Col, z*0.98) // the light sits on the hull: same tolerance as above
		}
	}
}

func (m *Mesh) EngColOr() Col {
	if m.EngCol.R == 0 && m.EngCol.G == 0 && m.EngCol.B == 0 {
		return RGB(0.5, 0.75, 1)
	}
	return m.EngCol
}

func (r *Renderer) glowDisc(p Vec3, rad float64, c Col) {
	x, y, z, ok := r.project(p)
	if !ok {
		return
	}
	rp := rad / z * r.scale
	if rp < 0.4 {
		rp = 0.4
	}
	ry := rp / r.Aspect
	for py := int(y - ry - 1); py <= int(y+ry+1); py++ {
		for px := int(x - rp - 1); px <= int(x+rp+1); px++ {
			if px < 0 || py < 0 || px >= r.W || py >= r.H {
				continue
			}
			dx := (float64(px) + 0.5 - x) / rp
			dy := (float64(py) + 0.5 - y) / ry
			d2 := dx*dx + dy*dy
			if d2 > 1 {
				continue
			}
			i := py*r.W + px
			if r.Depth[i] < z*0.95 {
				continue
			}
			r.FB[i] = r.FB[i].Add(c.Mul((1 - d2) * (1 - d2)))
		}
	}
}

func (r *Renderer) rasterTri(a, b, c Vec3, col Col) {
	const near = 0.0003 // km
	in := [3]cv{
		{a.Dot(r.R), a.Dot(r.Up), a.Dot(r.F)},
		{b.Dot(r.R), b.Dot(r.Up), b.Dot(r.F)},
		{c.Dot(r.R), c.Dot(r.Up), c.Dot(r.F)},
	}
	// clip against near plane
	var poly [4]cv
	n := 0
	for i := 0; i < 3; i++ {
		p, q := in[i], in[(i+1)%3]
		pin, qin := p.z >= near, q.z >= near
		if pin {
			poly[n] = p
			n++
		}
		if pin != qin {
			t := (near - p.z) / (q.z - p.z)
			poly[n] = cv{p.x + (q.x-p.x)*t, p.y + (q.y-p.y)*t, near}
			n++
		}
	}
	if n < 3 {
		return
	}
	var sp [4][3]float64
	for i := 0; i < n; i++ {
		v := poly[i]
		sp[i] = [3]float64{r.cx + v.x/v.z*r.scale, r.cy - v.y/v.z*r.scale/r.Aspect, 1 / v.z}
	}
	r.fillTri(sp[0], sp[1], sp[2], col)
	if n == 4 {
		r.fillTri(sp[0], sp[2], sp[3], col)
	}
}

func (r *Renderer) fillTri(a, b, c [3]float64, col Col) {
	minX := int(math.Floor(math.Min(a[0], math.Min(b[0], c[0]))))
	maxX := int(math.Ceil(math.Max(a[0], math.Max(b[0], c[0]))))
	minY := int(math.Floor(math.Min(a[1], math.Min(b[1], c[1]))))
	maxY := int(math.Ceil(math.Max(a[1], math.Max(b[1], c[1]))))
	minX, minY = max(minX, 0), max(minY, 0)
	maxX, maxY = min(maxX, r.W-1), min(maxY, r.H-1)
	if minX > maxX || minY > maxY {
		return
	}
	area := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
	if math.Abs(area) < 1e-12 {
		return
	}
	inv := 1 / area
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			w0 := ((b[0]-px)*(c[1]-py) - (b[1]-py)*(c[0]-px)) * inv
			w1 := ((c[0]-px)*(a[1]-py) - (c[1]-py)*(a[0]-px)) * inv
			w2 := 1 - w0 - w1
			if w0 < 0 || w1 < 0 || w2 < 0 {
				continue
			}
			iz := w0*a[2] + w1*b[2] + w2*c[2]
			z := 1 / iz
			i := y*r.W + x
			if z < r.Depth[i] {
				r.Depth[i] = z
				r.FB[i] = col
			}
		}
	}
}
