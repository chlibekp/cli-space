package main

import (
	"math"
	"sync"
)

// Deferred, per-pixel shading for ship and station meshes.
//
// Triangles are rasterised into a small G-buffer (instance, triangle, model
// position, smooth normal). A parallel pass then shades each pixel with:
// procedural hull plating (panel lines, panel tone, vents, wear), a sun shadow
// map per mesh (self-shadowing: wings on the body, towers on the deck),
// Lambert + GGX-like specular with Fresnel, a planet-lit environment
// reflection and rim light, then emissive parts on top.

type meshCtx struct {
	mi       MeshInst
	sun      Col
	L        Vec3 // world dir to the light (camera frame)
	Lm       Vec3 // same in model space
	amb      float64
	ps       Col
	psDir    Vec3
	psM      Vec3
	camM     Vec3 // camera position in model space (metres)
	sm       *shadowMap
	panel    float64
	glow     float64
	exposure float64
}

type vnorm [3]Vec3

type shadowMap struct {
	L     Vec3
	u, v  Vec3
	R     float64
	S     int
	depth []float32
	texel float64
}

var (
	normCache   = map[*Mesh][]vnorm{}
	shadowCache = map[*Mesh]*shadowMap{}
	meshCacheMu sync.Mutex
)

// smoothNormals averages face normals of triangles that share a vertex and
// meet at less than ~38°. Windings are not consistent across the meshes, so
// normals are aligned by sign before summing; shading faces them to the eye.
func smoothNormals(m *Mesh) []vnorm {
	meshCacheMu.Lock()
	defer meshCacheMu.Unlock()
	if n, ok := normCache[m]; ok && len(n) == len(m.Tris) {
		return n
	}
	type key [3]int64
	q := func(p Vec3) key {
		return key{int64(math.Round(p.X * 200)), int64(math.Round(p.Y * 200)), int64(math.Round(p.Z * 200))}
	}
	fn := make([]Vec3, len(m.Tris))
	at := map[key][]int{}
	for i, t := range m.Tris {
		n := t.B.Sub(t.A).Cross(t.C.Sub(t.A))
		fn[i] = n // area weighted
		for _, p := range []Vec3{t.A, t.B, t.C} {
			k := q(p)
			at[k] = append(at[k], i)
		}
	}
	const crease = 0.79
	out := make([]vnorm, len(m.Tris))
	for i, t := range m.Tris {
		ni := fn[i].Norm()
		for j, p := range []Vec3{t.A, t.B, t.C} {
			s := Vec3{}
			for _, o := range at[q(p)] {
				no := fn[o]
				l := no.Len()
				if l == 0 {
					continue
				}
				d := ni.Dot(no) / l
				if d >= crease {
					s = s.Add(no)
				} else if d <= -crease {
					s = s.Sub(no)
				}
			}
			if s.Len() == 0 {
				s = ni
			}
			out[i][j] = s.Norm()
		}
	}
	normCache[m] = out
	return out
}

// getShadow returns the mesh's shadow map for light direction Lm (model
// space), rebuilding it when the light has moved.
func getShadow(m *Mesh, Lm Vec3) *shadowMap {
	meshCacheMu.Lock()
	sm := shadowCache[m]
	meshCacheMu.Unlock()
	if sm != nil && sm.L.Dot(Lm) > 0.99995 {
		return sm
	}
	S := 512
	if len(m.Tris) < 200 {
		S = 384
	}
	sm = &shadowMap{L: Lm, S: S, R: m.Radius * 1.02}
	up := V(0, 0, 1)
	if math.Abs(Lm.Z) > 0.9 {
		up = V(1, 0, 0)
	}
	sm.u = up.Cross(Lm).Norm()
	sm.v = Lm.Cross(sm.u)
	sm.texel = 2 * sm.R / float64(S)
	sm.depth = make([]float32, S*S)
	for i := range sm.depth {
		sm.depth[i] = -1e30
	}
	proj := func(p Vec3) [3]float64 {
		return [3]float64{(p.Dot(sm.u) + sm.R) / sm.texel, (p.Dot(sm.v) + sm.R) / sm.texel, p.Dot(Lm)}
	}
	for _, t := range m.Tris {
		if t.Glass && t.Emit > 0 {
			continue
		}
		a, b, c := proj(t.A), proj(t.B), proj(t.C)
		minX := max(0, int(math.Floor(min(a[0], min(b[0], c[0])))))
		maxX := min(S-1, int(math.Ceil(max(a[0], max(b[0], c[0])))))
		minY := max(0, int(math.Floor(min(a[1], min(b[1], c[1])))))
		maxY := min(S-1, int(math.Ceil(max(a[1], max(b[1], c[1])))))
		area := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		if math.Abs(area) < 1e-12 {
			continue
		}
		inv := 1 / area
		for y := minY; y <= maxY; y++ {
			py := float64(y) + 0.5
			for x := minX; x <= maxX; x++ {
				px := float64(x) + 0.5
				w0 := ((b[0]-px)*(c[1]-py) - (b[1]-py)*(c[0]-px)) * inv
				w1 := ((c[0]-px)*(a[1]-py) - (c[1]-py)*(a[0]-px)) * inv
				w2 := 1 - w0 - w1
				if w0 < -0.02 || w1 < -0.02 || w2 < -0.02 {
					continue
				}
				d := float32(w0*a[2] + w1*b[2] + w2*c[2])
				if i := y*S + x; d > sm.depth[i] {
					sm.depth[i] = d
				}
			}
		}
	}
	meshCacheMu.Lock()
	shadowCache[m] = sm
	meshCacheMu.Unlock()
	return sm
}

// lit returns the fraction of sunlight reaching model point p (3×3 PCF).
func (sm *shadowMap) lit(p, n Vec3) float64 {
	x := (p.Dot(sm.u)+sm.R)/sm.texel - 0.5
	y := (p.Dot(sm.v)+sm.R)/sm.texel - 0.5
	ndl := math.Abs(n.Dot(sm.L))
	bias := sm.texel * (1.2 + 2.5*math.Sqrt(max(0, 1-ndl*ndl))/max(ndl, 0.2))
	d := p.Dot(sm.L) + bias
	ix, iy := int(math.Floor(x)), int(math.Floor(y))
	s := 0.0
	for j := -1; j <= 1; j++ {
		for i := -1; i <= 1; i++ {
			xx, yy := ix+i, iy+j
			if xx < 0 || yy < 0 || xx >= sm.S || yy >= sm.S {
				s++
				continue
			}
			if d >= float64(sm.depth[yy*sm.S+xx]) {
				s++
			}
		}
	}
	return s / 9
}

// ---------------------------------------------------------------------------
// G-buffer

type gbuf struct {
	inst []int32
	tri  []int32
	p    []Vec3
	n    []Vec3
}

func (r *Renderer) gb() *gbuf {
	g := r.gbuf
	if g == nil || len(g.inst) != r.W*r.H {
		g = &gbuf{inst: make([]int32, r.W*r.H), tri: make([]int32, r.W*r.H), p: make([]Vec3, r.W*r.H), n: make([]Vec3, r.W*r.H)}
		r.gbuf = g
	}
	return g
}

type gv struct {
	x, y, z float64 // camera space
	p, n    Vec3    // model space attributes
}

func (r *Renderer) drawMeshes() {
	g := r.gb()
	for i := range g.inst {
		g.inst[i] = -1
	}
	var ctxs []*meshCtx
	touched := false
	for _, mi := range r.Meshes {
		if mi.M == nil || (mi.M == r.Skip && mi.M != nil) {
			continue
		}
		if !r.sphereInView(mi.Pos, mi.M.Radius*mi.Scale) {
			// wholly off screen or behind the camera: only its engine
			// plumes and lights might still reach into the picture
			r.meshExtras(mi)
			continue
		}
		c := r.meshContext(mi)
		if c == nil {
			continue
		}
		ctxs = append(ctxs, c)
		if r.rasterMesh(c, int32(len(ctxs)-1)) {
			touched = true
		}
	}
	if touched {
		r.shadeMeshes(ctxs)
	}
	for _, c := range ctxs {
		r.meshExtras(c.mi)
	}
}

// sphereInView reports whether a sphere (centre c relative to the camera,
// radius rad) can show in the picture: it is not wholly behind the camera or
// outside one of the four sides of the view.
func (r *Renderer) sphereInView(c Vec3, rad float64) bool {
	rad = rad*1.02 + 1e-6
	x, y, z := c.Dot(r.R), c.Dot(r.Up), c.Dot(r.F)
	if z < -rad {
		return false
	}
	tx := r.cx / r.scale            // tan of the half width
	ty := r.cy * r.Aspect / r.scale // tan of the half height
	kx, ky := math.Sqrt(1+tx*tx), math.Sqrt(1+ty*ty)
	if x-tx*z > rad*kx || -x-tx*z > rad*kx {
		return false
	}
	if y-ty*z > rad*ky || -y-ty*z > rad*ky {
		return false
	}
	return true
}

func (r *Renderer) meshContext(mi MeshInst) *meshCtx {
	m := mi.M
	dist := mi.Pos.Len()
	if dist-m.Radius*mi.Scale > 1e5 {
		return nil
	}
	star := r.Sys.Star
	wpos := r.CamPos.Add(mi.Pos)
	irr, L := starIrradiance(star, wpos)
	c := &meshCtx{mi: mi, L: L, exposure: r.Exposure}
	c.sun = Blackbody(star.Temp).Mul(irr * r.Exposure * mi.Lit)
	c.amb = 0.02*min(r.Exposure, 30) + 0.01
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
			c.psDir = v.Mul(1 / d)
			bi, bl := starIrradiance(star, b.Pos)
			phase := 0.5 + 0.5*bl.Dot(c.psDir.Neg())
			tint := RGB(0.5, 0.6, 0.8)
			if b.Name != "Earth" {
				tint = RGB(0.75, 0.65, 0.5)
			}
			c.ps = tint.Mul(min(sa, 1) * b.Albedo * bi * r.Exposure * phase * 0.8)
		}
	}
	if mi.Indoor {
		c.sun = RGB(1, 0.96, 0.9).Mul(0.9)
		c.L = mi.KeyDir
		c.amb = 0.14
		c.ps = Col{}
	}
	qi := mi.Q.Conj()
	c.Lm = qi.Rotate(c.L).Norm()
	c.psM = qi.Rotate(c.psDir)
	c.camM = qi.Rotate(mi.Pos.Neg()).Mul(1 / mi.Scale)
	c.panel = max(1.1, m.Radius/22)
	// shadows only when the mesh is big enough on screen to show them
	if px := m.Radius * mi.Scale / max(dist, 1e-9) * r.scale; px > 12 && c.sun.Lum() > 0 {
		c.sm = getShadow(m, c.Lm)
	}
	return c
}

// rasterMesh fills the G-buffer with one instance's triangles.
func (r *Renderer) rasterMesh(c *meshCtx, id int32) bool {
	mi := c.mi
	m := mi.M
	ns := smoothNormals(m)
	sc := mi.Scale
	any := false
	for ti, t := range m.Tris {
		a := mi.Pos.Add(mi.Q.Rotate(t.A.Mul(sc)))
		b := mi.Pos.Add(mi.Q.Rotate(t.B.Mul(sc)))
		cc := mi.Pos.Add(mi.Q.Rotate(t.C.Mul(sc)))
		in := [3]gv{
			{a.Dot(r.R), a.Dot(r.Up), a.Dot(r.F), t.A, ns[ti][0]},
			{b.Dot(r.R), b.Dot(r.Up), b.Dot(r.F), t.B, ns[ti][1]},
			{cc.Dot(r.R), cc.Dot(r.Up), cc.Dot(r.F), t.C, ns[ti][2]},
		}
		if r.rasterG(in, id, int32(ti)) {
			any = true
		}
	}
	return any
}

func (r *Renderer) rasterG(in [3]gv, id, ti int32) bool {
	const near = 0.0003
	var poly [4]gv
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
			poly[n] = gv{p.x + (q.x-p.x)*t, p.y + (q.y-p.y)*t, near, p.p.Add(q.p.Sub(p.p).Mul(t)), p.n.Add(q.n.Sub(p.n).Mul(t))}
			n++
		}
	}
	if n < 3 {
		return false
	}
	var sp [4][3]float64
	for i := 0; i < n; i++ {
		v := poly[i]
		sp[i] = [3]float64{r.cx + v.x/v.z*r.scale, r.cy - v.y/v.z*r.scale/r.Aspect, 1 / v.z}
	}
	ok := r.fillG(sp[0], sp[1], sp[2], poly[0], poly[1], poly[2], id, ti)
	if n == 4 && r.fillG(sp[0], sp[2], sp[3], poly[0], poly[2], poly[3], id, ti) {
		ok = true
	}
	return ok
}

func (r *Renderer) fillG(a, b, c [3]float64, va, vb, vc gv, id, ti int32) bool {
	minX := int(math.Floor(min(a[0], min(b[0], c[0]))))
	maxX := int(math.Ceil(max(a[0], max(b[0], c[0]))))
	minY := int(math.Floor(min(a[1], min(b[1], c[1]))))
	maxY := int(math.Ceil(max(a[1], max(b[1], c[1]))))
	minX, minY = max(minX, 0), max(minY, 0)
	maxX, maxY = min(maxX, r.W-1), min(maxY, r.H-1)
	if minX > maxX || minY > maxY {
		return false
	}
	area := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
	if math.Abs(area) < 1e-12 {
		return false
	}
	g := r.gbuf
	inv := 1 / area
	hit := false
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
			p0, p1, p2 := w0*a[2], w1*b[2], w2*c[2]
			iz := p0 + p1 + p2
			z := 1 / iz
			i := y*r.W + x
			if z < r.Depth[i] && !r.hidden(i) {
				r.Depth[i] = z
				k0, k1, k2 := p0*z, p1*z, p2*z
				g.inst[i], g.tri[i] = id, ti
				g.p[i] = va.p.Mul(k0).Add(vb.p.Mul(k1)).Add(vc.p.Mul(k2))
				g.n[i] = va.n.Mul(k0).Add(vb.n.Mul(k1)).Add(vc.n.Mul(k2))
				hit = true
			}
		}
	}
	return hit
}

func (r *Renderer) shadeMeshes(ctxs []*meshCtx) {
	g := r.gbuf
	parRows(r.H, func(y0, y1 int) {
		for i := y0 * r.W; i < y1*r.W; i++ {
			id := g.inst[i]
			if id < 0 {
				continue
			}
			c := ctxs[id]
			r.FB[i] = c.shade(&c.mi.M.Tris[g.tri[i]], g.p[i], g.n[i])
		}
	})
}

// hull returns plating detail at model point p with normal n:
// albedo multiplier, roughness 0..1, and a cavity term for panel seams.
func (c *meshCtx) hull(p, n Vec3) (alb, rough, cav float64) {
	P := c.panel
	// triplanar: project on the dominant axis
	ax, ay, az := math.Abs(n.X), math.Abs(n.Y), math.Abs(n.Z)
	var u, v float64
	var face int
	switch {
	case az >= ax && az >= ay:
		u, v, face = p.Y, p.X, 0
	case ax >= ay:
		u, v, face = p.Y, p.Z, 1
	default:
		u, v, face = p.X, p.Z, 2
	}
	// staggered plates, 2:1
	pw, ph := P*2, P
	row := math.Floor(v / ph)
	off := 0.0
	if int(row)&1 == 1 {
		off = pw * 0.5
	}
	col := math.Floor((u + off) / pw)
	fu := (u+off)/pw - col
	fv := v/ph - row
	h := hash3(int(col), int(row), face)
	tone := hashf(h)
	alb = 0.9 + 0.16*tone
	rough = 0.35 + 0.3*hashf(h*2654435761)
	// seam lines
	lw := 0.022
	e := min(min(fu, 1-fu)*pw/ph, min(fv, 1-fv))
	cav = 1
	if e < lw {
		cav = 0.45 + 0.55*e/lw
	}
	// sub-panels / vents on some plates
	switch {
	case tone < 0.07:
		// louvred vent
		if fu > 0.15 && fu < 0.85 && fv > 0.2 && fv < 0.8 {
			if math.Mod(fv*9, 1) < 0.45 {
				cav *= 0.35
			} else {
				cav *= 0.8
			}
			rough = 0.8
		}
	case tone > 0.93:
		// inset hatch with a frame
		if fu > 0.2 && fu < 0.8 && fv > 0.15 && fv < 0.85 {
			alb *= 0.82
			if fu < 0.23 || fu > 0.77 || fv < 0.19 || fv > 0.81 {
				cav *= 0.5
			}
		}
	case tone > 0.8:
		// rivet row along the plate edge
		if fv < 0.12 && math.Mod(fu*14, 1) < 0.18 {
			cav *= 0.7
		}
	}
	// wear and grime, large scale
	w := Noise3(p.X/(P*3.1), p.Y/(P*3.1), p.Z/(P*3.1))*0.5 + Noise3(p.X/(P*0.7), p.Y/(P*0.7), p.Z/(P*0.7))*0.25
	alb *= 1 - 0.13*clamp(w+0.2, 0, 1)
	rough = clamp(rough+0.25*w, 0.15, 0.95)
	return
}

func (c *meshCtx) shade(t *Tri, p, n Vec3) Col {
	mi := c.mi
	m := mi.M
	n = n.Norm()
	V := c.camM.Sub(p).Norm()
	if n.Dot(V) < 0 {
		n = n.Neg()
	}
	base := t.Col
	alb, rough, cav := 1.0, 0.5, 1.0
	metal := 0.0
	if !t.Glass && t.Emit == 0 {
		alb, rough, cav = c.hull(p, n)
		// darker, saturated colours read as bare metal; light ones as paint
		if base.Lum() < 0.15 {
			metal = 0.7
		}
	}
	if t.Glass {
		rough = 0.08
	}
	ndl := n.Dot(c.Lm)
	shadow := 1.0
	if c.sm != nil && ndl > 0 {
		shadow = c.sm.lit(p, n)
	}
	diff := max(0, ndl) * shadow
	// lift the terminator a little (soft wrap) so curved hulls read well
	diff = diff*0.9 + 0.1*max(0, (ndl+0.3)/1.3)*shadow
	albedo := base.Mul(alb * cav)
	kd := 1 - metal
	col := albedo.MulC(c.sun).Mul(diff * kd)
	col = col.Add(albedo.Mul(c.amb * cav))
	if c.ps.Lum() > 0 {
		col = col.Add(albedo.MulC(c.ps).Mul(max(0, n.Dot(c.psM)) * cav))
	}
	// specular: normalised Blinn-Phong as a cheap GGX stand-in
	H := c.Lm.Add(V).Norm()
	nh := max(0, n.Dot(H))
	sp := 2 / (rough*rough*rough + 0.002)
	nv := max(0, n.Dot(V))
	F0 := 0.04*(1-metal) + metal*0.6
	fres := F0 + (1-F0)*math.Pow(1-nv, 5)
	if t.Glass {
		fres = 0.06 + 0.94*math.Pow(1-nv, 5)
	}
	spec := math.Pow(nh, sp) * (sp + 8) / 25 * fres * shadow * max(0, ndl)
	specCol := c.sun
	if metal > 0 {
		specCol = specCol.MulC(base.Mul(0.5).Add(RGB(0.5, 0.5, 0.5)))
	}
	col = col.Add(specCol.Mul(spec * cav))
	// environment: reflection of the nearby planet and faint starlight rim
	R := n.Mul(2 * n.Dot(V)).Sub(V)
	env := RGB(0.01, 0.012, 0.02).Mul(min(c.exposure, 20))
	if c.ps.Lum() > 0 {
		k := max(0, R.Dot(c.psM))
		env = env.Add(c.ps.Mul(math.Pow(k, 1+6*rough) * 1.6))
	}
	gloss := (1 - rough) * (1 - rough)
	col = col.Add(env.Mul(fres * (0.35 + 0.65*gloss) * cav))
	if t.Glass {
		col = col.Add(RGB(0.02, 0.05, 0.1).Mul(min(c.exposure, 10)))
	}
	if t.Emit > 0 {
		e := float64(t.Emit)
		if t.Col.R < 0.6 || t.Col.B > t.Col.R { // engine nozzles
			e *= 0.25 + 1.5*mi.Glow
			// fan triangles start at the nozzle centre: hot core, blue
			// falloff and a dark lip at the rim
			rr := 0.0
			if rl := t.B.Sub(t.A).Len(); rl > 0 {
				rr = clamp(p.Sub(t.A).Len()/rl, 0, 1)
			}
			ec := m.EngColOr()
			core := RGB(1, 0.97, 0.9).Lerp(ec, clamp(rr*1.6, 0, 1))
			fall := (1 - rr*rr) * 1.6
			if rr > 0.84 {
				fall = 0.03
				col = col.Mul(0.4)
			}
			col = col.Add(core.Mul(e * fall))
		} else {
			col = col.Add(t.Col.Mul(e * max(1, min(c.exposure, 5))))
		}
	}
	return col
}

// meshExtras draws engine plumes and blinking navigation lights.
func (r *Renderer) meshExtras(mi MeshInst) {
	m := mi.M
	sc := mi.Scale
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
			r.point(p, 3, l.Col, z*0.98)
		}
	}
}
