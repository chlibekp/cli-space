package main

import (
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type ProjInfo struct {
	X, Y   float64
	Z      float64
	On     bool    // in front of camera and inside screen
	Front  bool    // in front of camera
	RadPx  float64 // projected radius in pixels
	Dist   float64
	Mag    float64 // apparent magnitude when rendered as a point
	Hidden bool    // occluded by a nearer body
}

type MeshInst struct {
	M        *Mesh
	Pos      Vec3 // camera relative (km)
	Q        Quat
	Scale    float64 // mesh units -> km
	Glow     float64 // engine glow 0..1
	Lit      float64 // sunlight visibility
	NoLights bool
	Indoor   bool // lit by interior lights from KeyDir instead of the star
	KeyDir   Vec3
}

type Renderer struct {
	shMu   sync.Mutex     // guards shMap
	shMap  *shipShadowMap // the player's ship seen from the sun
	W, H   int
	Aspect float64 // pixel height / width
	FB     []Col
	Depth  []float64
	tmp    []Col

	U        *Universe
	Sys      *System
	CamPos   Vec3 // system local
	CamQ     Quat
	R, F, Up Vec3
	FOV      float64
	tanH     float64
	scale    float64
	cx, cy   float64
	pixAng   float64
	T        float64

	Exposure  float64
	StarDim   float64 // global dimming of the star layer (daylight)
	Proj      map[*Body]ProjInfo
	Meshes    []MeshInst
	gbuf      *gbuf
	Player    PlayerInfo
	gcPrev    *groundCtx
	QTEffect  float64 // 0..1 radial streak strength
	JumpTint  float64
	SunScreen []sunGlare
	workers   int
	milky     *Tex
	// adaptive sampling (see traceAdaptive)
	Adaptive bool
	aCol     []Col
	aDep     []float64
	aSt      []uint8
	aTm      [][3]uint8
	inAtmo   float64
	IMask    []bool // interior pixels that are solid (not window or open space)
	// visibility mask: while visOn, only pixels with Vis set are drawn (the
	// rest are hidden behind an interior traced first)
	Vis    []bool
	visOn  bool
	iAcc   []Col // traced interior: its own light,
	iTr    []Col // how much of the picture behind shows through,
	iDep   []float64
	NoPost bool  // Render leaves out glare and bloom (drawn after the interior)
	Indoor bool  // the camera is inside an interior
	Skip   *Mesh // mesh not to draw (the structure the camera is inside)

	// GPU rendering (see gpuscene.go)
	GPU   bool     // the window can draw Earth and post-processing on the GPU
	gpuOn bool     // this frame does
	G     gpuFrame // what the frame hands to the GPU
	ovOn  bool     // drawing an interior overlay
	ovTr  []Col    // overlay: how much of the picture behind shows through
	bgFB  []Col    // overlay: the picture behind
	bgDep []float64
}

type sunGlare struct {
	x, y, ang, inten float64
	col              Col
	front            bool
	dir              Vec3
}

func NewRenderer(u *Universe) *Renderer {
	r := &Renderer{U: u, FOV: 75 * deg, Aspect: 1, Proj: map[*Body]ProjInfo{}}
	r.workers = runtime.NumCPU()
	if r.workers > 16 {
		r.workers = 16
	}
	r.milky = buildMilkyWay(512, 256)
	r.Adaptive = dbgFlags["adaptive"]
	return r
}

func (r *Renderer) Resize(w, h int, aspect float64) {
	if w == r.W && h == r.H && aspect == r.Aspect {
		return
	}
	r.W, r.H, r.Aspect = w, h, aspect
	r.FB = make([]Col, w*h)
	r.tmp = make([]Col, w*h)
	r.Depth = make([]float64, w*h)
}

func (r *Renderer) parallel(n int, f func(y0, y1 int)) { parRows(n, f) }

// hidden reports whether pixel i is covered by something drawn later (an
// interior wall), so there is no need to trace it.
func (r *Renderer) hidden(i int) bool { return r.visOn && !r.Vis[i] }

func (r *Renderer) setupCamera() {
	r.R, r.F, r.Up = r.CamQ.Right(), r.CamQ.Fwd(), r.CamQ.Up()
	r.tanH = math.Tan(r.FOV / 2)
	r.cx, r.cy = float64(r.W)/2, float64(r.H)/2
	r.scale = r.cx / r.tanH
	r.pixAng = 2 * r.tanH / float64(r.W) * math.Sqrt(r.Aspect) // geometric mean of pixel width and height
}

func (r *Renderer) project(v Vec3) (x, y, z float64, ok bool) {
	z = v.Dot(r.F)
	if z <= 1e-12 {
		return 0, 0, z, false
	}
	x = r.cx + v.Dot(r.R)/z*r.scale
	y = r.cy - v.Dot(r.Up)/z*r.scale/r.Aspect
	return x, y, z, true
}

func (r *Renderer) rayDir(px, py float64) Vec3 {
	sx := (px - r.cx) / r.scale
	sy := (r.cy - py) * r.Aspect / r.scale
	return r.F.Add(r.R.Mul(sx)).Add(r.Up.Mul(sy)).Norm()
}

// starMagIntensity maps an apparent magnitude to display intensity for point sources.
func starMagIntensity(m float64) float64 {
	return 2.0 * math.Pow(10, -0.22*m)
}

// ---------------------------------------------------------------------------

func (r *Renderer) Render() {
	r.setupCamera()
	for i := range r.FB {
		r.FB[i] = Col{}
		r.Depth[i] = math.Inf(1)
	}
	for k := range r.Proj {
		delete(r.Proj, k)
	}
	r.computeExposure()
	curGround = nil
	r.gpuOn = r.gpuActive()
	r.G.earth.On, r.G.ov, r.G.glow, r.G.glare, r.G.fade = false, false, Col{}, r.G.glare[:0], 0
	r.drawBackground()
	r.drawBodies()
	if r.QTEffect > 0.01 {
		r.radialBlur(r.QTEffect)
	}
	r.drawMeshes()
	if r.NoPost {
		return
	}
	r.finishPost()
}

func (r *Renderer) camAbs() Vec3 { return r.Sys.Pos.Add(r.CamPos) }

func (r *Renderer) computeExposure() {
	// eye adaptation to the local star's irradiance
	st := r.Sys.Star
	d := st.Pos.Sub(r.CamPos).Len() / AU
	lum := math.Pow(10, -0.4*(st.AbsMag-4.83))
	irr := lum / max(d*d, 1e-6)
	e := 1 / max(irr, 1e-9)
	e = math.Pow(clamp(e, 0.05, 5000), 0.75)
	// eye adaptation: inside a daylit atmosphere (stars washed out) open up a little
	e *= 1 + 0.8*(1-clamp(r.StarDim, 0, 1))
	r.Exposure = e
}

// irradiance (relative to the Sun at 1 AU) from star s at system-local point p
func starIrradiance(s *Body, p Vec3) (float64, Vec3) {
	v := s.Pos.Sub(p)
	d := v.Len()
	lum := math.Pow(10, -0.4*(s.AbsMag-4.83))
	da := d / AU
	return lum / max(da*da, 1e-12), v.Mul(1 / d)
}

// ---------------------------------------------------------------------------
// Background: Milky Way + stars

func buildMilkyWay(w, h int) *Tex {
	t := &Tex{W: w, H: h, Pix: make([]Col, w*h)}
	var wg sync.WaitGroup
	for y := 0; y < h; y++ {
		wg.Add(1)
		go func(y int) {
			defer wg.Done()
			b := (0.5 - (float64(y)+0.5)/float64(h)) * math.Pi
			for x := 0; x < w; x++ {
				l := ((float64(x)+0.5)/float64(w))*2*math.Pi - math.Pi
				dir := Vec3{math.Cos(b) * math.Cos(l), math.Cos(b) * math.Sin(l), math.Sin(b)}
				cl := math.Cos(l / 2)
				bulge := math.Exp(-(l*l)/0.6-(b*b)/0.04) * 1.2
				width := 0.10 + 0.05*cl*cl
				disk := math.Exp(-(b*b)/(width*width)) * (0.35 + 0.65*cl*cl)
				n := FBM(dir.Mul(6), 6, 2, 0.55)
				n2 := FBM(dir.Mul(14).Add(V(4, 4, 4)), 4, 2, 0.5)
				dust := smoothstep(-0.05, 0.35, n+0.25*n2) * math.Exp(-(b*b)/(0.035*0.035)*0.5)
				inten := (disk*(0.75+0.5*n2) + bulge) * (1 - 0.8*dust)
				inten += 0.012 * (1 + n)
				warm := clamp(bulge*2+0.2*cl*cl, 0, 1)
				c := RGB(0.7, 0.78, 1.0).Lerp(RGB(1.0, 0.85, 0.65), warm)
				t.Pix[y*w+x] = c.Mul(inten * 0.05)
			}
		}(y)
	}
	wg.Wait()
	return t
}

func (r *Renderer) drawBackground() {
	gx := galCentre
	gz := galPole
	gy := gz.Cross(gx).Norm()
	dim := r.StarDim
	r.parallel(r.H, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			for px := 0; px < r.W; px++ {
				if r.hidden(py*r.W + px) {
					continue
				}
				d := r.rayDir(float64(px)+0.5, float64(py)+0.5)
				b := math.Asin(clamp(d.Dot(gz), -1, 1))
				l := math.Atan2(d.Dot(gy), d.Dot(gx))
				u := (l + math.Pi) / (2 * math.Pi)
				v := 0.5 - b/math.Pi
				r.FB[py*r.W+px] = r.milky.Sample(u, v).Mul(dim)
			}
		}
	})
	// procedural faint stars (at infinity); fewer and dimmer on small screens
	mlim := 5.0 + 2.5*math.Log10(max(float64(r.W)*float64(r.H)/(r.Aspect*r.Aspect), 1000)/20000)
	mlim += 1.2 * math.Log10(75*deg/r.FOV)
	for _, s := range r.U.Bg {
		if s.Mag > mlim {
			continue
		}
		f := smoothstep(mlim, mlim-1.5, s.Mag)
		r.point(s.Dir.Mul(1e20), starMagIntensity(s.Mag)*dim*f, s.Col, math.Inf(1))
	}
	cam := r.camAbs()
	// catalogue stars with parallax
	for _, s := range r.U.Cat {
		v := s.Dir.Mul(s.Dist).Sub(cam)
		d := v.Len()
		m := s.AbsMag + 5*math.Log10(d/LY/3.26156) - 5
		r.point(v, starMagIntensity(m)*dim, s.Col, math.Inf(1))
	}
	// stars of other systems
	for _, sys := range r.U.Systems {
		if sys == r.Sys {
			continue
		}
		for _, b := range sys.Bodies {
			if b.Kind != KStar {
				continue
			}
			v := b.Abs().Sub(cam)
			d := v.Len()
			m := b.AbsMag + 5*math.Log10(d/LY/3.26156) - 5
			x, y, z, ok := r.project(v)
			r.Proj[b] = ProjInfo{X: x, Y: y, Z: z, Front: ok, On: ok && x >= 0 && y >= 0 && x < float64(r.W) && y < float64(r.H), Dist: d, Mag: m}
			r.point(v, starMagIntensity(m)*dim, Blackbody(b.Temp), math.Inf(1))
		}
	}
}

// point splats a point source.
func (r *Renderer) point(v Vec3, inten float64, c Col, dist float64) {
	x, y, z, ok := r.project(v)
	if !ok || inten < 0.004 {
		return
	}
	ix, iy := int(x), int(y)
	if ix < 0 || iy < 0 || ix >= r.W || iy >= r.H {
		return
	}
	i := iy*r.W + ix
	if r.Depth[i] < min(z, dist) {
		return
	}
	if inten > 8 {
		inten = 8
	}
	c = c.Lerp(Col{1, 1, 1}, 0.45)
	add := c.Mul(inten)
	r.FB[i] = r.FB[i].Add(add)
	// with the GPU drawing Earth later, points need a depth to stay in
	// front of it (or behind)
	z = min(z, dist)
	put := func(j int, g Col) {
		r.FB[j] = r.FB[j].Add(g)
		if r.gpuOn && r.Depth[j] > z {
			r.Depth[j] = z
		}
	}
	put(i, Col{})
	if inten > 1.2 {
		g := c.Mul(min(inten*0.12, 3))
		if ix > 0 {
			put(i-1, g)
		}
		if ix < r.W-1 {
			put(i+1, g)
		}
		if iy > 0 {
			put(i-r.W, g)
		}
		if iy < r.H-1 {
			put(i+r.W, g)
		}
	}
}

// ---------------------------------------------------------------------------
// Bodies

type bodyCtx struct {
	b         *Body
	c         Vec3 // centre relative to camera
	oS        Vec3 // camera relative to centre in scaled body space
	k         float64
	R, Ra, Rc float64
	dist      float64
	L         Vec3 // world sun direction (from body)
	LS        Vec3 // sun direction in scaled body space
	sunCol    Col  // irradiance * colour * exposure
	sunAng    float64
	sunDist   float64
	star      *Body
	occ       []*Body
	atmo      *Atmos
	odLUT     *odTable
	clouds    bool
	bbox      [4]int
	isStar    bool
	starCol   Col
	starInt   float64
	psDir     Vec3  // direction to the parent planet (planetshine)
	psCol     Col   // planetshine irradiance * exposure
	nearOnly  bool  // GPU frame: trace only the nearby 3D city
	terr      *tGen // Earth's terrain cache (nil elsewhere)
	terrMarch bool  // rays are marched through the terrain
	camAlt    float64
}

func (r *Renderer) drawBodies() {
	var list []*bodyCtx
	cam := r.CamPos
	star := r.Sys.Star
	for _, b := range r.Sys.Bodies {
		if b.Kind == KCity {
			continue
		}
		c := b.Pos.Sub(cam)
		dist := c.Len()
		x, y, z, front := r.project(c)
		pi := ProjInfo{X: x, Y: y, Z: z, Front: front, Dist: dist}
		pi.On = front && x >= 0 && y >= 0 && x < float64(r.W) && y < float64(r.H)
		if b.Kind == KStation {
			// stations are drawn as meshes when close, points when far
			radPx := b.Radius / max(dist, 1e-9) * r.scale
			pi.RadPx = radPx
			if radPx < 1.5 {
				irr, L := starIrradiance(star, b.Pos)
				phase := 0.5 + 0.5*L.Dot(c.Neg().Norm())
				m := -26.74 - 2.5*math.Log10(0.4*phase*math.Pow(b.Radius/dist, 2)*irr+1e-30)
				pi.Mag = m
				if front {
					r.point(c, starMagIntensity(m)*max(r.StarDim, 0.02), RGB(1, 0.97, 0.92), z)
				}
			} else {
				r.Meshes = append(r.Meshes, MeshInst{M: b.Mesh, Pos: c, Q: b.Q, Scale: 0.001, Lit: r.sunVisibility(b.Pos)})
			}
			r.Proj[b] = pi
			continue
		}
		R := b.Radius
		ang := math.Asin(clamp(R/dist, 0, 1))
		radPx := math.Tan(ang) * r.scale
		if R >= dist {
			radPx = 1e9
		}
		pi.RadPx = radPx
		bound := R
		if b.Atmo != nil {
			bound += b.Atmo.H
		}
		if b.Ring != nil {
			bound = max(bound, b.Ring.Outer)
		}
		if b.Kind == KStar {
			bound = R * 1.02
		}
		if radPx < 0.6 && bound/dist*r.scale < 0.8 {
			// unresolved: draw as a point source
			var m float64
			var col Col
			if b.Kind == KStar {
				m = b.AbsMag + 5*math.Log10(max(dist/LY/3.26156, 1e-12)) - 5
				col = Blackbody(b.Temp)
			} else {
				irr, L := starIrradiance(star, b.Pos)
				phaseAng := math.Acos(clamp(L.Dot(c.Neg().Norm()), -1, 1))
				phase := (math.Sin(phaseAng) + (math.Pi-phaseAng)*math.Cos(phaseAng)) / math.Pi
				m = -26.74 - 2.5*math.Log10(b.Albedo*phase*math.Pow(R/dist, 2)*irr+1e-30)
				smp := surfaceSample(b, V(1, 0, 0), 1, r.T, 1)
				col = smp.Albedo
				mx := max(float64(col.R), max(float64(col.G), float64(col.B)))
				if mx > 0 {
					col = col.Mul(1 / mx)
				}
				col = col.Lerp(RGB(1, 1, 1), 0.4)
			}
			pi.Mag = m
			r.Proj[b] = pi
			if front {
				r.point(c, starMagIntensity(m)*max(r.StarDim, 0.02), col, z)
			}
			continue
		}
		r.Proj[b] = pi
		bc := r.makeCtx(b, c, dist)
		if b.Surf == SEarth {
			r.setupGround(bc)
			if r.gpuOn {
				// the GPU draws Earth; the CPU only traces the nearby 3D city
				r.fillEarth(bc)
				gpuEarthBody = b
				if gc := curGround; gc == nil || !gc.on3D {
					continue
				}
				bc.nearOnly = true
			}
		}
		// bounding box
		boundAng := math.Asin(clamp(bound/dist, 0, 1))
		full := bound >= dist*0.95 || boundAng > 0.6 || !front
		if !full {
			// angle between view axis and centre
			cosA := c.Dot(r.F) / dist
			if cosA < math.Cos(r.FOV*0.9+boundAng) {
				continue
			}
			rp := math.Tan(boundAng)*r.scale*1.15 + 2
			// account for projection stretch off-axis
			stretch := 1 / max(cosA*cosA, 0.2)
			rp *= stretch
			bc.bbox = [4]int{int(x - rp), int(y - rp/r.Aspect), int(x + rp + 1), int(y + rp/r.Aspect + 1)}
		} else {
			bc.bbox = [4]int{0, 0, r.W, r.H}
		}
		bc.bbox[0] = max(bc.bbox[0], 0)
		bc.bbox[1] = max(bc.bbox[1], 0)
		bc.bbox[2] = min(bc.bbox[2], r.W)
		bc.bbox[3] = min(bc.bbox[3], r.H)
		if bc.bbox[0] >= bc.bbox[2] || bc.bbox[1] >= bc.bbox[3] {
			continue
		}
		list = append(list, bc)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].dist > list[j].dist })
	for _, bc := range list {
		r.traceBody(bc)
	}
	if r.gpuOn && r.G.earth.On {
		r.hideBehindEarth()
	}
	// mark hidden projections (behind a nearer resolved body)
	for b, pi := range r.Proj {
		if !pi.On {
			continue
		}
		ix, iy := int(pi.X), int(pi.Y)
		if ix >= 0 && iy >= 0 && ix < r.W && iy < r.H {
			if r.Depth[iy*r.W+ix] < pi.Z*0.999 && (b.Kind == KStation || pi.RadPx < 0.6) {
				pi.Hidden = true
				r.Proj[b] = pi
			}
		}
	}
}

func (r *Renderer) makeCtx(b *Body, c Vec3, dist float64) *bodyCtx {
	bc := &bodyCtx{b: b, c: c, dist: dist, R: b.Radius}
	bc.k = 1 / (1 - b.Flat)
	o := c.Neg()
	bc.oS = Vec3{o.Dot(b.AX), o.Dot(b.AY), o.Dot(b.AZ) * bc.k}
	star := r.Sys.Star
	if b.Kind == KStar {
		bc.isStar = true
		bc.starCol = Blackbody(b.Temp)
		// surface brightness grows with temperature (normalised to the Sun)
		bc.starInt = 6 * math.Pow(b.Temp/5772, 4) / math.Pow(b.Temp/5772, 3.2)
		return bc
	}
	irr, L := starIrradiance(star, b.Pos)
	bc.L = L
	bc.LS = Vec3{L.Dot(b.AX), L.Dot(b.AY), L.Dot(b.AZ) * bc.k}.Norm()
	bc.star = star
	bc.sunDist = star.Pos.Sub(b.Pos).Len()
	bc.sunAng = star.Radius / bc.sunDist
	bc.sunCol = Blackbody(star.Temp).Mul(irr * r.Exposure)
	if b.Atmo != nil {
		bc.atmo = b.Atmo
		bc.Ra = b.Radius + b.Atmo.H
		bc.odLUT = getODTable(b.Atmo, bc.R, bc.Ra)
		bc.clouds = b.Atmo.Clouds && !dbgFlags["noclouds"]
		bc.Rc = b.Radius + 5
	}
	bc.camAlt = bc.oS.Len() - bc.R
	if b.Surf == SEarth && elevPix != nil && !dbgFlags["noterrain"] && bc.camAlt < 4000 {
		key := Vec3{bc.oS.X, bc.oS.Y, bc.oS.Z * bc.k}
		agl := bc.camAlt * 1000
		if g := earthTerrain.cur.Load(); g != nil {
			if x, y, ok := g.project(key.Norm()); ok {
				agl -= g.height(x, y, 4)
			}
		}
		minS := max(agl, 1) * r.pixAng
		if terrainSync {
			earthTerrain.settle(key, minS)
		} else {
			earthTerrain.update(key, minS)
		}
		bc.terr = earthTerrain.cur.Load()
		bc.terrMarch = bc.terr != nil && bc.camAlt < 300
	}
	// planetshine: sunlight reflected by the parent planet onto a moon. Exaggerated
	// (eye adaptation) so the night side of a moon is faintly visible, as in reality.
	if p := b.Parent; p != nil && p.Kind == KPlanet || p != nil && p.Kind == KDwarf {
		v := p.Pos.Sub(b.Pos)
		dp := v.Len()
		bc.psDir = v.Mul(1 / dp)
		pirr, pL := starIrradiance(star, p.Pos)
		phase := 0.5 * (1 + pL.Dot(bc.psDir.Neg()))
		alb := p.Albedo
		if alb == 0 {
			alb = 0.3
		}
		e := pirr * alb * (p.Radius / dp) * (p.Radius / dp) * phase * 700
		pc := RGB(0.75, 0.85, 1)
		if p.Tint != (Col{}) {
			pc = p.Tint
		}
		bc.psCol = pc.Mul(e * r.Exposure)
	}
	// shadow casters
	add := func(o *Body) {
		if o != nil && o != b && o.Kind != KStation && o.Kind != KCity && o.Kind != KStar && o.Radius > 0 {
			bc.occ = append(bc.occ, o)
		}
	}
	add(b.Parent)
	for _, ch := range b.Children {
		add(ch)
	}
	if b.Parent != nil && b.Parent.Kind != KStar {
		for _, s := range b.Parent.Children {
			add(s)
		}
	}
	return bc
}

// sphere intersection in scaled space, returns near and far t (world units because
// direction is not renormalised).
func sphereHit(o, d Vec3, R float64) (t0, t1 float64, ok bool) {
	a := d.Len2()
	b := o.Dot(d)
	cr := o.Cross(d).Len2()
	disc := a*R*R - cr
	if disc < 0 {
		return 0, 0, false
	}
	sq := math.Sqrt(disc)
	if b <= 0 {
		t0 = (-b - sq) / a
		c := o.Len2() - R*R
		if t0 != 0 {
			t1 = c / (a * t0)
		} else {
			t1 = (-b + sq) / a
		}
	} else {
		t1 = (-b + sq) / a
		t0 = (-b - sq) / a
	}
	if t0 > t1 {
		t0, t1 = t1, t0
	}
	return t0, t1, true
}

func (r *Renderer) traceBody(bc *bodyCtx) {
	b := bc.b
	x0, y0, x1, y1 := bc.bbox[0], bc.bbox[1], bc.bbox[2], bc.bbox[3]
	if r.Adaptive && x1-x0 >= 8 && y1-y0 >= 8 {
		r.traceAdaptive(bc, x0, y0, x1, y1)
		return
	}
	r.parallel(y1-y0, func(a, z int) {
		for py := y0 + a; py < y0+z; py++ {
			for px := x0; px < x1; px++ {
				idx := py*r.W + px
				if r.hidden(idx) {
					continue
				}
				d := r.rayDir(float64(px)+0.5, float64(py)+0.5)
				col, depth, hit := r.shadePixel(bc, b, d, r.FB[idx], r.Depth[idx])
				if hit {
					r.FB[idx] = col
					if depth < r.Depth[idx] {
						r.Depth[idx] = depth
					}
				}
			}
		}
	})
}

// visNear reports whether any pixel within one of (x, y) is visible (the
// coarse samples of traceAdaptive are corners for those).
func (r *Renderer) visNear(x, y int) bool {
	for yy := max(y-1, 0); yy <= min(y+1, r.H-1); yy++ {
		for xx := max(x-1, 0); xx <= min(x+1, r.W-1); xx++ {
			if r.Vis[yy*r.W+xx] {
				return true
			}
		}
	}
	return false
}

// traceAdaptive traces every second pixel in x and y first, then fills the
// pixels in between by interpolation where the surrounding samples agree
// (same object, similar colour and depth) and traces the rest.
func (r *Renderer) traceAdaptive(bc *bodyCtx, x0, y0, x1, y1 int) {
	b := bc.b
	n := r.W * r.H
	if len(r.aCol) != n {
		r.aCol = make([]Col, n)
		r.aDep = make([]float64, n)
		r.aSt = make([]uint8, n)
		r.aTm = make([][3]uint8, n)
	}
	gx0, gy0 := x0&^1, y0&^1
	// pass 1: the coarse grid (even x and y), including one sample past the
	// box edge so that every pixel inside has corners
	gx1, gy1 := min(x1+1, r.W-1), min(y1+1, r.H-1)
	r.parallel((gy1-gy0)/2+1, func(a, z int) {
		for k := a; k < z; k++ {
			py := gy0 + 2*k
			if py > gy1 {
				break
			}
			for px := gx0; px <= gx1; px += 2 {
				idx := py*r.W + px
				if r.visOn && !r.visNear(px, py) {
					continue // no pixel around this sample shows
				}
				d := r.rayDir(float64(px)+0.5, float64(py)+0.5)
				col, depth, hit := r.shadePixel(bc, b, d, r.FB[idx], r.Depth[idx])
				r.aSt[idx] = 1
				if hit {
					r.aSt[idx] = 2
					r.aCol[idx] = col
					r.aDep[idx] = depth
					r.aTm[idx] = Tonemap(col)
				}
			}
		}
	})
	const tol = 7 // display levels
	r.parallel(y1-y0, func(a, z int) {
		var cs [4]int
		for py := y0 + a; py < y0+z; py++ {
			for px := x0; px < x1; px++ {
				idx := py*r.W + px
				if r.hidden(idx) {
					continue
				}
				ex, ey := px&1 == 0, py&1 == 0
				if ex && ey && px >= gx0 && py >= gy0 && r.aSt[idx] != 0 {
					if r.aSt[idx] == 2 {
						r.FB[idx] = r.aCol[idx]
						if r.aDep[idx] < r.Depth[idx] {
							r.Depth[idx] = r.aDep[idx]
						}
					}
					continue
				}
				xa, ya := px&^1, py&^1
				xb, yb := xa+2, ya+2
				nc := 0
				ok := xb < r.W && yb < r.H
				if ok {
					switch {
					case ex:
						cs[0], cs[1] = ya*r.W+xa, yb*r.W+xa
						nc = 2
					case ey:
						cs[0], cs[1] = ya*r.W+xa, ya*r.W+xb
						nc = 2
					default:
						cs[0], cs[1], cs[2], cs[3] = ya*r.W+xa, ya*r.W+xb, yb*r.W+xa, yb*r.W+xb
						nc = 4
					}
					st := r.aSt[cs[0]]
					for i := 0; i < nc && ok; i++ {
						if r.aSt[cs[i]] != st || st == 0 {
							ok = false
						}
					}
					if ok && st == 1 {
						continue // nothing of this body here: keep what is behind
					}
					if ok {
						lo, hi := r.aTm[cs[0]], r.aTm[cs[0]]
						dlo, dhi := r.aDep[cs[0]], r.aDep[cs[0]]
						for i := 1; i < nc; i++ {
							t := r.aTm[cs[i]]
							for c := 0; c < 3; c++ {
								lo[c] = min(lo[c], t[c])
								hi[c] = max(hi[c], t[c])
							}
							dlo = min(dlo, r.aDep[cs[i]])
							dhi = max(dhi, r.aDep[cs[i]])
						}
						if hi[0]-lo[0] > tol || hi[1]-lo[1] > tol || hi[2]-lo[2] > tol || dhi > dlo*1.05 {
							ok = false
						}
					}
				}
				if ok {
					var c Col
					var dep float64
					for i := 0; i < nc; i++ {
						c = c.Add(r.aCol[cs[i]])
						dep += r.aDep[cs[i]]
					}
					k := 1 / float32(nc)
					r.FB[idx] = Col{c.R * k, c.G * k, c.B * k}
					dep /= float64(nc)
					if dep < r.Depth[idx] {
						r.Depth[idx] = dep
					}
					continue
				}
				d := r.rayDir(float64(px)+0.5, float64(py)+0.5)
				col, depth, hit := r.shadePixel(bc, b, d, r.FB[idx], r.Depth[idx])
				if hit {
					r.FB[idx] = col
					if depth < r.Depth[idx] {
						r.Depth[idx] = depth
					}
				}
			}
		}
	})
	// clear the grid marks for the next body
	r.parallel((gy1-gy0)/2+1, func(a, z int) {
		for k := a; k < z; k++ {
			py := gy0 + 2*k
			if py > gy1 {
				break
			}
			for px := gx0; px <= gx1; px += 2 {
				r.aSt[py*r.W+px] = 0
			}
		}
	})
}

func (r *Renderer) shadePixel(bc *bodyCtx, b *Body, d Vec3, behind Col, behindDepth float64) (Col, float64, bool) {
	dS := Vec3{d.Dot(b.AX), d.Dot(b.AY), d.Dot(b.AZ) * bc.k}
	oS := bc.oS
	zf := d.Dot(r.F)
	if bc.nearOnly {
		return r.shadeNearOnly(bc, d, dS, zf, behind, behindDepth)
	}
	tS0, _, hitS := sphereHit(oS, dS, bc.R)
	if hitS && tS0 < 0 {
		hitS = false // inside or behind
	}
	if hitS && tS0*zf > behindDepth {
		hitS = false
	}
	if bc.isStar {
		if !hitS {
			return behind, 0, false
		}
		p := oS.Add(dS.Mul(tS0))
		n := p.Norm()
		mu := clamp(-n.Dot(dS.Norm()), 0, 1)
		limb := 0.3 + 0.7*math.Pow(mu, 0.6)
		fp := tS0 * r.pixAng / bc.R
		g := FBM(n.Mul(60).Add(V(r.T*1e-4, 0, 0)), octFor(fp, 60, 6), 2, 0.5)
		spots := smoothstep(0.55, 0.7, FBM(n.Mul(5).Add(V(0, r.T*2e-6, 0)), 4, 2, 0.5)+0.3) * smoothstep(40, 10, math.Abs(math.Asin(n.Z)/deg-0))
		inten := bc.starInt * limb * (1 + 0.12*g) * (1 - 0.7*spots)
		return bc.starCol.Mul(inten), tS0 * zf, true
	}

	col := behind
	hitAny := false
	depth := math.Inf(1)
	tEnd := math.Inf(1)
	if hitS {
		tEnd = tS0
	}

	// terrain: mountains rise above the sphere
	if bc.terrMarch {
		lim := math.Inf(1)
		if hitS {
			lim = tS0
		}
		if zf > 0 && !math.IsInf(behindDepth, 1) {
			lim = min(lim, behindDepth/zf)
		}
		tr := bc.terr.ray(oS, dS, bc.R, bc.k, r.pixAng)
		if tt, ok := tr.march(0, lim); ok {
			tS0, hitS, tEnd = tt, true, tt
		}
	}

	// near ground: 3D city, trees and shaded ground under ~3 km
	nearHit := false
	if gc := curGround; gc != nil && gc.on3D && gc.b == b {
		tg := math.Inf(1)
		if hitS {
			tg = tS0 * 1000
		}
		var h gHit
		if gc.trace(d, tg, &h) {
			col = r.shadeNear(gc, d, &h)
			tS0 = h.t / 1000
			tEnd = tS0
			hitS = true
			nearHit = true
			depth = tS0 * zf
			hitAny = true
		}
	}
	if hitS && !nearHit {
		col = r.shadeSurface(bc, b, oS, dS, d, tS0)
		depth = tS0 * zf
		hitAny = true
	}

	// rings
	if b.Ring != nil && math.Abs(dS.Z) > 1e-9 {
		tR := -oS.Z / dS.Z
		if tR > 0 && tR < tEnd && tR*zf < behindDepth {
			p := oS.Add(dS.Mul(tR))
			rr := math.Hypot(p.X, p.Y)
			if rr > b.Ring.Inner && rr < b.Ring.Outer {
				dens, rc := saturnRing(rr)
				if dens > 0.001 {
					// planet shadow on ring
					lit := 1.0
					if t0, _, ok := sphereHit(p, bc.LS, bc.R); ok && t0 > 0 {
						lit = 0.03
					}
					ln := math.Abs(bc.LS.Z)
					same := (bc.LS.Z > 0) == (oS.Z > 0)
					shade := 0.25 + 0.75*math.Sqrt(ln)
					if !same {
						shade *= 0.15 + 0.5*(1-dens)
					}
					c := rc.MulC(bc.sunCol).Mul(shade * lit)
					cosv := math.Abs(dS.Z) / dS.Len()
					alpha := 1 - math.Pow(1-min(dens, 0.97), 1/max(cosv, 0.03))
					col = col.Lerp(c, alpha)
					if !hitAny {
						depth = tR * zf
					}
					hitAny = true
				}
			}
		}
	}

	// clouds seen against space/limb or from below
	if bc.clouds && !hitS {
		if t0, t1, ok := sphereHit(oS, dS, bc.Rc); ok {
			tc := t0
			if tc < 0 {
				tc = t1
			}
			if tc > 0 && tc*zf < behindDepth {
				pc := oS.Add(dS.Mul(tc))
				cc, a := r.cloudShade(bc, b, pc, tc, oS.Len() < bc.Rc)
				col = col.Lerp(cc, a)
				if a > 0.5 {
					depth = min(depth, tc*zf)
					hitAny = true
				}
			}
		}
	}

	// atmosphere
	if bc.atmo != nil {
		t0, t1, ok := sphereHit(oS, dS, bc.Ra)
		if ok && t1 > 0 {
			if t0 < 0 {
				t0 = 0
			}
			if hitS && tS0 < t1 {
				t1 = tS0
			}
			if t1 > t0 {
				in, tr := r.scatter(bc, oS, dS, t0, t1)
				if dbgFlags["nohaze"] && hitS {
					in, tr = Col{}, RGB(1, 1, 1)
				}
				if hitS {
					// the in-scatter gain is tuned for the sky and limb; haze in
					// front of the ground is weaker
					camAlt := oS.Len() - bc.R
					in = in.Mul(mix(0.1, 0.55, smoothstep(10, 400, camAlt)))
				}
				if !hitAny {
					// stars fade against a bright sky
					vis := clamp(1-in.Lum()*6, 0, 1)
					col = col.Mul(vis)
				}
				col = Col{col.R * tr.R, col.G * tr.G, col.B * tr.B}.Add(in)
				hitAny = true
				if depth == math.Inf(1) {
					depth = behindDepth
				}
			}
		}
	}
	if !hitAny {
		return behind, 0, false
	}
	return col, depth, true
}

// shadeNearOnly traces just the nearby 3D city and ground (GPU frames: the
// GPU draws the rest of Earth and the haze over these pixels).
func (r *Renderer) shadeNearOnly(bc *bodyCtx, d, dS Vec3, zf float64, behind Col, behindDepth float64) (Col, float64, bool) {
	gc := curGround
	if gc == nil || !gc.on3D || gc.b != bc.b {
		return behind, 0, false
	}
	oS := bc.oS
	lim := gc.maxT / 1000
	tg := math.Inf(1)
	tS0, _, hitS := sphereHit(oS, dS, bc.R)
	if hitS && tS0 > 0 {
		tg = tS0 * 1000
		lim = min(lim, tS0)
	}
	if bc.terrMarch {
		tr := bc.terr.ray(oS, dS, bc.R, bc.k, r.pixAng)
		if tt, ok := tr.march(0, lim); ok {
			tg = tt * 1000
		}
	}
	var h gHit
	if !gc.trace(d, tg, &h) {
		return behind, 0, false
	}
	dep := h.t / 1000 * zf
	if dep > behindDepth {
		return behind, 0, false
	}
	return r.shadeNear(gc, d, &h), dep, true
}

// gpuEarthBody is the body the GPU draws this frame.
var gpuEarthBody *Body

// hideBehindEarth marks projected points behind Earth (drawn on the GPU, so
// not in the depth buffer).
func (r *Renderer) hideBehindEarth() {
	b := gpuEarthBody
	e := &r.G.earth
	for o, pi := range r.Proj {
		if o == b || !pi.On || pi.Hidden {
			continue
		}
		d := o.Pos.Sub(r.CamPos)
		dist := d.Len()
		if dist <= 0 {
			continue
		}
		d = d.Mul(1 / dist)
		dS := Vec3{d.Dot(b.AX), d.Dot(b.AY), d.Dot(b.AZ) * e.K}
		if t0, _, ok := sphereHit(e.OS, dS, e.R); ok && t0 > 0 && t0 < dist {
			pi.Hidden = true
			r.Proj[o] = pi
		}
	}
}

func (r *Renderer) shadeSurface(bc *bodyCtx, b *Body, oS, dS, d Vec3, t float64) Col {
	pS := oS.Add(dS.Mul(t))
	nL := Vec3{pS.X, pS.Y, pS.Z * bc.k}.Norm() // body-fixed normal
	nG := b.LocalToWorld(nL)
	L := bc.L
	fp := t * r.pixAng / bc.R
	ndlG := nG.Dot(L)
	smp := surfaceSample(b, nL, fp, r.T, ndlG)
	smp.Albedo = surfaceDetail(b, nL, fp*bc.R*1000, smp.Albedo)
	n := nG
	tShadow := 1.0
	skyOcc := 1.0
	if b.Surf == SEarth && elevPix != nil && !dbgFlags["noterrain"] {
		fpm := fp * bc.R * 1000
		var h, slope float64
		var nT Vec3
		if g := bc.terr; g != nil {
			if x, y, ok := g.project(nL); ok {
				var gx, gy float64
				h, gx, gy = g.grad(x, y, fpm)
				// relief is exaggerated a little from orbit so it reads
				ex := mix(1, 2.2, smoothstep(40, 900, bc.camAlt))
				nT, slope = g.normal(nL, gx*ex, gy*ex)
			}
		}
		if nT == (Vec3{}) {
			nT, h, slope = demNormal(nL, fpm, mix(1, 2.2, smoothstep(40, 900, bc.camAlt)))
		}
		if h > 0.5 {
			skyOcc = 0.55 + 0.45*nT.Dot(nL)
			nT, mn := terrDetail(nT, nL, fpm, slope)
			n = b.LocalToWorld(nT)
			lat, _ := latLonOf(nL)
			smp.Albedo = terrainMaterial(smp.Albedo, h, slope, lat, mn)
			if bc.terrMarch && fpm < 3000 && n.Dot(L) > 0 && ndlG > -0.05 {
				tShadow = bc.terr.shadow(pS, bc.LS, bc.R, bc.k, fpm)
			}
		}
	} else if hasBump(b.Surf) && fp < 0.08 {
		e := max(fp*0.75, 2e-7)
		t1 := V(0, 0, 1).Cross(nL)
		if t1.Len2() < 1e-12 {
			t1 = V(1, 0, 0)
		}
		t1 = t1.Norm()
		t2 := nL.Cross(t1)
		// craters have an exact gradient; the rest by differences
		_, gc := craterField(b, nL, fp, true)
		g := gc.Sub(nL.Mul(gc.Dot(nL)))
		h0 := surfaceNoise(b, nL, fp)
		h1 := surfaceNoise(b, nL.Add(t1.Mul(e)).Norm(), fp)
		h2 := surfaceNoise(b, nL.Add(t2.Mul(e)).Norm(), fp)
		g = g.Add(t1.Mul((h1 - h0) / e).Add(t2.Mul((h2 - h0) / e)))
		strength := 1.0
		if b.Surf == SEarth {
			strength = 0.8
		}
		nl2 := nL.Sub(g.Mul(strength)).Norm()
		n = b.LocalToWorld(nl2)
	}
	ndl := n.Dot(L)
	lit := max(0, ndl) * smoothstep(-0.08, 0.06, ndlG)
	direct := bc.sunCol
	// light transmitted through the atmosphere to the ground
	if bc.atmo != nil {
		odR, odM, sh := r.lightDepth(bc, pS, bc.LS)
		if sh {
			direct = Col{}
		} else {
			a := bc.atmo
			direct = direct.MulC(CV(expV(a.BetaR.Mul(-odR).Add(V(1, 1, 1).Mul(-a.BetaM * 1.1 * odM)))))
		}
	}
	shadow := r.eclipse(bc, pS, nG) * tShadow
	if b.Surf != SEarth && r.Player.On && fp*bc.R < 0.05 && ndl > 0 {
		// the landed ship's shadow (on Earth the near-ground pass does it)
		shadow *= r.playerShadow(d.Mul(t).Add(nG.Mul(0.0003)), L)
	}
	if b.Ring != nil {
		// ring shadow on the planet
		if math.Abs(bc.LS.Z) > 1e-6 {
			tr := -pS.Z / bc.LS.Z
			if tr > 0 {
				q := pS.Add(bc.LS.Mul(tr))
				rr := math.Hypot(q.X, q.Y)
				if rr > b.Ring.Inner && rr < b.Ring.Outer {
					dens, _ := saturnRing(rr)
					shadow *= 1 - 0.85*min(dens, 1)
				}
			}
		}
	}
	if bc.clouds && b.Surf == SEarth && lit > 0 && fp < 0.05 {
		cd := cloudDensity(b, nL, max(fp*6, 1e-3), r.T)
		shadow *= 1 - 0.55*cd
	}
	light := direct.Mul(lit * shadow)
	col := smp.Albedo.MulC(light)
	// ambient / skylight
	amb := 0.0015 * r.Exposure
	if bc.atmo != nil {
		sky := bc.sunCol.MulC(RGB(0.8, 0.9, 1.1)).Mul(0.12 * smoothstep(-0.25, 0.3, ndlG) * max(shadow, 0.5) * skyOcc)
		if skyOcc < 1 {
			// mountains: open sky fills the shadows with blue light
			sky = sky.Add(bc.sunCol.MulC(RGB(0.6, 0.8, 1.2)).Mul(0.1 * smoothstep(-0.2, 0.3, ndlG) * skyOcc))
		}
		col = col.Add(smp.Albedo.MulC(sky))
	}
	col = col.Add(smp.Albedo.Mul(amb))
	if bc.psCol != (Col{}) {
		col = col.Add(smp.Albedo.MulC(bc.psCol).Mul(max(0, n.Dot(bc.psDir))))
	}
	if b.Surf == SEarth {
		// faint moonlight / airglow so coastlines show on the night side
		col = col.Add(smp.Albedo.MulC(RGB(0.5, 0.6, 1)).Mul(0.012 * smoothstep(0.1, -0.2, ndlG)))
	}
	// water glint
	if smp.Spec > 0.01 {
		h := L.Sub(d).Norm()
		nh := max(0, n.Dot(h))
		fres := 0.02 + 0.98*math.Pow(1-max(0, -d.Dot(n)), 5)
		s := smp.Spec * (math.Pow(nh, 400)*2.5 + math.Pow(nh, 40)*0.08) * (0.3 + fres)
		col = col.Add(direct.Mul(s * shadow * smoothstep(0, 0.1, ndlG)))
	}
	// night lights
	if smp.Lights > 0.001 {
		night := smoothstep(0.08, -0.12, ndlG)
		k := smp.Lights * night * 0.35 * math.Sqrt(clamp(r.Exposure, 0.5, 4))
		col = col.Add(RGB(1.0, 0.68, 0.34).Mul(k))
	}
	col = col.Add(smp.Emit.Mul(max(1, math.Sqrt(r.Exposure))))
	// clouds over the surface
	if bc.clouds {
		if t0, _, ok := sphereHit(oS, dS, bc.Rc); ok && t0 > 0 && t0 < t {
			pc := oS.Add(dS.Mul(t0))
			cc, a := r.cloudShade(bc, b, pc, t0, false)
			col = col.Lerp(cc, a)
		} else if oS.Len() < bc.Rc {
			// camera below the cloud deck, looking at the ground: no cloud in between
		}
	}
	return col
}

func (r *Renderer) cloudShade(bc *bodyCtx, b *Body, pc Vec3, t float64, below bool) (Col, float64) {
	nL := Vec3{pc.X, pc.Y, pc.Z * bc.k}.Norm()
	fp := t * r.pixAng / bc.R
	dens := cloudDensity(b, nL, fp, r.T)
	if dens < 0.01 {
		return Col{}, 0
	}
	nG := b.LocalToWorld(nL)
	ndl := nG.Dot(bc.L)
	lit := smoothstep(-0.12, 0.25, ndl)
	direct := bc.sunCol
	if bc.atmo != nil {
		odR, odM, sh := r.lightDepth(bc, pc, bc.LS)
		a := bc.atmo
		if sh {
			direct = Col{}
		} else {
			direct = direct.MulC(CV(expV(a.BetaR.Mul(-odR).Add(V(1, 1, 1).Mul(-a.BetaM * 1.1 * odM)))))
		}
	}
	shadow := r.eclipse(bc, pc, nG)
	amb := bc.sunCol.Mul(0.025 * smoothstep(-0.2, 0.2, ndl))
	// thicker parts are brighter on top and darker underneath
	c := RGB(0.95, 0.95, 0.97).MulC(direct.Mul(lit * shadow * (0.6 + 0.4*dens)).Add(amb))
	if below {
		c = c.Mul(1 - 0.7*dens)
	}
	return c, smoothstep(0.08, 0.9, dens) * 0.96
}

func expV(v Vec3) Vec3 { return Vec3{math.Exp(v.X), math.Exp(v.Y), math.Exp(v.Z)} }

// lightDepth returns the optical depth from point p toward the sun (scaled
// space), read from a per-atmosphere table over height and sun angle.
func (r *Renderer) lightDepth(bc *bodyCtx, p, l Vec3) (float64, float64, bool) {
	lut := bc.odLUT
	if lut == nil {
		return lightDepthRaw(bc.atmo, bc.R, bc.Ra, p, l, 4)
	}
	pl := p.Len()
	h := pl - bc.R
	if h < 0 {
		h = 0
	}
	mu := p.Dot(l) / pl
	return lut.at(h, mu)
}

// lightDepthRaw integrates the optical depth along the light ray directly.
func lightDepthRaw(a *Atmos, R, Ra float64, p, l Vec3, n int) (float64, float64, bool) {
	b := p.Dot(l)
	pl := p.Len2()
	// blocked by the planet?
	if b < 0 && pl-b*b < R*R*0.9995 {
		return 0, 0, true
	}
	c := pl - Ra*Ra
	disc := b*b - c
	if disc < 0 {
		return 0, 0, false
	}
	tE := -b + math.Sqrt(disc)
	if tE <= 0 {
		return 0, 0, false
	}
	ds := tE / float64(n)
	odR, odM := 0.0, 0.0
	for i := 0; i < n; i++ {
		q := p.Add(l.Mul((float64(i) + 0.5) * ds))
		h := q.Len() - R
		if h < 0 {
			h = 0
		}
		odR += math.Exp(-h/a.HR) * ds
		odM += math.Exp(-h/a.HM) * ds
	}
	return odR, odM, false
}

// odTable caches optical depth toward the sun as a function of height (sqrt
// spaced) and the cosine of the sun's zenith angle.
type odTable struct {
	R, Ra  float64
	nh, nm int
	v      [][3]float32 // odR, odM, lit
}

const odNH, odNM = 64, 256

type odKey struct {
	a     *Atmos
	R, Ra float64
}

var (
	odMu    sync.Mutex
	odCache = map[odKey]*odTable{}
)

func getODTable(a *Atmos, R, Ra float64) *odTable {
	k := odKey{a, R, Ra}
	odMu.Lock()
	defer odMu.Unlock()
	if t, ok := odCache[k]; ok {
		return t
	}
	t := &odTable{R: R, Ra: Ra, nh: odNH, nm: odNM, v: make([][3]float32, odNH*odNM)}
	for i := 0; i < odNH; i++ {
		u := float64(i) / float64(odNH-1)
		h := u * u * (Ra - R)
		p := V(0, 0, R+h)
		lastLit := -1
		for j := odNM - 1; j >= 0; j-- { // from the zenith down
			mu := -1 + 2*float64(j)/float64(odNM-1)
			l := V(math.Sqrt(max(0, 1-mu*mu)), 0, mu)
			odR, odM, sh := lightDepthRaw(a, R, Ra, p, l, 24)
			e := &t.v[i*odNM+j]
			if sh {
				// below the horizon: keep the depth of the last lit sample so
				// that interpolating across the terminator stays smooth
				if lastLit >= 0 {
					*e = t.v[i*odNM+lastLit]
				}
				e[2] = 0
				continue
			}
			*e = [3]float32{float32(odR), float32(odM), 1}
			lastLit = j
		}
	}
	odCache[k] = t
	return t
}

func (t *odTable) at(h, mu float64) (float64, float64, bool) {
	u := math.Sqrt(clamp(h/(t.Ra-t.R), 0, 1)) * float64(t.nh-1)
	m := clamp((mu+1)/2, 0, 1) * float64(t.nm-1)
	i, j := int(u), int(m)
	if i >= t.nh-1 {
		i = t.nh - 2
	}
	if j >= t.nm-1 {
		j = t.nm - 2
	}
	fu, fm := float32(u-float64(i)), float32(m-float64(j))
	a, b := t.v[i*t.nm+j], t.v[i*t.nm+j+1]
	c, d := t.v[(i+1)*t.nm+j], t.v[(i+1)*t.nm+j+1]
	var o [3]float32
	for k := 0; k < 3; k++ {
		o[k] = (a[k]*(1-fm)+b[k]*fm)*(1-fu) + (c[k]*(1-fm)+d[k]*fm)*fu
	}
	if o[2] < 0.5 {
		return 0, 0, true
	}
	return float64(o[0]), float64(o[1]), false
}

// fastExp is exp(x) to about 1e-7 relative error, several times faster than
// math.Exp on platforms without an assembly version.
func fastExp(x float64) float64 {
	if x < -700 {
		return 0
	}
	if x > 700 {
		return math.Inf(1)
	}
	t := x * 1.4426950408889634
	k := math.Floor(t + 0.5)
	f := t - k
	p := 1 + f*(0.6931471805599453+f*(0.2402265069591007+f*(0.05550410866482158+f*(0.009618129107628477+f*(0.0013333558146428443+f*0.00015403530393381606)))))
	ki := int64(k)
	if ki < -1022 {
		return p * math.Float64frombits(uint64(ki+1022+1023)<<52) * 0x1p-1022
	}
	return p * math.Float64frombits(uint64(ki+1023)<<52)
}

func fastExpV(v Vec3) Vec3 { return Vec3{fastExp(v.X), fastExp(v.Y), fastExp(v.Z)} }

// scatter performs single scattering along the view ray (Rayleigh + Mie).
func (r *Renderer) scatter(bc *bodyCtx, o, d Vec3, t0, t1 float64) (Col, Col) {
	a := bc.atmo
	dl := d.Len()
	n := 10
	if (t1-t0)*dl < 30 {
		n = 5 // short path through dense air: fewer samples suffice
	}
	ds := (t1 - t0) / float64(n)
	var sumR, sumM Vec3
	odR, odM := 0.0, 0.0
	// cheap multiple-scattering approximation: seen from inside the atmosphere,
	// light lost along the view path is partly scattered back in, which keeps a
	// long horizontal path white-blue instead of orange
	kv := mix(1, 0.3, smoothstep(160, 8, o.Len()-bc.R))
	for i := 0; i < n; i++ {
		p := o.Add(d.Mul(t0 + (float64(i)+0.5)*ds))
		h := p.Len() - bc.R
		if h < 0 {
			h = 0
		}
		hr := fastExp(-h/a.HR) * ds * dl
		hm := fastExp(-h/a.HM) * ds * dl
		odR += hr
		odM += hm
		lR, lM, shadow := r.lightDepth(bc, p, bc.LS)
		if shadow {
			continue
		}
		tau := a.BetaR.Mul(odR*kv + lR).Add(V(1, 1, 1).Mul(a.BetaM * 1.1 * (odM*kv + lM)))
		at := fastExpV(tau.Neg())
		sumR = sumR.Add(at.Mul(hr))
		sumM = sumM.Add(at.Mul(hm))
	}
	mu := d.Norm().Dot(bc.LS)
	pr := 3 / (16 * math.Pi) * (1 + mu*mu)
	g := a.G
	pm := 3 / (8 * math.Pi) * ((1 - g*g) * (1 + mu*mu)) / ((2 + g*g) * math.Pow(1+g*g-2*g*mu, 1.5))
	sun := bc.sunCol.V().Mul(a.Sun)
	in := sumR.MulV(a.BetaR).Mul(pr).Add(sumM.MulV(a.MieCol).Mul(a.BetaM * pm)).MulV(sun)
	tr := expV(a.BetaR.Mul(-odR).Add(V(1, 1, 1).Mul(-a.BetaM * 1.1 * odM)))
	return CV(in), CV(tr)
}

// eclipse returns the fraction of the star visible from surface point pS (scaled
// body space) taking other bodies into account.
func (r *Renderer) eclipse(bc *bodyCtx, pS Vec3, nG Vec3) float64 {
	if len(bc.occ) == 0 {
		return 1
	}
	b := bc.b
	pw := b.Pos.Add(nG.Mul(bc.R)) // approximate world position
	_ = pS
	vis := 1.0
	L := bc.L
	for _, o := range bc.occ {
		q := o.Pos.Sub(pw)
		proj := q.Dot(L)
		if proj <= 0 {
			continue
		}
		perp := q.Sub(L.Mul(proj)).Len()
		ao := o.Radius / proj
		as := bc.sunAng
		s := perp / proj
		if s >= ao+as {
			continue
		}
		var f float64
		if s <= math.Abs(ao-as) {
			if ao >= as {
				f = 1
			} else {
				f = (ao * ao) / (as * as)
			}
		} else {
			full := min(1, (ao*ao)/(as*as))
			f = full * (ao + as - s) / (ao + as - math.Abs(ao-as))
		}
		vis *= 1 - f
	}
	return vis
}

// saturnRing returns optical density and colour at radius rr (km).
func saturnRing(rr float64) (float64, Col) {
	n := 0.5 + 0.5*math.Sin(rr*0.0021)*math.Sin(rr*0.00071+1)
	fine := 0.5 + 0.5*math.Sin(rr*0.013)
	switch {
	case rr < 74490:
		return 0.02, RGB(0.4, 0.38, 0.35)
	case rr < 92000:
		return 0.08 + 0.12*n, RGB(0.45, 0.42, 0.38)
	case rr < 117580:
		f := (rr - 92000) / 25580
		return 0.55 + 0.35*f + 0.12*fine, RGB(0.82, 0.74, 0.6)
	case rr < 122170:
		return 0.04, RGB(0.4, 0.38, 0.35)
	case rr < 136775:
		if rr > 133409 && rr < 133745 {
			return 0, Col{}
		}
		return 0.45 + 0.15*fine, RGB(0.75, 0.69, 0.58)
	case rr > 140180 && rr < 140260:
		return 0.4, RGB(0.7, 0.66, 0.6)
	}
	return 0, Col{}
}

// sunVisibility returns 0..1 if a point is in the shadow of a planet.
func (r *Renderer) sunVisibility(p Vec3) float64 {
	st := r.Sys.Star
	L := st.Pos.Sub(p)
	dist := L.Len()
	L = L.Mul(1 / dist)
	for _, b := range r.Sys.Bodies {
		if b.Kind == KStar || b.Kind == KStation || b.Kind == KCity || b.Radius <= 0 {
			continue
		}
		q := b.Pos.Sub(p)
		proj := q.Dot(L)
		if proj <= 0 || proj > dist {
			continue
		}
		perp := q.Sub(L.Mul(proj)).Len()
		if perp < b.Radius {
			return 0
		}
	}
	return 1
}

// ---------------------------------------------------------------------------
// Sun glare, bloom and effects

func (r *Renderer) drawGlare() {
	r.glareSources()
	if len(r.SunScreen) == 0 {
		return
	}
	r.parallel(r.H, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			for px := 0; px < r.W; px++ {
				d := r.rayDir(float64(px)+0.5, float64(py)+0.5)
				idx := py*r.W + px
				for _, g := range r.SunScreen {
					cosA := d.Dot(g.dir)
					if cosA < 0.3 {
						continue
					}
					a := math.Acos(clamp(cosA, -1, 1))
					aa := max(a, g.ang)
					k := math.Pow(max(g.ang, 0.0005)/aa, 1.6) * 1.5
					k += 0.02 * math.Exp(-a*6)
					r.FB[idx] = r.FB[idx].Add(g.col.Mul(k * min(g.inten, 30) * 0.6))
				}
			}
		}
	})
}

// glareSources finds the stars whose glare shows, and how strongly.
func (r *Renderer) glareSources() {
	r.SunScreen = r.SunScreen[:0]
	cam := r.CamPos
	for _, st := range r.Sys.Bodies {
		if st.Kind != KStar {
			continue
		}
		v := st.Pos.Sub(cam)
		dist := v.Len()
		dir := v.Mul(1 / dist)
		ang := st.Radius / dist
		irr, _ := starIrradiance(st, cam)
		inten := irr * r.Exposure
		if inten < 1e-4 {
			continue
		}
		// occlusion: cast rays at the star from the camera against resolved bodies
		vis := r.starVisible(st, dir, dist)
		if vis <= 0 {
			continue
		}
		x, y, _, front := r.project(v)
		if r.Indoor {
			ix, iy := int(x), int(y)
			if !front || ix < 0 || iy < 0 || ix >= r.W || iy >= r.H || (len(r.IMask) == len(r.FB) && r.IMask[iy*r.W+ix]) {
				continue
			}
			vis *= 0.5
		}
		r.SunScreen = append(r.SunScreen, sunGlare{x: x, y: y, ang: ang, inten: inten * vis, col: Blackbody(st.Temp), front: front, dir: dir})
	}
}

func (r *Renderer) starVisible(st *Body, dir Vec3, dist float64) float64 {
	cam := r.CamPos
	vis := 1.0
	for _, b := range r.Sys.Bodies {
		if b == st || b.Kind == KStation || b.Kind == KCity || b.Radius <= 0 {
			continue
		}
		q := b.Pos.Sub(cam)
		proj := q.Dot(dir)
		if proj <= 0 || proj > dist {
			continue
		}
		perp := q.Sub(dir.Mul(proj)).Len()
		ao := b.Radius / proj
		as := st.Radius / dist
		s := perp / proj
		R := b.Radius
		if b.Atmo != nil && perp > R && perp < R+b.Atmo.H {
			// light filtered by an atmosphere at the limb
			vis *= 0.3 + 0.7*(perp-R)/b.Atmo.H
		}
		if s >= ao+as {
			continue
		}
		if s <= ao-as {
			return 0
		}
		f := (ao + as - s) / (2 * as)
		vis *= 1 - clamp(f, 0, 1)
	}
	return vis
}

func (r *Renderer) bloom() {
	w, h := r.W/2, r.H/2
	if w < 2 || h < 2 {
		return
	}
	small := make([]Col, w*h)
	any := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var s Col
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					c := r.FB[(y*2+dy)*r.W+x*2+dx]
					l := c.Lum()
					if l > 1.0 {
						s = s.Add(c.Mul((l - 1.0) / l))
						any = true
					}
				}
			}
			small[y*w+x] = s.Mul(0.25)
		}
	}
	if !any {
		return
	}
	tmp := make([]Col, w*h)
	kern := []float64{0.2, 0.17, 0.12, 0.07, 0.035, 0.015}
	for pass := 0; pass < 2; pass++ {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var s Col
				for k := -5; k <= 5; k++ {
					xx := x + k
					if xx < 0 || xx >= w {
						continue
					}
					kk := k
					if kk < 0 {
						kk = -kk
					}
					s = s.Add(small[y*w+xx].Mul(kern[kk]))
				}
				tmp[y*w+x] = s
			}
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var s Col
				for k := -5; k <= 5; k++ {
					yy := y + k
					if yy < 0 || yy >= h {
						continue
					}
					kk := k
					if kk < 0 {
						kk = -kk
					}
					s = s.Add(tmp[yy*w+x].Mul(kern[kk]))
				}
				small[y*w+x] = s
			}
		}
	}
	for y := 0; y < r.H; y++ {
		sy := min(y/2, h-1)
		for x := 0; x < r.W; x++ {
			sx := min(x/2, w-1)
			r.FB[y*r.W+x] = r.FB[y*r.W+x].Add(small[sy*w+sx].Mul(0.9))
		}
	}
}

func (r *Renderer) radialBlur(s float64) {
	copy(r.tmp, r.FB)
	tint := RGB(0.75, 0.85, 1.2).Lerp(RGB(1, 1, 1), 1-r.JumpTint)
	r.parallel(r.H, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < r.W; x++ {
				dx := float64(x) - r.cx
				dy := float64(y) - r.cy
				var acc Col
				const n = 10
				for k := 0; k < n; k++ {
					f := 1 - s*0.06*float64(k)
					xx := int(r.cx + dx*f)
					yy := int(r.cy + dy*f)
					if xx >= 0 && yy >= 0 && xx < r.W && yy < r.H {
						acc = acc.Add(r.tmp[yy*r.W+xx])
					}
				}
				c := acc.Mul(1.6 / n)
				r.FB[y*r.W+x] = r.tmp[y*r.W+x].Lerp(c, s).MulC(tint)
			}
		}
	})
}

// dbgFlags holds comma separated debug switches from CLISPACE_DEBUG.
var dbgFlags = func() map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Split(os.Getenv("CLISPACE_DEBUG"), ",") {
		if f != "" {
			m[f] = true
		}
	}
	return m
}()
