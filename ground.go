package main

import (
	"math"
	"sync"
)

// ---------------------------------------------------------------------------
// Near-ground Earth.
//
// Below a few hundred km the 20 km/pixel satellite image is refined by a
// procedural land cover: cities grow out of the real city list (density falls
// off from each centre), with districts, parks, industry, rivers, a street grid
// with traffic and street lights, and farmland and forest outside. Below
// ~3 km the same layout is ray traced in 3D: buildings with windows (lit at
// night), trees, sun shadows, the ship's own shadow and its landing lamp.
//
// Pattern coordinates (X, Y) are metres on a local map projection: x along
// the parallel scaled by the cosine of a 10° reference latitude, y along the
// meridian, rotated per city so street grids are not all north-south.

const (
	gB      = 120.0  // city block pitch (m)
	g3DAlt  = 3000.0 // camera height below which the city is traced in 3D
	gEarthR = 6371000.0
)

// land use
const (
	luRural uint8 = iota
	luForest
	luPark
	luSuburb
	luMid
	luDense
	luIndustrial
)

type gBlk struct {
	kind   uint8
	nx, ny uint8
	court  bool
	river  bool
	glass  bool
	tower  int8
	h, th  float32 // typical height, tower height (m)
	maxH   float32
	u      float32
	osm    bool // inside a mapped real city
	seed   uint32
	thi    float32 // highest terrain in the block (m, with a margin)
	dry    bool    // mountains: no procedural rivers
	alp    bool    // natural mountain ground (no fields)
}

type gCity struct {
	lat, lon, r, rot float64
}

// PlayerInfo lets the renderer cast the player's shadow and landing lamp.
type PlayerInfo struct {
	On   bool
	M    *Mesh
	Pos  Vec3 // camera relative, km
	Q    Quat
	Lamp float64 // landing lamp 0..1
}

type groundCtx struct {
	r              *Renderer
	b              *Body
	G              Vec3 // camera ground point relative to the centre (world, km)
	E, N, U        Vec3
	hc             float64 // camera height above the ellipsoid (m)
	camLat, camLon float64
	ref            float64 // reference latitude of the projection band
	rot, cr, sr    float64
	sx             float64
	X0, Y0         float64
	on3D           bool
	maxT           float64
	L              Vec3 // world sun direction
	lX, lY, lH     float64
	sunC, skyC     Col
	night          float64
	exposure       float64
	t              float64
	cities         []gCity
	lampCol        Col
	player         PlayerInfo
	shipR          float64
	lampPos        Vec3
	lampDir        Vec3
	lampK          float64
	cloudSh        float64
	pixAng         float64

	ci0, cj0, cn int
	blk          []gBlk
	cacheKey     [4]float64
	osm          *osmCity
	topH         float64

	// terrain: heights are absolute (m above the ellipsoid)
	bc   *bodyCtx
	tg   *tGen
	tA   [6]float64 // pattern (X, Y) offsets -> terrain gnomonic coords
	hg   float64    // ground height under the camera
	tMax float64    // highest terrain in the block cache
	tKey [3]*tLevel
	osmB float64 // ground height of the mapped city
}

// terr returns the terrain height (m) at pattern coordinates.
func (gc *groundCtx) terr(X, Y, fp float64) float64 {
	if gc.tg == nil {
		return 0
	}
	dX, dY := X-gc.X0, Y-gc.Y0
	return gc.tg.height(gc.tA[0]+gc.tA[1]*dX+gc.tA[2]*dY, gc.tA[3]+gc.tA[4]*dX+gc.tA[5]*dY, fp)
}

// terrNormal returns the terrain's world normal (with fine roughness), height,
// slope and a mottling value at a camera-relative world point (km).
func (gc *groundCtx) terrNormal(pW Vec3, fpm float64) (Vec3, float64, float64, float64) {
	if gc.tg == nil || gc.bc == nil {
		return gc.U, 0, 0, 0
	}
	b := gc.b
	l := b.WorldToLocal(pW.Sub(gc.bc.c))
	k2 := gc.bc.k * gc.bc.k
	key := Vec3{l.X, l.Y, l.Z * k2}.Norm()
	x, y, ok := gc.tg.project(key)
	if !ok {
		return gc.U, 0, 0, 0
	}
	h, gx, gy := gc.tg.grad(x, y, fpm)
	n, sl := gc.tg.normal(key, gx, gy)
	n, m := terrDetail(n, key, fpm, sl)
	return b.LocalToWorld(n), h, sl, m
}

// terrShadow is the sunlight (0..1) left by terrain at a camera-relative
// world point (km).
func (gc *groundCtx) terrShadow(pW Vec3, fpm float64) float64 {
	bc := gc.bc
	if gc.tg == nil || bc == nil || !bc.terrMarch {
		return 1
	}
	b := gc.b
	o := pW.Sub(bc.c)
	pS := Vec3{o.Dot(b.AX), o.Dot(b.AY), o.Dot(b.AZ) * bc.k}
	return gc.tg.shadow(pS, bc.LS, bc.R, bc.k, fpm)
}

// setupTerrain links the ground context to the terrain cache.
func (gc *groundCtx) setupTerrain(bc *bodyCtx) {
	gc.bc = bc
	gc.tg = bc.terr
	gc.hg = 0
	if gc.tg == nil {
		return
	}
	b := gc.b
	k2 := bc.k * bc.k
	at := func(e, n float64) (float64, float64) {
		p := gc.G.Add(gc.E.Mul(e / 1000)).Add(gc.N.Mul(n / 1000))
		l := b.WorldToLocal(p)
		x, y, _ := gc.tg.project(Vec3{l.X, l.Y, l.Z * k2}.Norm())
		return x, y
	}
	x0, y0 := at(0, 0)
	xe, ye := at(1000, 0)
	xn, yn := at(0, 1000)
	// d(gen)/d(e, n)
	je := [2]float64{(xe - x0) / 1000, (ye - y0) / 1000}
	jn := [2]float64{(xn - x0) / 1000, (yn - y0) / 1000}
	// pattern offsets -> (e, n): e = (cr dX + sr dY)/sx, n = -sr dX + cr dY
	cr, sr, sx := gc.cr, gc.sr, gc.sx
	eX, eY := cr/sx, sr/sx
	nX, nY := -sr, cr
	gc.tA = [6]float64{x0, je[0]*eX + jn[0]*nX, je[0]*eY + jn[0]*nY, y0, je[1]*eX + jn[1]*nX, je[1]*eY + jn[1]*nY}
	gc.hg = gc.tg.height(x0, y0, 1)
}

// curGround is the near-ground context of the current frame (nil when far).
var curGround *groundCtx

func regionRef(lat float64) float64 { return math.Round(lat/10) * 10 }

func (gc *groundCtx) xy(lat, lon, ref, rot float64) (float64, float64) {
	x := gEarthR * math.Cos(ref*deg) * lon * deg
	y := gEarthR * lat * deg
	c, s := math.Cos(rot), math.Sin(rot)
	return c*x - s*y, s*x + c*y
}

// setupGround prepares the frame's near-ground context for Earth.
func (r *Renderer) setupGround(bc *bodyCtx) {
	b := bc.b
	camW := bc.c.Neg()
	alt := camW.Len() - b.SurfaceRadius(camW)
	if b.Surf != SEarth || alt > 600 {
		return
	}
	gc := r.gcPrev
	if gc == nil {
		gc = &groundCtx{}
		r.gcPrev = gc
	}
	gc.b = b
	gc.t = r.T
	gc.exposure = r.Exposure
	gc.pixAng = r.pixAng
	osmPixAng = r.pixAng
	up := camW.Norm()
	gc.G = up.Mul(b.SurfaceRadius(camW))
	gc.hc = alt * 1000
	nL := b.WorldToLocal(up)
	gc.camLat, gc.camLon = latLonOf(nL)
	east := b.LocalToWorld(Vec3{-math.Sin(gc.camLon * deg), math.Cos(gc.camLon * deg), 0}).Norm()
	gc.U = up
	gc.E = east
	gc.N = up.Cross(east).Norm()
	gc.ref = regionRef(gc.camLat)
	gc.sx = math.Cos(gc.ref*deg) / max(math.Cos(gc.camLat*deg), 0.01)

	// nearby cities (urban density kernels and street-grid rotation)
	gc.cities = gc.cities[:0]
	cl := math.Cos(gc.camLat * deg)
	for _, c := range Cities {
		dy := (c.Lat - gc.camLat) * 111.195
		dx := angWrap(c.Lon-gc.camLon) * 111.195 * cl
		if dx*dx+dy*dy < 900*900 {
			rot := (hashf(hash3(int(c.Lat*100), int(c.Lon*100), 77)) - 0.5) * 50 * deg
			gc.cities = append(gc.cities, gCity{c.Lat, c.Lon, 5*math.Sqrt(c.Pop) + 3, rot})
		}
	}
	gc.rot = gc.zoneRot(gc.camLat, gc.camLon)
	gc.cr, gc.sr = math.Cos(gc.rot), math.Sin(gc.rot)
	gc.X0, gc.Y0 = gc.xy(gc.camLat, gc.camLon, gc.ref, gc.rot)
	gc.setupTerrain(bc)
	gc.osm = nil
	gc.topH = 420
	if !dbgFlags["noosm"] {
		if c := nearOSMCity(gc.camLat, gc.camLon, max(20000, gc.hc*8)); c != nil {
			c.setFrame(gc.rot, gc.ref)
			gc.osm = c
			gc.topH = max(420, c.maxH+5)
			gc.osmB = 0
			if gc.tg != nil {
				gc.osmB = osmBase(c.lat0, c.lon0)
			}
		}
	}

	// light at the ground
	gc.L = bc.L
	le, ln, lu := gc.L.Dot(gc.E), gc.L.Dot(gc.N), gc.L.Dot(gc.U)
	gc.lX = gc.cr*gc.sx*le - gc.sr*ln
	gc.lY = gc.sr*gc.sx*le + gc.cr*ln
	gc.lH = lu
	gS := Vec3{gc.G.Dot(b.AX), gc.G.Dot(b.AY), gc.G.Dot(b.AZ) * bc.k}
	direct := bc.sunCol
	if bc.atmo != nil {
		odR, odM, sh := r.lightDepth(bc, gS.Mul(1.0000005), bc.LS)
		if sh {
			direct = Col{}
		} else {
			a := bc.atmo
			direct = direct.MulC(CV(expV(a.BetaR.Mul(-odR).Add(V(1, 1, 1).Mul(-a.BetaM * 1.1 * odM)))))
		}
	}
	shadow := r.eclipse(bc, gS, gc.U)
	horizon := smoothstep(-0.03, 0.04, lu)
	gc.sunC = direct.Mul(shadow * horizon)
	gc.skyC = bc.sunCol.MulC(RGB(0.72, 0.86, 1.15)).Mul(0.3 * smoothstep(-0.2, 0.25, lu) * max(shadow, 0.3))
	gc.night = smoothstep(0.06, -0.1, lu)
	gc.cloudSh = 1
	if bc.clouds && lu > 0 {
		gc.cloudSh = 1 - 0.6*cloudDensity(b, nL, 0.001, r.T)
	}
	h := hash3(int(gc.camLat), int(gc.camLon), 5)
	if hashf(h) < 0.55 {
		gc.lampCol = RGB(1.0, 0.62, 0.28) // sodium
	} else {
		gc.lampCol = RGB(0.95, 0.9, 0.8) // LED
	}
	if gc.osm != nil {
		gc.lampCol = gc.osm.st.lamp
	}

	// the player's ship: shadow and landing lamp
	gc.player = r.Player
	gc.r = r
	gc.lampK = 0
	if gc.player.On && gc.player.M != nil {
		gc.shipR = gc.player.M.Radius * 0.001 * 1.05
		Lm := gc.player.M.Radius * 0.001
		gc.lampPos = gc.player.Pos.Add(gc.player.Q.Rotate(V(0, Lm*0.45, -Lm*0.12)))
		gc.lampDir = gc.player.Q.Rotate(V(0, 0.45, -1).Norm())
		gc.lampK = gc.player.Lamp
		if dbgFlags["nolamp"] {
			gc.lampK = 0
		}
	}

	// trace in 3D only while buildings are a few pixels or more; beyond, the
	// block averages of the 2D cover take over
	gc.maxT = clamp(16/r.pixAng, 900, 7000)
	gc.on3D = gc.hc-gc.hg < min(g3DAlt, gc.maxT*0.85)
	if gc.on3D {
		gc.buildCache()
	}
	curGround = gc
}

// zoneRot is the street-grid rotation of the nearest city (0 in open country).
func (gc *groundCtx) zoneRot(lat, lon float64) float64 {
	best, rot := 80.0*80.0, 0.0
	cl := math.Cos(lat * deg)
	for i := range gc.cities {
		c := &gc.cities[i]
		dy := (lat - c.lat) * 111.195
		dx := angWrap(lon-c.lon) * 111.195 * cl
		if d := dx*dx + dy*dy; d < best {
			best, rot = d, c.rot
		}
	}
	return rot
}

// urban density at a place: real cities plus the night-light texture, broken
// into districts by noise. ~1 is a dense centre, 0.3 suburbs, <0.1 country.
func (gc *groundCtx) urban(lat, lon, X, Y, texDens float64) float64 {
	u := texDens * 0.75
	cl := math.Cos(lat * deg)
	for i := range gc.cities {
		c := &gc.cities[i]
		dy := (lat - c.lat) * 111.195
		dx := angWrap(lon-c.lon) * 111.195 * cl
		d2 := (dx*dx + dy*dy) / (c.r * c.r)
		if d2 < 14 {
			u = max(u, 1.18*math.Exp(-math.Pow(d2, 0.7)))
		}
	}
	n := FBM(V(X/3200, Y/3200, 7.7), 3, 2, 0.5)
	u = u*(0.78+0.75*n) + 0.05*n
	return clamp(u, 0, 1.3)
}

func riverVal(X, Y float64) float64 {
	return math.Abs(FBM(V(X/16000, Y/16000, 1.7), 3, 2, 0.5)) - 0.0065
}

func streetW(k int) float64 {
	if k%5 == 0 {
		return 30
	}
	return 16
}

// streetLum: how brightly a street is lit at night. Arterials are brighter
// and whiter; some side streets are dim, which breaks up the grid.
func streetLum(k int) float64 {
	if k%5 == 0 {
		return 1.3
	}
	return 0.35 + 0.75*hashf(hash3(k, 77, 5))
}

func makeBlock(i, j int, u, X, Y float64, river bool) gBlk {
	h := hash3(i, j, 91)
	b := gBlk{u: float32(u), seed: h, tower: -1}
	r1 := hashf(h >> 3)
	switch {
	case u > 0.12 && Noise3(X/650, Y/650, 3.3) > 0.4:
		b.kind = luPark
	case u > 0.25 && u < 0.95 && Noise3(X/1600, Y/1600, 8.8) > 0.42:
		b.kind = luIndustrial
	case u > 0.8:
		b.kind = luDense
	case u > 0.48:
		b.kind = luMid
	case u > 0.17:
		b.kind = luSuburb
	case FBM(V(X/2600, Y/2600, 4.4), 3, 2, 0.5) > 0.22:
		b.kind = luForest
	case u > 0.06 && r1 < (u-0.06)*4:
		b.kind = luSuburb
	default:
		b.kind = luRural
	}
	switch b.kind {
	case luDense:
		b.nx, b.ny = 4, 4
		b.h = float32(15 + 20*r1 + 30*clamp(u-0.95, 0, 0.35))
		b.court = hashf(h>>7) < 0.65
		b.glass = hashf(h>>9) < 0.1
		if Noise3(X/2400, Y/2400, 5.5) > 0.15 && hashf(h>>11) < 0.5 {
			b.tower = int8((h >> 13) % 16)
			b.th = float32(60 + 200*math.Pow(hashf(h>>17), 1.6)*clamp(u, 0, 1.2))
			b.glass = true
		}
	case luMid:
		b.nx, b.ny = 4, 3
		b.h = float32(9 + 10*r1)
		b.court = hashf(h>>7) < 0.4
		b.glass = hashf(h>>9) < 0.08
	case luSuburb:
		b.nx, b.ny = 6, 2
		b.h = float32(5.5 + 2.5*r1)
	case luIndustrial:
		b.nx, b.ny = 2, 2
		b.h = float32(8 + 8*r1)
	case luRural:
		if hashf(h>>5) < 0.035 {
			b.nx, b.ny = 1, 1
			b.h = 7
		}
	}
	b.maxH = b.h*1.3 + 6 // pitched roofs, plant rooms, tanks
	if b.tower >= 0 {
		b.maxH = float32(max(float64(b.maxH), float64(b.th)+60))
	}
	switch b.kind {
	case luSuburb, luPark:
		b.maxH = float32(max(float64(b.maxH), 15))
	case luForest:
		b.maxH = 19
	}
	if river {
		b.river = riverVal(X+gB/2, Y+gB/2) < 0.02
	}
	return b
}

// airfields are kept clear of the procedural city, so ships landing there
// (and people walking from them) find open ground.
var airfields = []struct{ lat, lon, r float64 }{
	{51.47, -0.45, 1.6}, // London Heathrow, the start location
}

func onAirfield(lat, lon float64) bool {
	for _, a := range airfields {
		dy := (lat - a.lat) * 111.195
		dx := angWrap(lon-a.lon) * 111.195 * math.Cos(lat*deg)
		if dx*dx+dy*dy < a.r*a.r {
			return true
		}
	}
	return false
}

func (gc *groundCtx) buildCache() {
	ci := int(math.Floor(gc.X0 / gB))
	cj := int(math.Floor(gc.Y0 / gB))
	n := int(gc.maxT/gB) + 3
	ok := 0.0
	if gc.osm != nil {
		ok = float64(len(gc.osm.bld))
	}
	key := [4]float64{gc.rot, gc.ref, float64(n), ok}
	if gc.blk != nil && key == gc.cacheKey && absI(ci-gc.ci0) < n/3 && absI(cj-gc.cj0) < n/3 && gc.cn >= n {
		gc.terrBounds(false)
		return
	}
	n += n / 3
	gc.ci0, gc.cj0, gc.cn = ci, cj, n
	gc.cacheKey = key
	size := 2*n + 1
	if cap(gc.blk) < size*size {
		gc.blk = make([]gBlk, size*size)
	}
	gc.blk = gc.blk[:size*size]
	texD := func(lat, lon float64) float64 {
		u, v := latLonUV(lat, lon)
		return clamp(earthLights.Sample(u, v)/1.4, 0, 1)
	}
	cR, sR := math.Cos(-gc.rot), math.Sin(-gc.rot)
	clRef := math.Cos(gc.ref * deg)
	for jj := 0; jj < size; jj++ {
		for ii := 0; ii < size; ii++ {
			i, j := ci-n+ii, cj-n+jj
			X, Y := (float64(i)+0.5)*gB, (float64(j)+0.5)*gB
			x := cR*X - sR*Y
			y := sR*X + cR*Y
			lat := y / gEarthR / deg
			lon := x / (gEarthR * clRef) / deg
			u := gc.urban(lat, lon, X, Y, texD(lat, lon))
			uu, vv := latLonUV(lat, lon)
			if earthLand.Sample(uu, vv) < 0.5 {
				u = 0
			}
			gc.blk[jj*size+ii] = makeBlock(i, j, u, X, Y, true)
			if onAirfield(lat, lon) {
				b := &gc.blk[jj*size+ii]
				b.kind, b.nx, b.ny, b.maxH, b.river, b.tower = luRural, 0, 0, 0, false, -1
			}
			if rl := reliefAt(lat, lon); rl > 260 {
				b := &gc.blk[jj*size+ii]
				b.river, b.dry, b.alp = false, true, rl > 500
			}
			if c := gc.osm; c != nil {
				ex, ey := c.fwd(X, Y)
				if m := max(c.half, c.ringHalf) + gB*0.75; math.Abs(ex) < m && math.Abs(ey) < m {
					b := &gc.blk[jj*size+ii]
					b.osm, b.maxH, b.nx = true, 0, 0
				}
			}
		}
	}
	gc.terrBounds(true)
}

// terrBounds finds the highest terrain in each cached block (again whenever
// the terrain levels it reads were rebuilt).
func (gc *groundCtx) terrBounds(force bool) {
	var key [3]*tLevel
	if gc.tg != nil {
		copy(key[:], gc.tg.lv[2:5])
	}
	if !force && key == gc.tKey {
		return
	}
	gc.tKey = key
	size := 2*gc.cn + 1
	nw := numWorkers()
	tops := make([]float64, nw)
	tree := snowLine(gc.camLat) - 1000
	var wg sync.WaitGroup
	for w := 0; w < nw; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			top := 0.0
			for jj := w; jj < size; jj += nw {
				for ii := 0; ii < size; ii++ {
					bk := &gc.blk[jj*size+ii]
					if gc.tg == nil {
						bk.thi = 0
						continue
					}
					i, j := gc.ci0-gc.cn+ii, gc.cj0-gc.cn+jj
					lo, hi := math.Inf(1), 0.0
					for b := 0; b <= 4; b++ {
						for a := 0; a <= 4; a++ {
							h := gc.terr((float64(i)+float64(a)/4)*gB, (float64(j)+float64(b)/4)*gB, 30)
							lo, hi = min(lo, h), max(hi, h)
						}
					}
					bk.thi = float32(hi + 4 + 0.15*(hi-lo))
					top = max(top, float64(bk.thi))
					if !bk.osm {
						steepen(bk, (hi-lo)/gB, hi, tree)
					}
				}
			}
			tops[w] = top
		}(w)
	}
	wg.Wait()
	gc.tMax = 0
	for _, t := range tops {
		gc.tMax = max(gc.tMax, t)
	}
}

// steepen turns building plots on steep slopes into forest, and forest above
// the tree line into open ground.
func steepen(bk *gBlk, slope, hi, tree float64) {
	switch bk.kind {
	case luSuburb, luMid, luDense, luIndustrial, luPark:
		if slope < 0.3 {
			return
		}
		*bk = gBlk{kind: luForest, seed: bk.seed, tower: -1, maxH: 19, thi: bk.thi, dry: bk.dry, u: bk.u, alp: true}
		fallthrough
	case luForest:
		if hi > tree+80*hashf(bk.seed>>9) {
			*bk = gBlk{kind: luRural, seed: bk.seed, tower: -1, thi: bk.thi, dry: bk.dry, u: bk.u, alp: true}
		}
	case luRural:
		if slope > 0.35 || hi > tree {
			bk.nx, bk.ny, bk.maxH, bk.alp = 0, 0, 0, true
		}
	}
}

func (gc *groundCtx) block(i, j int) *gBlk {
	ii, jj := i-gc.ci0+gc.cn, j-gc.cj0+gc.cn
	size := 2*gc.cn + 1
	if ii < 0 || jj < 0 || ii >= size || jj >= size {
		return nil
	}
	return &gc.blk[jj*size+ii]
}

// ---------------------------------------------------------------------------
// ray tracing

type gRay struct {
	ox, oy, oh    float64
	vx, vy, vh    float64
	ivx, ivy, ivh float64
	kap           float64 // curvature: height gain per t²
}

type gHit struct {
	t              float64
	kind           uint8 // 1 building, 2 tree, 3 ground
	face           int8  // 0 x-wall, 1 y-wall, 2 roof
	sign           float64
	x0, y0, x1, y1 float64
	h              float64
	seed           uint32
	glass          bool
	z1             float64
	ln             Vec3 // local normal (pattern X, Y, up)
	pkind, tile    uint8
	cx, cy, cz, rr float64
	blk            *gBlk
	bi, bj         int
	X, Y, H        float64
	occl           float64
	ob             *oBld
	oring, oedge   int
	os             float64
	base           float64 // ground height under the object (m)
}

// hits2D reports whether the ray's ground track crosses a rectangle before tmax.
func (ry *gRay) hits2D(x0, y0, x1, y1, tmax float64) bool {
	tx0, tx1 := (x0-ry.ox)*ry.ivx, (x1-ry.ox)*ry.ivx
	if tx0 > tx1 {
		tx0, tx1 = tx1, tx0
	}
	ty0, ty1 := (y0-ry.oy)*ry.ivy, (y1-ry.oy)*ry.ivy
	if ty0 > ty1 {
		ty0, ty1 = ty1, ty0
	}
	return max(tx0, ty0) <= min(min(tx1, ty1), tmax) && min(tx1, ty1) >= 0
}

func inv(v float64) float64 {
	if math.Abs(v) < 1e-12 {
		v = 1e-12
	}
	return 1 / v
}

func (ry *gRay) set(vx, vy, vh float64) {
	ry.vx, ry.vy, ry.vh = vx, vy, vh
	ry.ivx, ry.ivy, ry.ivh = inv(vx), inv(vy), inv(vh)
}

// box returns the entry distance and face of an axis-aligned box [x0,x1]×[y0,y1]×[0,h].
func (ry *gRay) box(oh, x0, y0, x1, y1, h float64) (float64, int8, bool) {
	tx0, tx1 := (x0-ry.ox)*ry.ivx, (x1-ry.ox)*ry.ivx
	if tx0 > tx1 {
		tx0, tx1 = tx1, tx0
	}
	ty0, ty1 := (y0-ry.oy)*ry.ivy, (y1-ry.oy)*ry.ivy
	if ty0 > ty1 {
		ty0, ty1 = ty1, ty0
	}
	th0, th1 := (0-oh)*ry.ivh, (h-oh)*ry.ivh
	if th0 > th1 {
		th0, th1 = th1, th0
	}
	tn, f := tx0, int8(0)
	if ty0 > tn {
		tn, f = ty0, 1
	}
	if th0 > tn {
		tn, f = th0, 2
	}
	tf := min(tx1, min(ty1, th1))
	if tn > tf || tf < 0 {
		return 0, 0, false
	}
	return tn, f, true
}

func (ry *gRay) sphere(oh, cx, cy, cz, r float64) (float64, bool) {
	ox, oy, oz := ry.ox-cx, ry.oy-cy, oh-cz
	a := ry.vx*ry.vx + ry.vy*ry.vy + ry.vh*ry.vh
	b := ox*ry.vx + oy*ry.vy + oz*ry.vh
	c := ox*ox + oy*oy + oz*oz - r*r
	disc := b*b - a*c
	if disc < 0 {
		return 0, false
	}
	t := (-b - math.Sqrt(disc)) / a
	if t < 0 {
		t = (-b + math.Sqrt(disc)) / a
		if t < 0 {
			return 0, false
		}
	}
	return t, true
}

// interior returns the block's buildable area in block-local metres.
func blockInterior(i, j int, bk *gBlk) (x0, y0, x1, y1 float64) {
	if bk.kind >= luPark {
		return streetW(i) / 2, streetW(j) / 2, gB - streetW(i+1)/2, gB - streetW(j+1)/2
	}
	return 0, 0, gB, gB
}

// hitBlock finds the nearest object of a block hit by the ray (block-local
// coordinates are handled internally). With any=true it returns as soon as
// something blocks the ray (shadow rays).
func (gc *groundCtx) hitBlock(i, j int, bk *gBlk, ry *gRay, oh, tmax float64, any bool, h *gHit) bool {
	bx, by := float64(i)*gB, float64(j)*gB
	best := tmax
	found := false
	if bk.nx > 0 {
		ix0, iy0, ix1, iy1 := blockInterior(i, j, bk)
		sw := 3.0
		if bk.kind == luRural {
			sw = 0
		}
		ix0 += sw
		iy0 += sw
		ix1 -= sw
		iy1 -= sw
		lw := (ix1 - ix0) / float64(bk.nx)
		lh := (iy1 - iy0) / float64(bk.ny)
		for b := 0; b < int(bk.ny); b++ {
			for a := 0; a < int(bk.nx); a++ {
				idx := b*int(bk.nx) + a
				ls := hash3(i*8+a, j*8+b, 17)
				var x0, y0, x1, y1, ht float64
				lx0, ly0 := bx+ix0+float64(a)*lw, by+iy0+float64(b)*lh
				switch bk.kind {
				case luDense, luMid:
					if bk.court && a > 0 && b > 0 && a < int(bk.nx)-1 && b < int(bk.ny)-1 && int(bk.tower) != idx {
						continue
					}
					in := 0.4
					if bk.kind == luMid {
						in = 1 + 2.5*hashf(ls>>4)
					}
					x0, y0, x1, y1 = lx0+in, ly0+in, lx0+lw-in, ly0+lh-in
					ht = float64(bk.h) * (0.75 + 0.5*hashf(ls))
					if int(bk.tower) == idx {
						ht = float64(bk.th)
						x0, y0, x1, y1 = lx0+2, ly0+2, lx0+lw-2, ly0+lh-2
					}
				case luSuburb:
					if hashf(ls>>6) < 0.12 {
						continue
					}
					hw := 4 + 2*hashf(ls>>3)
					hd := 8 + 3*hashf(ls>>8)
					cx := lx0 + lw/2 + (hashf(ls>>11)-0.5)*(lw-2*hw-2)
					if b == 0 {
						y0 = ly0 + 6
						y1 = y0 + hd
					} else {
						y1 = ly0 + lh - 6
						y0 = y1 - hd
					}
					x0, x1 = cx-hw, cx+hw
					ht = float64(bk.h) * (0.85 + 0.3*hashf(ls))
				case luIndustrial:
					in := 4.0
					x0, y0, x1, y1 = lx0+in, ly0+in, lx0+lw-in, ly0+lh-in
					ht = float64(bk.h) * (0.8 + 0.4*hashf(ls))
				case luRural:
					cx, cy := bx+gB/2+(hashf(ls)-0.5)*60, by+gB/2+(hashf(ls>>5)-0.5)*60
					x0, y0, x1, y1 = cx-7, cy-5, cx+7, cy+5
					ht = 7
				default:
					continue
				}
				if bk.river && riverVal((x0+x1)/2, (y0+y1)/2) < 0.002 {
					continue
				}
				if !ry.hits2D(x0-1, y0-1, x1+1, y1+1, best) {
					continue
				}
				// the lot stands on its lowest corner (dug into the slope)
				base := 0.0
				if gc.tg != nil {
					base = min(min(gc.terr(x0, y0, 2), gc.terr(x1, y0, 2)), min(gc.terr(x0, y1, 2), gc.terr(x1, y1, 2)))
				}
				ohl := oh - base
				var ps gParts
				lotParts(bk.kind, x0, y0, x1, y1, ht, ls, int(bk.tower) == idx, &ps)
				for k := 0; k < ps.n; k++ {
					p := &ps.p[k]
					if ry.vh >= 0 && ohl > p.top() {
						continue
					}
					t, f, ln, ok := ry.hitPart(ohl, p)
					if !ok || t >= best || t < 0 {
						continue
					}
					if any {
						h.occl = 1
						return true
					}
					best, found = t, true
					h.t, h.kind, h.face, h.ln = t, 1, f, ln
					h.x0, h.y0, h.x1, h.y1, h.h, h.z1 = p.x0, p.y0, p.x1, p.y1, ht, p.z1
					h.pkind, h.tile = p.kind, p.tile
					h.seed = ls ^ bk.seed
					h.base = base
					h.glass = bk.glass && (bk.kind == luDense || int(bk.tower) == idx) && p.kind != pRoofUnit
				}
			}
		}
	}
	// trees
	var nt, gx, gy int
	var spacing float64
	switch bk.kind {
	case luPark:
		nt, spacing = 6, gB/6
	case luForest:
		nt, spacing = 9, gB/9
	case luSuburb:
		nt, spacing = 6, gB/6
	}
	gx, gy = nt, nt
	if bk.kind == luSuburb {
		gy = 2
	}
	for b := 0; b < gy; b++ {
		for a := 0; a < gx; a++ {
			th := hash3(i*16+a, j*16+b, 29)
			var cx, cy, cz, rr float64
			switch bk.kind {
			case luPark:
				if hashf(th) > 0.5 {
					continue
				}
				cx = bx + (float64(a)+0.2+0.6*hashf(th>>4))*spacing
				cy = by + (float64(b)+0.2+0.6*hashf(th>>8))*spacing
				rr = 3 + 3*hashf(th>>12)
			case luForest:
				if hashf(th) > 0.85 {
					continue
				}
				cx = bx + (float64(a)+0.15+0.7*hashf(th>>4))*spacing
				cy = by + (float64(b)+0.15+0.7*hashf(th>>8))*spacing
				rr = 3.5 + 3*hashf(th>>12)
			case luSuburb:
				if hashf(th) > 0.7 {
					continue
				}
				ix0, iy0, _, iy1 := blockInterior(i, j, bk)
				lw := (gB - streetW(i)/2 - streetW(i+1)/2 - 6) / 6
				cx = bx + ix0 + 3 + (float64(a)+0.25+0.5*hashf(th>>4))*lw
				if b == 0 {
					cy = by + (iy0+iy1)/2 - 6 - 6*hashf(th>>8)
				} else {
					cy = by + (iy0+iy1)/2 + 6 + 6*hashf(th>>8)
				}
				rr = 2.5 + 2.5*hashf(th>>12)
			}
			cz = rr + 1.5 + 3*hashf(th>>16)
			if bk.river && riverVal(cx, cy) < 0.002 {
				continue
			}
			if !ry.hits2D(cx-rr, cy-rr, cx+rr, cy+rr, best) {
				continue
			}
			base := 0.0
			if gc.tg != nil {
				base = gc.terr(cx, cy, 2) - 0.5
			}
			t, ok := ry.sphere(oh-base, cx, cy, cz, rr)
			if !ok || t >= best {
				continue
			}
			if any {
				h.occl = max(h.occl, 0.8)
				if h.occl >= 0.8 {
					return true
				}
				continue
			}
			best, found = t, true
			h.t, h.kind = t, 2
			h.cx, h.cy, h.cz, h.rr = cx, cy, cz, rr
			h.seed = th
			h.base = base
		}
	}
	if found {
		h.blk, h.bi, h.bj = bk, i, j
	}
	return found
}

// march walks the block grid along the ray between t0 and t1.
func (gc *groundCtx) march(ry *gRay, t0, t1 float64, any bool, h *gHit) bool {
	if t1 <= t0 {
		return false
	}
	X := ry.ox + ry.vx*t0
	Y := ry.oy + ry.vy*t0
	i := int(math.Floor(X / gB))
	j := int(math.Floor(Y / gB))
	si, sj := 1, 1
	if ry.vx < 0 {
		si = -1
	}
	if ry.vy < 0 {
		sj = -1
	}
	nextB := func(c int, s int, o, v float64) float64 {
		edge := float64(c) * gB
		if s > 0 {
			edge += gB
		}
		return (edge - o) / v
	}
	tmx := math.Inf(1)
	if math.Abs(ry.vx) > 1e-12 {
		tmx = nextB(i, si, ry.ox, ry.vx)
	}
	tmy := math.Inf(1)
	if math.Abs(ry.vy) > 1e-12 {
		tmy = nextB(j, sj, ry.oy, ry.vy)
	}
	dtx := gB * math.Abs(ry.ivx)
	dty := gB * math.Abs(ry.ivy)
	t := t0
	for steps := 0; steps < 400 && t < t1; steps++ {
		tn := min(min(tmx, tmy), t1)
		if bk := gc.block(i, j); bk != nil && bk.maxH > 0 {
			tm := (t + tn) / 2
			oh := ry.oh + ry.kap*tm*tm
			hin := oh + ry.vh*t
			hout := oh + ry.vh*tn
			if min(hin, hout) < float64(bk.maxH+bk.thi) {
				if gc.hitBlock(i, j, bk, ry, oh, t1, any, h) && (!any || h.occl >= 0.8) {
					return true
				}
			}
		} else if bk == nil {
			return false
		}
		if tmx < tmy {
			i += si
			t = tmx
			tmx += dtx
		} else {
			j += sj
			t = tmy
			tmy += dty
		}
	}
	return false
}

// trace casts a camera ray (world direction d) into the near-ground scene.
// tg is the ground distance in metres (Inf when the ray misses the planet).
func (gc *groundCtx) trace(d Vec3, tg float64, h *gHit) bool {
	de, dn, du := d.Dot(gc.E), d.Dot(gc.N), d.Dot(gc.U)
	var ry gRay
	ry.ox, ry.oy, ry.oh = gc.X0, gc.Y0, gc.hc
	ry.set(gc.cr*gc.sx*de-gc.sr*dn, gc.sr*gc.sx*de+gc.cr*dn, du)
	ry.kap = (1 - du*du) / (2 * gEarthR)
	top := gc.topH + gc.tMax
	t0 := 0.0
	if gc.hc > top {
		if du >= 0 {
			return false
		}
		t0 = (gc.hc - top) / -du
	}
	t1 := min(tg, gc.maxT)
	if du > 0 {
		t1 = min(t1, (top-gc.hc)/du)
	}
	hitP := t0 < t1 && gc.march(&ry, t0, t1, false, h)
	if c := gc.osm; c != nil && t0 < t1 {
		var ho gHit
		te := t1
		if hitP {
			te = h.t
		}
		ro := ry
		ro.oh -= gc.osmB
		if c.trace(&ro, t0, te, false, &ho) {
			*h = ho
			h.base = gc.osmB
			hitP = true
			X := ry.ox + ry.vx*h.t
			Y := ry.oy + ry.vy*h.t
			i, j := int(math.Floor(X/gB)), int(math.Floor(Y/gB))
			h.blk, h.bi, h.bj = gc.block(i, j), i, j
		}
	}
	if hitP {
		h.X = ry.ox + ry.vx*h.t
		h.Y = ry.oy + ry.vy*h.t
		h.H = gc.hc + ry.vh*h.t + ry.kap*h.t*h.t - h.base
		return true
	}
	if tg <= gc.maxT {
		h.t, h.kind = tg, 3
		h.X = ry.ox + ry.vx*tg
		h.Y = ry.oy + ry.vy*tg
		h.H = 0
		h.base = gc.hc + ry.vh*tg + ry.kap*tg*tg
		i, j := int(math.Floor(h.X/gB)), int(math.Floor(h.Y/gB))
		h.blk, h.bi, h.bj = gc.block(i, j), i, j
		return true
	}
	return false
}

// sunOcclusion traces towards the sun from a point (pattern coordinates).
func (gc *groundCtx) sunOcclusion(X, Y, H float64) float64 {
	if gc.lH <= 0.005 {
		return 1
	}
	var ry gRay
	ry.ox, ry.oy, ry.oh = X, Y, H+0.05
	ry.set(gc.lX, gc.lY, gc.lH)
	tmax := min(900, (gc.topH+gc.tMax-H)/gc.lH)
	var h gHit
	if gc.march(&ry, 0.06, tmax, true, &h) {
		return h.occl
	}
	if gc.osm != nil {
		ry.oh -= gc.osmB
		gc.osm.trace(&ry, 0.06, tmax, true, &h)
	}
	return h.occl
}

// shipShadow tests the sun ray from p (camera-relative km) against the ship mesh.
func (gc *groundCtx) shipShadow(p Vec3) float64 {
	pl := gc.player
	if !pl.On || pl.M == nil {
		return 1
	}
	v := pl.Pos.Sub(p)
	s := v.Dot(gc.L)
	if s <= 0 || v.Sub(gc.L.Mul(s)).Len2() > gc.shipR*gc.shipR {
		return 1
	}
	if gc.r.shadowMap(pl.M, pl.Q, gc.L).lit(pl.Q.Conj().Rotate(p.Sub(pl.Pos)).Mul(1000)) {
		return 1
	}
	return 0.12
}

// playerShadow tests the sun ray (direction L) from p (camera-relative km)
// against the player's ship.
func (r *Renderer) playerShadow(p, L Vec3) float64 {
	pl := r.Player
	if !pl.On || pl.M == nil {
		return 1
	}
	rad := pl.M.Radius * 0.001 * 1.05
	v := pl.Pos.Sub(p)
	s := v.Dot(L)
	if s <= 0 || v.Sub(L.Mul(s)).Len2() > rad*rad {
		return 1
	}
	if r.shadowMap(pl.M, pl.Q, L).lit(pl.Q.Conj().Rotate(p.Sub(pl.Pos)).Mul(1000)) {
		return 1
	}
	return 0
}

// shipShadowMap is the player's ship seen from the sun: for each cell of a
// grid across the sun's rays, how far sunward the hull reaches. A point is in
// the ship's shadow when hull lies on its sunward side in its cell.
type shipShadowMap struct {
	m    *Mesh
	q    Quat
	l    Vec3 // sun direction (world)
	L    Vec3 // sun direction (ship frame)
	u, v Vec3
	n    int
	cell float64
	half float64
	top  []float32
}

// shadowMap returns the shadow map for mesh m with rotation q under the sun
// direction L, rebuilding it when they changed.
func (r *Renderer) shadowMap(m *Mesh, q Quat, L Vec3) *shipShadowMap {
	r.shMu.Lock()
	defer r.shMu.Unlock()
	sm := r.shMap
	if sm != nil && sm.m == m && sm.q == q && sm.l.Sub(L).Len2() < 1e-10 {
		return sm
	}
	if sm == nil || sm.m != m {
		sm = &shipShadowMap{}
	}
	sm.m, sm.q, sm.l = m, q, L
	Ls := q.Conj().Rotate(L).Norm()
	sm.L = Ls
	sm.u = Ls.Cross(V(0, 0, 1))
	if sm.u.Len2() < 1e-6 {
		sm.u = Ls.Cross(V(1, 0, 0))
	}
	sm.u = sm.u.Norm()
	sm.v = Ls.Cross(sm.u)
	sm.half = m.Radius * 1.05
	sm.n = clampI(int(2*sm.half/0.12), 16, 768)
	sm.cell = 2 * sm.half / float64(sm.n)
	if len(sm.top) != sm.n*sm.n {
		sm.top = make([]float32, sm.n*sm.n)
	}
	for i := range sm.top {
		sm.top[i] = -1e9
	}
	put := func(x, y, z float64) {
		i, j := int((x+sm.half)/sm.cell), int((y+sm.half)/sm.cell)
		if i < 0 || j < 0 || i >= sm.n || j >= sm.n {
			return
		}
		k := j*sm.n + i
		sm.top[k] = max(sm.top[k], float32(z))
	}
	for _, t := range m.Tris {
		var px, py, pz [3]float64
		for k, p := range [3]Vec3{t.A, t.B, t.C} {
			px[k], py[k], pz[k] = p.Dot(sm.u), p.Dot(sm.v), p.Dot(Ls)
			put(px[k], py[k], pz[k])
		}
		x0, x1 := min(px[0], min(px[1], px[2])), max(px[0], max(px[1], px[2]))
		y0, y1 := min(py[0], min(py[1], py[2])), max(py[0], max(py[1], py[2]))
		den := (py[1]-py[2])*(px[0]-px[2]) + (px[2]-px[1])*(py[0]-py[2])
		if math.Abs(den) < 1e-9 {
			continue
		}
		for j := int((y0 + sm.half) / sm.cell); j <= int((y1+sm.half)/sm.cell); j++ {
			cy := (float64(j)+0.5)*sm.cell - sm.half
			for i := int((x0 + sm.half) / sm.cell); i <= int((x1+sm.half)/sm.cell); i++ {
				cx := (float64(i)+0.5)*sm.cell - sm.half
				a := ((py[1]-py[2])*(cx-px[2]) + (px[2]-px[1])*(cy-py[2])) / den
				b := ((py[2]-py[0])*(cx-px[2]) + (px[0]-px[2])*(cy-py[2])) / den
				c := 1 - a - b
				if a < -0.01 || b < -0.01 || c < -0.01 {
					continue
				}
				put(cx, cy, a*pz[0]+b*pz[1]+c*pz[2])
			}
		}
	}
	r.shMap = sm
	return sm
}

// lit says whether a point (ship frame, m) sees the sun past the hull.
func (sm *shipShadowMap) lit(o Vec3) bool {
	i := int((o.Dot(sm.u) + sm.half) / sm.cell)
	j := int((o.Dot(sm.v) + sm.half) / sm.cell)
	if i < 0 || j < 0 || i >= sm.n || j >= sm.n {
		return true
	}
	return float64(sm.top[j*sm.n+i]) <= o.Dot(sm.L)
}

func rayTri(o, d, a, b, c Vec3) bool {
	e1, e2 := b.Sub(a), c.Sub(a)
	p := d.Cross(e2)
	det := e1.Dot(p)
	if math.Abs(det) < 1e-12 {
		return false
	}
	id := 1 / det
	tv := o.Sub(a)
	u := tv.Dot(p) * id
	if u < 0 || u > 1 {
		return false
	}
	q := tv.Cross(e1)
	v := d.Dot(q) * id
	if v < 0 || u+v > 1 {
		return false
	}
	return e2.Dot(q)*id > 0
}

// ---------------------------------------------------------------------------
// surfaces

type gSurf struct {
	alb   Col
	spec  float64
	emit  Col
	pool  float64 // street-lamp illumination
	water bool
}

var (
	roofCols = []Col{RGB(0.13, 0.13, 0.14), RGB(0.19, 0.19, 0.2), RGB(0.26, 0.25, 0.24), RGB(0.28, 0.14, 0.09), RGB(0.11, 0.12, 0.14), RGB(0.32, 0.31, 0.3), RGB(0.22, 0.17, 0.14)}
	wallCols = []Col{RGB(0.36, 0.35, 0.33), RGB(0.33, 0.18, 0.12), RGB(0.46, 0.4, 0.3), RGB(0.55, 0.53, 0.5), RGB(0.28, 0.28, 0.3), RGB(0.5, 0.44, 0.36)}
	carCols  = []Col{RGB(0.6, 0.6, 0.62), RGB(0.05, 0.05, 0.06), RGB(0.5, 0.06, 0.05), RGB(0.08, 0.12, 0.3), RGB(0.7, 0.7, 0.7), RGB(0.25, 0.25, 0.27)}
)

// surf gives the ground cover at pattern coordinates (X, Y). fpm is the pixel
// footprint in metres (for filtering); night 0..1.
func (gc *groundCtx) surf(X, Y, fpm, night float64, bk *gBlk, i, j int, base Col) gSurf {
	return gc.surfLOD(X, Y, fpm, night, bk, i, j, base, false)
}

// surfLOD is surf with the option to force the block-average look (used when
// fading the 3D view into the flat ground) while still filtering the streets
// with the real pixel footprint.
func (gc *groundCtx) surfLOD(X, Y, fpm, night float64, bk *gBlk, i, j int, base Col, avgLook bool) (s gSurf) {
	if c := gc.osm; c != nil {
		if x, y := c.fwd(X, Y); c.coversAny(x, y) {
			if agl := gc.hc - gc.osmB; gc.pixAng > 0 && agl > 1 {
				fpm *= clamp(fpm/(gc.pixAng*agl), 1, 12)
			}
			if avgLook {
				fpm = max(fpm, 8)
			}
			so := c.surfAny(x, y, fpm, night, gc.t)
			if f := c.edgeFade(x, y); f < 1 {
				defer func() { s = blendSurf(s, so, f) }()
			} else {
				return so
			}
		}
	}
	// woods and fields: wavy borders instead of the block grid's squares
	if (bk.kind == luRural || bk.kind == luForest) && gc.blk != nil {
		wx := X + 38*Noise3(X*0.012, Y*0.012, 1.7)
		wy := Y + 38*Noise3(X*0.012+5.2, Y*0.012, 2.9)
		if iw, jw := int(math.Floor(wx/gB)), int(math.Floor(wy/gB)); iw != i || jw != j {
			if nb := gc.block(iw, jw); nb != nil && (nb.kind == luRural || nb.kind == luForest) {
				bk = nb
			}
		}
	}
	lx, ly := X-float64(i)*gB, Y-float64(j)*gB
	// at grazing angles a pixel covers a long strip of ground: filter by its
	// long axis (flat ground: distance = fpm/pixAng, 1/cos = distance/hc)
	if agl := gc.hc - gc.hg; gc.pixAng > 0 && agl > 1 {
		fpm *= clamp(fpm/(gc.pixAng*agl), 1, 12)
	}
	detail := smoothstep(60, 12, fpm)
	if bk.kind >= luPark && (fpm > 14 || avgLook) {
		// blocks smaller than a few pixels: use the block's average look
		fl := smoothstep(14, 40, fpm)
		if avgLook {
			fl = 1
		}
		// streets as box-filtered lines so the grid stays visible from altitude
		cov, lum := 0.0, 0.0
		{
			dx, hx := lx, streetW(i)/2
			if gB-lx < dx {
				dx, hx = gB-lx, streetW(i+1)/2
			}
			dy, hy := ly, streetW(j)/2
			if gB-ly < dy {
				dy, hy = gB-ly, streetW(j+1)/2
			}
			// at grazing angles the footprint is stretched along the view
			// direction (flat ground: distance = fpm/pixAng, cos = hc/distance)
			fa := fpm
			fw := min(fa, gB*0.8)
			lc := func(d, hw float64) float64 {
				return clamp((min(d+fw/2, hw)-max(d-fw/2, -hw))/fw, 0, 1)
			}
			li, lj := i, j
			if gB-lx < lx {
				li = i + 1
			}
			if gB-ly < ly {
				lj = j + 1
			}
			cx, cy := lc(dx, hx), lc(dy, hy)
			cov = max(cx, cy)
			lum = max(cx*streetLum(li), cy*streetLum(lj))
			// once a pixel spans whole blocks, use the mean street coverage
			if k := smoothstep(gB*0.25, gB*1.2, fa); k > 0 {
				mx, my := (streetW(i)+streetW(i+1))/(2*gB), (streetW(j)+streetW(j+1))/(2*gB)
				mc := 1 - (1-mx)*(1-my)
				ml := (mx*(streetLum(i)+streetLum(i+1)) + my*(streetLum(j)+streetLum(j+1))) / 2
				cov = mix(cov, mc, k)
				lum = mix(lum, ml, k)
			}
		}
		avg := blockAvg(bk).Lerp(RGB(0.075, 0.075, 0.08), cov)
		// the average street lighting is about half the lamp-centre level;
		// districts differ, which reads as a carpet of lights from altitude
		avgPool := lum * 0.45 * (0.75 + 0.5*hashf(bk.seed>>11))
		var avgEmit Col
		if night > 0 {
			// lit asphalt plus the lamp heads themselves, averaged
			avgEmit = gc.lampCol.Mul(avgPool * night * 0.09)
			if bk.kind >= luSuburb {
				// lit windows, yards and signs between the streets
				g := []float64{luSuburb: 0.012, luMid: 0.02, luDense: 0.03}
				var w float64
				if int(bk.kind) < len(g) {
					w = g[bk.kind]
				}
				w *= (0.5 + float64(bk.u)) * (0.6 + 0.8*hashf(bk.seed>>17)) * (1 - cov)
				avgEmit = avgEmit.Add(RGB(1, 0.78, 0.52).Mul(w * night))
			}
		}
		if fl >= 1 {
			s.alb = avg
			s.pool = avgPool
			s.emit = avgEmit
			gc.water(X, Y, bk, &s, cov > 0.5)
			return s
		}
		defer func() {
			s.alb = s.alb.Lerp(avg, fl)
			s.emit = s.emit.Lerp(avgEmit, fl)
		}()
	}
	switch {
	case bk.kind >= luPark:
		wl, wr := streetW(i)/2, streetW(i+1)/2
		wb, wt := streetW(j)/2, streetW(j+1)/2
		inX := lx >= wl && lx <= gB-wr
		inY := ly >= wb && ly <= gB-wt
		if !inX || !inY {
			s = gc.street(X, Y, lx, ly, fpm, night, i, j, inX, inY, bk)
			break
		}
		ex := min(lx-wl, gB-wr-lx)
		ey := min(ly-wb, gB-wt-ly)
		edge := min(ex, ey)
		if edge < 3 && bk.kind != luPark {
			// pavement, lit by the street lamps
			s.alb = RGB(0.27, 0.26, 0.25)
			s.pool = gc.lampPool(X, Y, lx, ly, fpm, i, j) * 0.45
			break
		}
		switch bk.kind {
		case luDense, luMid:
			s.alb = RGB(0.2, 0.19, 0.18)
			if hashf(bk.seed>>21) < 0.4 {
				s.alb = RGB(0.07, 0.11, 0.05)
			}
			if detail < 1 {
				// from above: roofs
				ls := hash3(i*8+int(clamp((lx-wl-3)/((gB-wl-wr-6)/float64(bk.nx)), 0, float64(bk.nx)-1)), j*8+int(clamp((ly-wb-3)/((gB-wb-wt-6)/float64(bk.ny)), 0, float64(bk.ny)-1)), 17)
				rc := roofCols[(ls^bk.seed)%uint32(len(roofCols))]
				s.alb = s.alb.Lerp(rc, (1-detail)*0.85)
			}
		case luSuburb:
			n := Noise3(X*0.15, Y*0.15, 2)
			s.alb = RGB(0.07, 0.12, 0.04).Mul(1 + 0.3*n)
			if detail < 1 {
				s.alb = s.alb.Lerp(RGB(0.16, 0.12, 0.09), (1-detail)*0.35)
			}
		case luIndustrial:
			s.alb = RGB(0.28, 0.27, 0.25)
			if detail < 1 {
				s.alb = s.alb.Lerp(RGB(0.4, 0.4, 0.39), (1-detail)*0.6)
			}
		case luPark:
			n := Noise3(X*0.05, Y*0.05, 4)
			s.alb = RGB(0.06, 0.12, 0.035).Mul(1 + 0.35*n)
			// paths
			p := min(math.Abs(lx-ly), math.Abs(lx+ly-gB))
			if p < 1.5 {
				s.alb = RGB(0.3, 0.27, 0.22)
			}
			if detail < 1 {
				s.alb = s.alb.Lerp(RGB(0.04, 0.09, 0.03), (1-detail)*0.5)
			}
		}
	case bk.kind == luForest:
		n := FBM(V(X*0.12, Y*0.12, 6), octFor(fpm*0.12, 1, 3), 2, 0.5)
		s.alb = RGB(0.025, 0.06, 0.02).Mul(1 + 0.6*n)
	case bk.alp:
		// natural ground: meadow, scrub and scree in patches
		n := FBM(V(X*0.013, Y*0.013, 2.2), octFor(fpm*0.013, 1, 5), 2.1, 0.5)
		c := base.Mul(1.1).Lerp(RGB(0.07, 0.1, 0.04), 0.3)
		s.alb = c.Lerp(RGB(0.03, 0.06, 0.025), smoothstep(0.15, 0.45, n)*0.6).Lerp(RGB(0.2, 0.19, 0.16), smoothstep(-0.25, -0.5, n)*0.5)
	default:
		s = gc.fields(X, Y, fpm, base)
	}
	gc.water(X, Y, bk, &s, s.spec < 0)
	if s.spec < 0 {
		s.spec = 0
	}
	if night > 0 && s.pool > 0 {
		// lamps light the surface: brightness follows its albedo
		s.emit = s.emit.Add(s.alb.MulC(gc.lampCol).Mul(s.pool * night * 1.7))
	}
	return s
}

// lampPool: light from street lamps along the four streets of a block.
func (gc *groundCtx) lampPool(X, Y, lx, ly, fpm float64, i, j int) float64 {
	const sp = 34.0
	p := 0.0
	mk := smoothstep(3, 10, fpm)
	try := func(across, along float64, line int) {
		a := math.Mod(along, sp)
		if a < 0 {
			a += sp
		}
		d := min(a, sp-a)
		g := math.Exp(-across * across / 70)
		// pools under a few pixels: their mean along the street
		v := g * mix(math.Exp(-d*d/70), math.Sqrt(70*math.Pi)/sp, mk)
		p = max(p, v*streetLum(line))
	}
	try(lx-streetW(i)/2, Y, i)
	try(gB-streetW(i+1)/2-lx, Y+11, i+1)
	try(ly-streetW(j)/2, X+5, j)
	try(gB-streetW(j+1)/2-ly, X+19, j+1)
	return p
}

func (gc *groundCtx) street(X, Y, lx, ly, fpm, night float64, i, j int, inX, inY bool, bk *gBlk) gSurf {
	var s gSurf
	s.spec = -1 // marks a street (bridges over rivers)
	n := Noise3(X*0.3, Y*0.3, 9)
	s.alb = RGB(0.065, 0.065, 0.07).Mul(1 + 0.15*n)
	// across/along coordinates of the street we are on
	var a, hw, along float64
	var line int
	dir := 1.0
	if !inX && inY || (!inX && !inY && min(lx, gB-lx) < min(ly, gB-ly)) {
		if lx < gB/2 {
			a, line = lx, i
		} else {
			a, line = lx-gB, i+1
		}
		along = Y
	} else {
		if ly < gB/2 {
			a, line = ly, j
		} else {
			a, line = ly-gB, j+1
		}
		along = X
		dir = -1
	}
	hw = streetW(line) / 2
	inter := !inX && !inY
	if !inter && fpm < 2 {
		// dashed centre line
		if math.Abs(a) < 0.15 && math.Mod(math.Abs(along), 9) < 4.5 {
			s.alb = RGB(0.55, 0.55, 0.5)
		}
		if hw > 10 && math.Abs(math.Abs(a)-hw/2) < 0.1 && math.Mod(math.Abs(along)+3, 9) < 3 {
			s.alb = RGB(0.45, 0.45, 0.42)
		}
	}
	// street lamps
	{
		const sp = 34.0
		m := math.Mod(along+float64(line)*7, sp)
		if m < 0 {
			m += sp
		}
		d := min(m, sp-m)
		da := math.Abs(a) - hw + 0.5
		pool := math.Exp(-(da*da + d*d) / 80)
		// once pools are under a few pixels, use their mean along the street
		mean := math.Exp(-da*da/80) * math.Sqrt(80*math.Pi) / sp
		sl := streetLum(line)
		s.pool = mix(pool, mean, smoothstep(3, 10, fpm)) * sl
		// the lamp heads: small bright dots, area filtered by the footprint
		if night > 0 {
			w := max(0.7, fpm)
			k := (0.7 * 0.7) / (w * w) * math.Exp(-(da*da+d*d)/(w*w))
			s.emit = s.emit.Add(gc.lampCol.Mul(k * 5 * night * sl))
		}
	}
	// traffic
	if !inter {
		lanes := 1
		if hw > 10 {
			lanes = 2
		}
		dens := 0.25 + 0.35*clamp(float64(bk.u), 0, 1)
		for k := 0; k < lanes; k++ {
			for _, side := range [2]float64{-1, 1} {
				lc := side * (float64(k) + 0.5) * hw / float64(lanes) * 0.9
				if math.Abs(a-lc) > 1.0 {
					continue
				}
				v := (9 + 5*float64(k)) * side * dir
				pos := along - v*gc.t
				const slot = 13.0
				c := math.Floor(pos / slot)
				ch := hash3(line, int(c), k*2+int(side+1)+101)
				if hashf(ch) > dens {
					continue
				}
				f := pos - c*slot
				if f < 4 || f > 8.5 {
					continue
				}
				// f increases towards the rear when moving in +along direction
				front := f < 4.6
				rear := f > 7.9
				if v < 0 {
					front, rear = rear, front
				}
				cc := carCols[(ch>>8)%uint32(len(carCols))]
				w := smoothstep(4, 1, fpm)
				s.alb = s.alb.Lerp(cc, w)
				if night > 0.2 && w > 0 {
					if front {
						s.emit = RGB(1, 0.95, 0.85).Mul(1.6 * night * w)
					} else if rear {
						s.emit = RGB(1, 0.06, 0.03).Mul(1.1 * night * w)
					}
				}
			}
		}
		if night > 0.2 && fpm > 1 && bk.kind >= luSuburb {
			// unresolved traffic: a faint flow of head and tail lights
			s.emit = s.emit.Add(RGB(1, 0.7, 0.5).Mul(0.06 * night * dens * smoothstep(1, 4, fpm) * smoothstep(0.6, 0.1, math.Abs(a)/hw)))
		}
	}
	return s
}

// fields: farmland patchwork with hedgerows.
func (gc *groundCtx) fields(X, Y, fpm float64, base Col) gSurf {
	var s gSurf
	bx, by := math.Floor(X/2400), math.Floor(Y/2400)
	a := (hashf(hash3(int(bx), int(by), 7)) - 0.5) * 0.9
	ca, sa := math.Cos(a), math.Sin(a)
	fx := X*ca - Y*sa
	fy := X*sa + Y*ca
	fw, fh := 160+120*hashf(hash3(int(bx), int(by), 8)), 220+140*hashf(hash3(int(bx), int(by), 9))
	cx, cy := math.Floor(fx/fw), math.Floor(fy/fh)
	h := hash3(int(cx), int(cy), 3)
	fv := hashf(h)
	var c Col
	switch {
	case fv < 0.35:
		c = RGB(0.09, 0.15, 0.05) // pasture
	case fv < 0.55:
		c = RGB(0.2, 0.2, 0.08) // ripening crop
	case fv < 0.7:
		c = RGB(0.3, 0.26, 0.14) // stubble
	case fv < 0.82:
		c = RGB(0.16, 0.11, 0.07) // ploughed
	default:
		c = RGB(0.12, 0.17, 0.06)
	}
	// blend with the satellite colour so regions keep their real hue
	c = c.Lerp(base.Mul(1.1), 0.35)
	if fpm < 6 {
		// furrows
		dir := float64(h>>9&1)*fx + float64(1-h>>9&1)*fy
		c = c.Mul(1 + 0.12*math.Sin(dir*2.2)*smoothstep(6, 1, fpm))
	}
	// hedgerows and field tracks
	ex := min(fx-cx*fw, (cx+1)*fw-fx)
	ey := min(fy-cy*fh, (cy+1)*fh-fy)
	hedge := smoothstep(4, 1.5, min(ex, ey)) * smoothstep(80, 15, fpm)
	if hashf(h>>13) < 0.75 {
		c = c.Lerp(RGB(0.03, 0.07, 0.025), hedge)
	}
	s.alb = c.Mul(1 + 0.15*Noise3(X*0.01, Y*0.01, 3))
	return s
}

// ---------------------------------------------------------------------------
// shading of near hits

func (r *Renderer) shadeNear(gc *groundCtx, d Vec3, h *gHit) Col {
	t := h.t
	fpm := t * r.pixAng
	pW := d.Mul(t / 1000)
	nX := gc.E.Mul(gc.cr * gc.sx).Sub(gc.N.Mul(gc.sr)).Norm()
	nY := gc.E.Mul(gc.sr * gc.sx).Add(gc.N.Mul(gc.cr)).Norm()
	var n Vec3
	var alb Col
	var emit Col
	spec := 0.0
	night := gc.night
	ao := 1.0
	pool := 0.0
	glass := false
	wat := false
	switch h.kind {
	case 1:
		alb, emit, spec, n, glass, ao = gc.shadeBuilding(h, d, fpm, night, nX, nY)
	case 4:
		alb, emit, spec, n, glass, ao = gc.osm.shade(gc, h, d, fpm, night)
	case 2:
		cn := V(h.X-h.cx, h.Y-h.cy, h.H-h.cz).Mul(1 / h.rr)
		bump := V(Noise3(h.X*0.9, h.Y*0.9, h.H*0.9), Noise3(h.X*0.9+5, h.Y*0.9, h.H*0.9), Noise3(h.X*0.9, h.Y*0.9+7, h.H*0.9)).Mul(0.45)
		cn = cn.Add(bump).Norm()
		n = nX.Mul(cn.X).Add(nY.Mul(cn.Y)).Add(gc.U.Mul(cn.Z)).Norm()
		v := hashf(h.seed >> 3)
		alb = RGB(0.035+0.03*v, 0.07+0.04*v, 0.025).Mul(1 + 0.4*Noise3(h.X*1.7, h.Y*1.7, h.H*1.7))
		ao = 0.6 + 0.4*clamp(cn.Z+0.5, 0, 1)
	case 3:
		n = gc.U
		slope, mot := 0.0, 0.0
		if gc.tg != nil {
			n, _, slope, mot = gc.terrNormal(pW, max(fpm, 0.5))
		}
		bk := h.blk
		if bk == nil {
			var tmp gBlk
			bk = &tmp
		}
		base := RGB(0.12, 0.13, 0.08)
		s := gc.surf(h.X, h.Y, fpm, night, bk, h.bi, h.bj, base)
		alb, spec, emit, pool = s.alb, s.spec, s.emit, s.pool
		if h.base > 30 && !s.water {
			alb = terrainMaterial(alb, h.base, slope, gc.camLat, mot)
		}
		_ = pool
		wat = s.water
	}
	// sunlight with shadows
	L := gc.L
	ndl := n.Dot(L)
	sun := Col{}
	if ndl > 0 && gc.sunC.Lum() > 0 {
		vis := 1.0
		if h.kind != 2 || true {
			vis = 1 - gc.sunOcclusion(h.X, h.Y, max(h.H, 0)+h.base+0.3*n.Dot(gc.U))
		}
		if vis > 0 {
			vis *= gc.terrShadow(pW.Add(n.Mul(0.0005)), fpm)
		}
		if vis > 0 && gc.player.On {
			vis *= gc.shipShadow(pW.Add(n.Mul(0.0003)))
		}
		sun = gc.sunC.Mul(ndl * vis * gc.cloudSh)
	}
	up := n.Dot(gc.U)
	sky := gc.skyC.Mul((0.55 + 0.45*up) * ao)
	// light bounced off the ground onto walls and tree undersides
	sky = sky.Add(gc.sunC.Mul(0.07 * (1 - up) * gc.cloudSh * ao))
	col := alb.MulC(sun.Add(sky))
	// faint moonlight / airglow so the night is not pitch black
	col = col.Add(alb.Mul(0.006 * night * min(gc.exposure, 4)))
	// specular: windows and water reflect the sky and the sun
	if spec > 0 {
		v := d.Neg()
		refl := n.Mul(2 * n.Dot(v)).Sub(v)
		fres := 0.04 + 0.96*math.Pow(1-max(0, n.Dot(v)), 5)
		ru := refl.Dot(gc.U)
		skyRef := gc.skyC.Mul(2.2 * smoothstep(-0.1, 0.4, ru))
		if glass {
			// curtain walls mirror the bright sky near the horizon and the city below
			skyRef = gc.skyC.Mul(1.7 * (0.45 + 0.55*smoothstep(-0.3, 0.2, ru)))
		}
		if wat {
			// water: little diffuse sheen, mostly Fresnel
			col = col.Add(skyRef.Mul(spec * (0.05 + fres*0.8)))
		} else {
			col = col.Add(skyRef.Mul(spec * (0.25 + fres)))
		}
		hs := math.Pow(max(0, refl.Dot(L)), 300)
		col = col.Add(gc.sunC.Mul(spec * hs * 3 * gc.cloudSh))
	}
	// landing lamp
	if gc.lampK > 0 {
		lv := pW.Sub(gc.lampPos).Mul(1000)
		dist := lv.Len()
		if dist > 0.5 {
			ld := lv.Mul(1 / dist)
			cone := smoothstep(0.8, 0.93, ld.Dot(gc.lampDir))
			k := cone * max(0, -n.Dot(ld)) * gc.lampK * 3500 / (dist*dist + 400)
			col = col.Add(alb.MulC(RGB(1, 0.96, 0.88)).Mul(k * min(gc.exposure, 6) * 0.25))
		}
	}
	col = col.Add(emit.Mul(math.Sqrt(clamp(gc.exposure, 0.5, 4))))
	// fade into the block averages towards the end of the 3D range
	if fb := smoothstep(7, 15, fpm); fb > 0 && h.blk != nil {
		s := gc.surfLOD(h.X, h.Y, fpm, night, h.blk, h.bi, h.bj, RGB(0.12, 0.13, 0.08), true)
		k := 1.0
		if h.blk.kind >= luSuburb && h.blk.kind <= luDense {
			k = 0.8 // walls and shadows between the roofs
		}
		lu := max(0, gc.lH)
		c2 := s.alb.MulC(gc.sunC.Mul(lu * gc.cloudSh * k).Add(gc.skyC)).Add(s.emit.Mul(math.Sqrt(clamp(gc.exposure, 0.5, 4))))
		c2 = c2.Add(s.alb.Mul(0.006 * night * min(gc.exposure, 4)))
		col = col.Lerp(c2, fb)
	}
	return col
}

// earthDetail refines the planet-scale Earth surface sample below ~3 km/pixel.
// fpm is the pixel footprint in metres; returns the weight of the detail.
func (gc *groundCtx) earthDetail(nL Vec3, lat, lon, fpm, land, texDens, sunDot float64, base Col) (gSurf, float64) {
	w := smoothstep(2500, 700, fpm) * smoothstep(0.15, 0.6, land)
	if w <= 0 {
		return gSurf{}, 0
	}
	// the surface sample's latitude is taken on the flattened sphere; the
	// 3D ground uses the geocentric direction (as the camera does)
	if f := gc.b.Flat; f > 0 {
		k := 1 / (1 - f)
		lat = math.Atan(math.Tan(lat*deg)/(k*k)) / deg
	}
	rot := gc.zoneRot(lat, lon)
	X, Y := gc.xy(lat, lon, regionRef(lat), rot)
	i, j := int(math.Floor(X/gB)), int(math.Floor(Y/gB))
	var bk *gBlk
	if gc.on3D && rot == gc.rot && regionRef(lat) == gc.ref {
		bk = gc.block(i, j)
	}
	var tmp gBlk
	if bk == nil {
		u := gc.urban(lat, lon, X, Y, texDens)
		tmp = makeBlock(i, j, u, (float64(i)+0.5)*gB, (float64(j)+0.5)*gB, false)
		tmp.river = true
		if rl := reliefAt(lat, lon); rl > 260 {
			tmp.river, tmp.dry, tmp.alp = false, true, rl > 500
		}
		bk = &tmp
	}
	night := smoothstep(0.08, -0.12, sunDot)
	if c := gc.osm; c != nil {
		if x, y := c.en(lat, lon); c.coversAny(x, y) {
			so := c.surfAny(x, y, fpm, night, gc.t)
			if f := c.edgeFade(x, y); f < 1 {
				return blendSurf(gc.surf(X, Y, fpm, night, bk, i, j, base), so, f), w
			}
			return so, w
		}
	}
	s := gc.surf(X, Y, fpm, night, bk, i, j, base)
	return s, w
}

// water overlays rivers; bridges keep the street surface.
func (gc *groundCtx) water(X, Y float64, bk *gBlk, s *gSurf, street bool) {
	if !(bk.river || bk.kind == luRural || bk.kind == luForest) || street || bk.dry {
		return
	}
	if rv := riverVal(X, Y); rv < 0.002 {
		w := smoothstep(0.002, -0.001, rv)
		s.alb = s.alb.Lerp(RGB(0.02, 0.035, 0.04), w)
		s.spec = max(s.spec, w)
		s.water = w > 0.5
		s.pool *= 1 - w
		s.emit = s.emit.Mul(1 - w)
	}
}

// blockAvg is how a block looks from far above (roofs, yards, trees mixed).
func blockAvg(bk *gBlk) Col {
	var c Col
	switch bk.kind {
	case luDense:
		c = RGB(0.2, 0.185, 0.175)
	case luMid:
		c = RGB(0.18, 0.17, 0.15).Lerp(RGB(0.06, 0.1, 0.04), 0.2)
	case luSuburb:
		c = RGB(0.2, 0.16, 0.13).Lerp(RGB(0.05, 0.09, 0.03), 0.55)
	case luIndustrial:
		c = RGB(0.33, 0.33, 0.32)
	case luPark:
		c = RGB(0.05, 0.1, 0.035)
	default:
		c = RGB(0.1, 0.12, 0.06)
	}
	return c.Mul(0.9 + 0.2*hashf(bk.seed>>19))
}

// blendSurf mixes surface a towards b by f.
func blendSurf(a, b gSurf, f float64) gSurf {
	a.alb = a.alb.Lerp(b.alb, f)
	a.emit = a.emit.Lerp(b.emit, f)
	a.spec = mix(a.spec, b.spec, f)
	a.pool = mix(a.pool, b.pool, f)
	a.water = f > 0.5 && b.water || f <= 0.5 && a.water
	return a
}
