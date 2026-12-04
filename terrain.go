package main

// Terrain: Earth's land has real relief. The shape comes from NOAA's ETOPO1
// global relief model (public domain), resampled to 4 arc-minutes (~7 km);
// below that scale an eroded ridged fractal adds peaks, ridges and valleys
// whose strength follows the local relief of the real terrain (rugged in the
// Alps and Himalaya, gentle hills on the plains, smooth ice sheets). Cities
// are kept flat so their streets and buildings sit on level ground.
//
// The heights are cached around the camera in nested square grids (a
// clipmap): level L has 4·2^L m spacing and 257×257 samples. Grids live on a
// gnomonic projection anchored near the camera and are rebuilt on background
// goroutines as the camera moves, so rendering only reads finished grids.
// Rays are marched through the height field below ~200 km; from higher up the
// relief is shaded from the elevation model's slopes.

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"math"
	"sync"
	"sync/atomic"
)

//go:embed assets/earth_elev.png
var earthElevPNG []byte

var (
	elevPix  []uint8
	elevW    int
	elevH    int
	elevLUT  [256]float32
	relief   []uint8 // local relief (max-min over ~15 km), 16 m per step
	reliefW  int
	reliefH  int
	elevOnce sync.Once
)

const elevMax = 9000.0 // metres at code 255 (codes are sqrt-encoded)

// earthK2 maps geocentric latitudes to the flattened sphere the terrain and
// textures are keyed on: tan(key lat) = earthK2 · tan(geocentric lat).
var earthK2 = 1 / ((1 - 1/298.257) * (1 - 1/298.257))

// osmBase is the ground height a mapped city is built on (m).
func osmBase(lat, lon float64) float64 {
	terrainFlats()
	n := latLonVec(math.Atan(math.Tan(lat*deg)*earthK2)/deg, lon)
	best, bd := 0.0, -2.0
	for _, f := range tFlats {
		if f.base >= 0 {
			if c := n.Dot(f.n); c > bd {
				best, bd = f.base, c
			}
		}
	}
	return best
}

func loadElevation() {
	elevOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(earthElevPNG))
		if err != nil {
			return
		}
		b := img.Bounds()
		elevW, elevH = b.Dx(), b.Dy()
		elevPix = make([]uint8, elevW*elevH)
		if g, ok := img.(*image.Gray); ok {
			for y := 0; y < elevH; y++ {
				copy(elevPix[y*elevW:(y+1)*elevW], g.Pix[y*g.Stride:y*g.Stride+elevW])
			}
		} else {
			for y := 0; y < elevH; y++ {
				for x := 0; x < elevW; x++ {
					r, _, _, _ := img.At(x+b.Min.X, y+b.Min.Y).RGBA()
					elevPix[y*elevW+x] = uint8(r >> 8)
				}
			}
		}
		for i := range elevLUT {
			v := float64(i) / 255
			elevLUT[i] = float32(v * v * elevMax)
		}
		// relief map at half resolution: max - min over a 4×4 window
		reliefW, reliefH = elevW/2, elevH/2
		relief = make([]uint8, reliefW*reliefH)
		var wg sync.WaitGroup
		n := numWorkers()
		for k := 0; k < n; k++ {
			wg.Add(1)
			go func(k int) {
				defer wg.Done()
				for y := k; y < reliefH; y += n {
					for x := 0; x < reliefW; x++ {
						lo, hi := uint8(255), uint8(0)
						for j := -1; j <= 2; j++ {
							yy := clampI(y*2+j, 0, elevH-1)
							for i := -1; i <= 2; i++ {
								xx := (x*2 + i + elevW) % elevW
								v := elevPix[yy*elevW+xx]
								lo, hi = min(lo, v), max(hi, v)
							}
						}
						d := float64(elevLUT[hi]-elevLUT[lo]) / 16
						relief[y*reliefW+x] = uint8(min(d, 255))
					}
				}
			}(k)
		}
		wg.Wait()
	})
}

// demAt returns the elevation model at a latitude/longitude (degrees), in
// metres above sea level (0 over the sea), with a smooth cubic B-spline.
func demAt(lat, lon float64) float64 {
	if elevPix == nil {
		return 0
	}
	x := (lon+180)/360*float64(elevW) - 0.5
	y := (90-lat)/180*float64(elevH) - 0.5
	x0, y0 := math.Floor(x), math.Floor(y)
	tx, ty := x-x0, y-y0
	var wx, wy [4]float64
	bspline(tx, &wx)
	bspline(ty, &wy)
	ix, iy := int(x0)-1, int(y0)-1
	s := 0.0
	for j := 0; j < 4; j++ {
		yy := iy + j
		if yy < 0 {
			yy = 0
		} else if yy >= elevH {
			yy = elevH - 1
		}
		row := elevPix[yy*elevW:]
		r := 0.0
		for i := 0; i < 4; i++ {
			xx := ix + i
			if xx < 0 {
				xx += elevW
			} else if xx >= elevW {
				xx -= elevW
			}
			r += float64(elevLUT[row[xx]]) * wx[i]
		}
		s += r * wy[j]
	}
	return s
}

func bspline(t float64, w *[4]float64) {
	t2, t3 := t*t, t*t*t
	w[0] = (1 - 3*t + 3*t2 - t3) / 6
	w[1] = (4 - 6*t2 + 3*t3) / 6
	w[2] = (1 + 3*t + 3*t2 - 3*t3) / 6
	w[3] = t3 / 6
}

// reliefAt is the local relief (m) around a place, bilinear.
func reliefAt(lat, lon float64) float64 {
	if relief == nil {
		return 0
	}
	x := (lon+180)/360*float64(reliefW) - 0.5
	y := (90-lat)/180*float64(reliefH) - 0.5
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	ix, iy := int(x0), int(y0)
	get := func(i, j int) float64 {
		i %= reliefW
		if i < 0 {
			i += reliefW
		}
		j = clampI(j, 0, reliefH-1)
		return float64(relief[j*reliefW+i]) * 16
	}
	return mix(mix(get(ix, iy), get(ix+1, iy), fx), mix(get(ix, iy+1), get(ix+1, iy+1), fx), fy)
}

// ---------------------------------------------------------------------------
// The height function

// flat areas: cities (procedural and mapped) keep level ground.
type tFlat struct {
	n    Vec3    // centre (unit, body-local key direction)
	r    float64 // kernel radius (radians)
	base float64 // mapped cities: fixed ground height (m); -1 otherwise
	r0   float64 // mapped cities: fully flat inside r0, blend to r1 (radians)
	r1   float64
}

var (
	tFlatOnce sync.Once
	tFlats    []tFlat
	tFlatGrid [36][72][]int16 // 5° buckets
)

func terrainFlats() {
	tFlatOnce.Do(func() {
		// city coordinates are geocentric (as the 3D ground places them);
		// terrain keys live on the flattened sphere like the textures
		key := func(lat, lon float64) Vec3 {
			return latLonVec(math.Atan(math.Tan(lat*deg)*earthK2)/deg, lon)
		}
		for _, c := range Cities {
			r := (5*math.Sqrt(c.Pop) + 3) / (gEarthR / 1000)
			tFlats = append(tFlats, tFlat{n: key(c.Lat, c.Lon), r: r, base: -1})
		}
		for _, e := range osmCities() {
			h := max(e.half, 10000)
			n := key(e.lat, e.lon)
			la, lo := latLonOf(n)
			base := demAt(la, lo)
			tFlats = append(tFlats, tFlat{n: n, base: base, r0: h * 1.05 / gEarthR, r1: h * 1.5 / gEarthR, r: h / gEarthR})
		}
		for i, f := range tFlats {
			lat, lon := latLonOf(f.n)
			reach := max(f.r*4, f.r1) / deg
			for la := lat - reach; la <= lat+reach+5; la += 5 {
				for lo := lon - reach/max(math.Cos(lat*deg), 0.1); lo <= lon+reach/max(math.Cos(lat*deg), 0.1)+5; lo += 5 {
					by := clampI(int((90-la)/5), 0, 35)
					bx := ((int(math.Floor((lo+180)/5)) % 72) + 72) % 72
					cell := &tFlatGrid[by][bx]
					dup := false
					for _, k := range *cell {
						if int(k) == i {
							dup = true
						}
					}
					if !dup {
						*cell = append(*cell, int16(i))
					}
				}
			}
		}
	})
}

// flatAt returns how flat the ground must be (0..1), the urban density
// (0..1.2) and, for mapped cities, the ground height to hold (base, weight).
func flatAt(n Vec3, lat, lon float64) (flat, urb, base, bw float64) {
	by := clampI(int((90-lat)/5), 0, 35)
	bx := ((int(math.Floor((lon+180)/5)) % 72) + 72) % 72
	for _, k := range tFlatGrid[by][bx] {
		f := &tFlats[k]
		c := n.Dot(f.n)
		if c < 0.99 {
			continue
		}
		d := math.Sqrt(max(0, 2*(1-c))) // chord ≈ angle
		if f.base >= 0 {
			if d < f.r1 {
				w := smoothstep(f.r1, f.r0, d)
				if w > bw {
					base, bw = f.base, w
				}
				flat = max(flat, w)
			}
			continue
		}
		q := d / f.r
		if q > 4 {
			continue
		}
		u := 1.18 * math.Exp(-math.Pow(q*q, 0.7))
		urb = max(urb, u)
	}
	flat = max(flat, smoothstep(0.32, 0.8, urb))
	return
}

// terrainHeight is the ground height (m above sea level) in the direction of
// key (body-local, need not be unit length). Detail finer than about 2·s
// metres is left out.
func terrainHeight(key Vec3, s float64) float64 {
	n := key.Norm()
	lat, lon := latLonOf(n)
	h0 := demAt(lat, lon)
	u, v := latLonUV(lat, lon)
	land := earthLand.Sample(u, v)
	if land < 0.02 && h0 < 2 {
		return 0
	}
	flat, urb, base, bw := flatAt(n, lat, lon)
	if bw > 0 {
		h0 = mix(h0, base, bw)
	}
	lf := smoothstep(0.05, 0.55, land)
	rel := reliefAt(lat, lon)
	rug := smoothstep(60, 1800, rel)
	keep := (1 - flat) * (1 - 0.6*smoothstep(0.1, 0.35, urb)) * lf
	if keep <= 0.001 {
		return max(h0, 0)
	}
	p := n.Mul(gEarthR / 7000) // base wavelength ~7 km
	oct := clamp(math.Log2(7000/(2.2*max(s, 0.5)))+1, 1, 13)
	// domain warp bends ridges and valleys into natural shapes
	w := Vec3{Noise3(p.X*0.35+3.1, p.Y*0.35, p.Z*0.35), Noise3(p.X*0.35, p.Y*0.35+7.7, p.Z*0.35), Noise3(p.X*0.35, p.Y*0.35, p.Z*0.35+1.3)}
	q := p.Add(w.Mul(0.9))
	d := 0.0
	if rug > 0.01 {
		// mountains: ridged multifractal, valleys smoothed, crests sharp
		amp := mix(100, 950, rug) * smoothstep(-200, 900, h0+400*rug)
		rm := ridgedMF(q, oct)
		d += amp * (rm*rm*0.8 - 0.3) * rug
	}
	// hills everywhere on land, stronger where the land is higher
	hills := FBM(q.Mul(1.7).Add(V(9.1, 4.2, 1.7)), max(oct-1, 1), 2.05, 0.42)
	d += hills * mix(9, 160, smoothstep(0, 1, rug*0.7+smoothstep(200, 1500, h0)*0.3)) * (1 - 0.7*rug)
	h := h0 + d*keep
	if h < 0 {
		h = 0
	}
	return h
}

// ridgedMF is a ridged multifractal: each octave is weighted by the one
// before it, so detail gathers on the ridges and valleys stay smooth.
func ridgedMF(p Vec3, octaves float64) float64 {
	sum, amp, wgt, norm := 0.0, 1.0, 1.0, 0.0
	n := int(math.Ceil(octaves))
	for i := 0; i < n; i++ {
		f := 1.0
		if i == n-1 {
			f = octaves - float64(i)
			if f <= 0 {
				f = 1
			}
		}
		s := 1 - math.Abs(Noise3(p.X, p.Y, p.Z))
		s *= s
		s *= wgt
		wgt = clamp(s*1.6, 0, 1)
		sum += s * amp * f
		norm += amp * f
		amp *= 0.4
		p = Vec3{p.X*2.03 + 5.1, p.Y*2.03 - 1.3, p.Z*2.03 + 7.7}
	}
	return sum / max(norm, 1e-9) * 1.6
}

// ---------------------------------------------------------------------------
// Clipmap cache

const (
	tN      = 257 // samples per side
	tLevels = 13
	tS0     = 4.0 // finest spacing (m)
)

type tLevel struct {
	s, is  float64 // spacing (m) and its inverse
	cx, cy float64 // centre (gnomonic metres)
	x0, y0 float64 // position of sample (0, 0)
	h      []float32
	hmax   float32
}

// tGen is an immutable snapshot of the cache: an anchor frame and levels.
type tGen struct {
	U, E, N    Vec3 // body-local anchor frame (U is the anchor direction)
	R0         float64
	lv         [tLevels]*tLevel
	hmax       float64 // highest sample of any level (m)
	key        uint64
	anchorDist float64
}

type tCache struct {
	cur     atomic.Pointer[tGen]
	want    atomic.Pointer[tWant]
	poke    chan struct{}
	started bool
	mu      sync.Mutex
}

type tWant struct {
	key  Vec3    // camera key direction (body-local, unit)
	minS float64 // finest useful spacing
}

var earthTerrain = &tCache{poke: make(chan struct{}, 1)}

// terrainSync builds the terrain before each frame instead of in the
// background (screenshots).
var terrainSync bool

// update tells the builder where the camera is; it never blocks.
func (tc *tCache) update(key Vec3, minS float64) {
	tc.mu.Lock()
	if !tc.started {
		tc.started = true
		go tc.builder()
	}
	tc.mu.Unlock()
	tc.want.Store(&tWant{key.Norm(), minS})
	select {
	case tc.poke <- struct{}{}:
	default:
	}
}

func (tc *tCache) builder() {
	loadElevation()
	terrainFlats()
	for range tc.poke {
		for {
			w := tc.want.Load()
			if w == nil || !tc.step(w) {
				break
			}
		}
	}
}

// project maps a key direction to gnomonic coordinates of the generation.
func (g *tGen) project(k Vec3) (float64, float64, bool) {
	u := k.Dot(g.U)
	if u < 0.2 {
		return 0, 0, false
	}
	iu := g.R0 / u
	return k.Dot(g.E) * iu, k.Dot(g.N) * iu, true
}

func (g *tGen) unproject(x, y float64) Vec3 {
	return g.U.Mul(g.R0).Add(g.E.Mul(x)).Add(g.N.Mul(y))
}

var tStepMu sync.Mutex

// settle builds everything the camera needs now (screenshots).
func (tc *tCache) settle(key Vec3, minS float64) {
	loadElevation()
	terrainFlats()
	w := &tWant{key.Norm(), minS}
	tc.want.Store(w)
	for tc.step(w) {
	}
}

// step builds the most urgent missing or stale level; false when all is done.
func (tc *tCache) step(w *tWant) bool {
	tStepMu.Lock()
	defer tStepMu.Unlock()
	g := tc.cur.Load()
	if g == nil || w.key.Dot(g.U) < math.Cos(600/(gEarthR/1000)) {
		// new anchor
		ng := &tGen{U: w.key, R0: gEarthR}
		up := V(0, 0, 1)
		if math.Abs(w.key.Z) > 0.95 {
			up = V(1, 0, 0)
		}
		ng.E = up.Cross(ng.U).Norm()
		ng.N = ng.U.Cross(ng.E)
		g = ng
		// publish only once the coarse levels exist
		for L := tLevels - 1; L >= tLevels-4; L-- {
			cx, cy, _ := g.project(w.key)
			g.lv[L] = buildLevel(g, L, cx, cy)
		}
		g.refreshMax()
		tc.cur.Store(g)
		return true
	}
	cx, cy, _ := g.project(w.key)
	// coarse to fine: the first level that is missing or off-centre
	for L := tLevels - 1; L >= 0; L-- {
		s := tS0 * math.Ldexp(1, L)
		if s < w.minS*0.5 && L < tLevels-1 {
			break
		}
		lv := g.lv[L]
		if lv != nil && math.Abs(cx-lv.cx) < 48*s && math.Abs(cy-lv.cy) < 48*s {
			continue
		}
		nl := buildLevel(g, L, cx, cy)
		ng := *g
		ng.lv[L] = nl
		ng.refreshMax()
		tc.cur.Store(&ng)
		return true
	}
	return false
}

func (g *tGen) refreshMax() {
	g.hmax = 0
	for _, l := range g.lv {
		if l != nil {
			g.hmax = max(g.hmax, float64(l.hmax))
		}
	}
}

func buildLevel(g *tGen, L int, cx, cy float64) *tLevel {
	s := tS0 * math.Ldexp(1, L)
	snap := 32 * s
	cx, cy = math.Round(cx/snap)*snap, math.Round(cy/snap)*snap
	l := &tLevel{s: s, is: 1 / s, cx: cx, cy: cy, x0: cx - s*(tN-1)/2, y0: cy - s*(tN-1)/2, h: make([]float32, tN*tN)}
	var wg sync.WaitGroup
	nw := max(1, numWorkers()-1)
	var hm [32]float32
	for k := 0; k < nw; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			for j := k; j < tN; j += nw {
				y := l.y0 + float64(j)*s
				for i := 0; i < tN; i++ {
					x := l.x0 + float64(i)*s
					h := float32(terrainHeight(g.unproject(x, y), s))
					l.h[j*tN+i] = h
					if h > hm[k] {
						hm[k] = h
					}
				}
			}
		}(k)
	}
	wg.Wait()
	for _, v := range hm {
		l.hmax = max(l.hmax, v)
	}
	return l
}

// at samples level l bilinearly; ok is false outside it.
func (l *tLevel) at(x, y float64) (float64, bool) {
	fx := (x - l.x0) * l.is
	fy := (y - l.y0) * l.is
	if fx < 0 || fy < 0 || fx >= tN-1 || fy >= tN-1 {
		return 0, false
	}
	ix, iy := int(fx), int(fy)
	tx, ty := float32(fx-float64(ix)), float32(fy-float64(iy))
	o := iy*tN + ix
	h := l.h
	a := h[o] + (h[o+1]-h[o])*tx
	b := h[o+tN] + (h[o+tN+1]-h[o+tN])*tx
	return float64(a + (b-a)*ty), true
}

// level picks the finest level with spacing near fp that holds (x, y).
func (g *tGen) level(x, y, fp float64) *tLevel {
	L := 0
	if fp >= 2*tS0 {
		// floor(log2(fp/tS0)) from the float's exponent
		L = int(math.Float64bits(fp*(1/tS0))>>52&0x7ff) - 1023
	}
	for ; L < tLevels; L++ {
		l := g.lv[L]
		if l == nil {
			continue
		}
		fx := (x - l.x0) * l.is
		fy := (y - l.y0) * l.is
		if fx >= 1 && fy >= 1 && fx < tN-2 && fy < tN-2 {
			return l
		}
	}
	return nil
}

// height at gnomonic (x, y) with footprint fp (m); falls back to the
// elevation model outside the cache.
func (g *tGen) height(x, y, fp float64) float64 {
	if l := g.level(x, y, fp); l != nil {
		h, _ := l.at(x, y)
		return h
	}
	n := g.unproject(x, y).Norm()
	lat, lon := latLonOf(n)
	return demAt(lat, lon)
}

// grad returns the height and its gradient (m/m) at (x, y), with normals
// interpolated between grid nodes so shading has no facets.
func (g *tGen) grad(x, y, fp float64) (h, gx, gy float64) {
	l := g.level(x, y, fp)
	if l == nil {
		e := max(fp, 500)
		h = g.height(x, y, fp)
		gx = (g.height(x+e, y, fp) - g.height(x-e, y, fp)) / (2 * e)
		gy = (g.height(x, y+e, fp) - g.height(x, y-e, fp)) / (2 * e)
		return
	}
	fx := (x - l.x0) / l.s
	fy := (y - l.y0) / l.s
	ix, iy := int(fx), int(fy)
	tx, ty := fx-float64(ix), fy-float64(iy)
	hv := l.h
	node := func(i, j int) (float64, float64) {
		i = clampI(i, 1, tN-2)
		j = clampI(j, 1, tN-2)
		o := j*tN + i
		return float64(hv[o+1]-hv[o-1]) / (2 * l.s), float64(hv[o+tN]-hv[o-tN]) / (2 * l.s)
	}
	ax, ay := node(ix, iy)
	bx, by := node(ix+1, iy)
	cx, cy := node(ix, iy+1)
	dx, dy := node(ix+1, iy+1)
	gx = mix(mix(ax, bx, tx), mix(cx, dx, tx), ty)
	gy = mix(mix(ay, by, tx), mix(cy, dy, tx), ty)
	h, _ = l.at(x, y)
	return
}

// normal converts a gnomonic gradient at key direction n (unit) into a
// body-local surface normal and the slope (rise over run).
func (g *tGen) normal(n Vec3, gx, gy float64) (Vec3, float64) {
	u := n.Dot(g.U)
	ex, nx := n.Dot(g.E), n.Dot(g.N)
	iu2 := 1 / (u * u)
	// ∇x and ∇y along the sphere (per metre of arc), projected to the tangent plane
	dxv := g.E.Mul(u).Sub(g.U.Mul(ex)).Mul(iu2)
	dyv := g.N.Mul(u).Sub(g.U.Mul(nx)).Mul(iu2)
	dxv = dxv.Sub(n.Mul(dxv.Dot(n)))
	dyv = dyv.Sub(n.Mul(dyv.Dot(n)))
	gv := dxv.Mul(gx).Add(dyv.Mul(gy))
	return n.Sub(gv).Norm(), gv.Len()
}

// ---------------------------------------------------------------------------
// Ray marching (scaled body space, km)

// tRay holds the per-ray constants of a march.
type tRay struct {
	g              *tGen
	o, d           Vec3
	oo, od, dd     float64
	aE, bE, aN, bN float64
	aU, bU         float64
	R              float64 // planet radius (km)
	k              float64 // flattening scale (scaled z -> key z)
	pix            float64 // pixel angle
}

func (g *tGen) ray(o, d Vec3, R, k, pix float64) tRay {
	Ek := Vec3{g.E.X, g.E.Y, g.E.Z * k}
	Nk := Vec3{g.N.X, g.N.Y, g.N.Z * k}
	Uk := Vec3{g.U.X, g.U.Y, g.U.Z * k}
	return tRay{g: g, o: o, d: d, oo: o.Dot(o), od: o.Dot(d), dd: d.Dot(d),
		aE: o.Dot(Ek), bE: d.Dot(Ek), aN: o.Dot(Nk), bN: d.Dot(Nk), aU: o.Dot(Uk), bU: d.Dot(Uk), R: R, k: k, pix: pix}
}

// sample returns the ray's altitude (m) and the terrain height (m) at t (km).
func (r *tRay) sample(t, fp float64) (alt, h float64, ok bool) {
	pl := math.Sqrt(r.oo + 2*r.od*t + r.dd*t*t)
	alt = (pl - r.R) * 1000
	u := r.aU + r.bU*t
	if u <= 0 {
		return alt, 0, false
	}
	iu := r.g.R0 / u
	x := (r.aE + r.bE*t) * iu
	y := (r.aN + r.bN*t) * iu
	return alt, r.g.height(x, y, fp), true
}

// pos returns the ray's altitude (m) and gnomonic position at t (km).
func (r *tRay) pos(t float64) (alt, x, y float64, ok bool) {
	pl := math.Sqrt(r.oo + 2*r.od*t + r.dd*t*t)
	alt = (pl - r.R) * 1000
	u := r.aU + r.bU*t
	if u <= 0 {
		return alt, 0, 0, false
	}
	iu := r.g.R0 / u
	return alt, (r.aE + r.bE*t) * iu, (r.aN + r.bN*t) * iu, true
}

// radial is the ray's climb rate (km of height per km) at t.
func (r *tRay) radial(t, alt float64) float64 {
	return (r.od + r.dd*t) / (alt/1000 + r.R)
}

// exit is how far (km) the ray goes from t before leaving level l's square.
func (r *tRay) exit(l *tLevel, t, x, y float64) float64 {
	u := r.aU + r.bU*t
	k := r.g.R0 / (u * u)
	dx := k * (r.bE*u - (r.aE+r.bE*t)*r.bU) // metres per km
	dy := k * (r.bN*u - (r.aN+r.bN*t)*r.bU)
	lo, hi := l.s, float64(tN-2)*l.s
	te := math.Inf(1)
	if dx > 1e-9 {
		te = (l.x0 + hi - x) / dx
	} else if dx < -1e-9 {
		te = (l.x0 + lo - x) / dx
	}
	if dy > 1e-9 {
		te = min(te, (l.y0+hi-y)/dy)
	} else if dy < -1e-9 {
		te = min(te, (l.y0+lo-y)/dy)
	}
	return max(te*0.98, 0)
}

// march finds where the ray first meets the ground between t0 and t1 (km).
func (r *tRay) march(t0, t1 float64) (float64, bool) {
	hmax := r.g.hmax + 30
	// enter the shell of possible terrain
	Rt := r.R + hmax/1000
	b := r.od
	c := r.oo - Rt*Rt
	disc := b*b - r.dd*c
	if disc < 0 {
		return 0, false
	}
	sq := math.Sqrt(disc)
	te0, te1 := (-b-sq)/r.dd, (-b+sq)/r.dd
	t0 = max(t0, te0)
	t1 = min(t1, te1)
	if t1 <= t0 {
		return 0, false
	}
	t := max(t0, 1e-6)
	prev := t
	for i := 0; i < 220; i++ {
		fp := t * 1000 * r.pix
		alt, x, y, ok := r.pos(t)
		if !ok {
			return 0, false
		}
		var h float64
		if l := r.g.level(x, y, fp); l != nil {
			if lm := float64(l.hmax) + 10; alt > lm {
				// above everything in this level: skip to where the ray
				// leaves it (or comes down to its highest point)
				step := r.exit(l, t, x, y)
				if rad := r.radial(t, alt); rad < 0 {
					step = min(step, (alt-lm)/1000/-rad)
				}
				prev = t
				t += max(step, max(fp*0.6, 0.4)/1000)
				if t >= t1 {
					return 0, false
				}
				continue
			}
			h, _ = l.at(x, y)
		} else {
			h = r.g.height(x, y, fp)
		}
		gap := alt - h
		if gap <= 0 {
			if i == 0 {
				return t, true
			}
			// refine between the last point above and this one
			lo, hi := prev, t
			for k := 0; k < 7; k++ {
				m := (lo + hi) / 2
				a2, h2, _ := r.sample(m, m*1000*r.pix)
				if a2 > h2 {
					lo = m
				} else {
					hi = m
				}
			}
			return hi, true
		}
		// radial speed of the ray (km/km): negative while descending. Far
		// away the steps may be bolder (a missed sliver is sub-pixel there).
		pl := alt/1000 + r.R
		rad := (r.od + r.dd*t) / pl
		desc := 0.0
		if rad < 0 {
			desc = -rad
		}
		dt := gap / (desc + 0.9/(1+t*(1.0/30)))
		if m := fp * 0.6; dt < m {
			dt = m
		}
		if dt < 0.4 {
			dt = 0.4
		}
		prev = t
		t += dt / 1000
		if t >= t1 {
			return 0, false
		}
	}
	return 0, false
}

// shadow returns the fraction of sunlight (0..1) reaching a ground point p
// (scaled space, km) from sun direction l, with soft penumbrae.
func (g *tGen) shadow(p, l Vec3, R, k, fp float64) float64 {
	r := g.ray(p, l, R, k, 0)
	hmax := g.hmax + 30
	res := 1.0
	t := max(fp*1.5, 1.5) / 1000
	for i := 0; i < 36; i++ {
		alt, x, y, ok := r.pos(t)
		if !ok {
			return res
		}
		if alt > hmax {
			return res
		}
		l := g.level(x, y, max(fp, t*1000*0.02))
		if l == nil {
			return res
		}
		if lm := float64(l.hmax) + 10; alt > lm && r.radial(t, alt) >= 0 {
			t += r.exit(l, t, x, y) + 0.001
			continue
		}
		h, _ := l.at(x, y)
		gap := alt - h
		if gap < 0 {
			return 0
		}
		res = min(res, 9*gap/(t*1000))
		if res < 0.02 {
			return 0
		}
		if alt > hmax {
			return res
		}
		t += max(gap*0.6, t*1000*0.05+1) / 1000
		if t > 120 {
			return res
		}
	}
	return res
}

// ---------------------------------------------------------------------------
// Ground height for flight and landing

// terrainAt returns the ground height (km) under a world direction from the
// centre of body b (0 for bodies without terrain).
func (b *Body) terrainAt(dirWorld Vec3) float64 {
	if b.Surf != SEarth || elevPix == nil {
		return 0
	}
	l := b.WorldToLocal(dirWorld)
	k := 1 / (1 - b.Flat)
	key := Vec3{l.X, l.Y, l.Z * k * k}.Norm()
	if g := earthTerrain.cur.Load(); g != nil {
		if x, y, ok := g.project(key); ok {
			if lv := g.level(x, y, 0); lv != nil {
				h, _ := lv.at(x, y)
				return h / 1000
			}
		}
	}
	terrainFlats()
	return terrainHeight(key, 4) / 1000
}

// GroundRadius is the distance from the centre to the ground (km).
func (b *Body) GroundRadius(dirWorld Vec3) float64 {
	return b.SurfaceRadius(dirWorld) + b.terrainAt(dirWorld)
}

// ---------------------------------------------------------------------------
// Ground materials

// snowLine is the altitude (m) above which snow lies at a latitude.
func snowLine(lat float64) float64 {
	// highest in the dry subtropics, lower at the equator, falling towards the poles
	a := math.Abs(lat)
	if a < 22 {
		return 5800 - (22-a)*40
	}
	x := min((a-22)*2.2, 89)
	c := math.Cos(lat * deg)
	return max(5800*math.Pow(math.Cos(x*deg), 1.2), 4200*c*c)
}

// terrainMaterial adjusts a ground colour for altitude and slope: forest and
// fields give way to alpine meadow, bare rock on steep faces, and snow above
// the snow line. slope is |∇h|; n a noise value for ragged edges.
func terrainMaterial(base Col, h, slope, lat, n float64) Col {
	if h < 30 {
		return base
	}
	sl := snowLine(lat) + 260*n
	tree := sl - 1000
	c := base
	// above the tree line: meadow and scree
	if h > tree-300 {
		al := smoothstep(tree-300, tree+200, h)
		meadow := RGB(0.11, 0.115, 0.065).Lerp(RGB(0.15, 0.13, 0.1), smoothstep(tree, sl, h))
		c = c.Lerp(meadow, al*0.85)
	}
	// forest on the lower slopes
	if h < tree+100 && slope > 0.15 {
		f := smoothstep(0.15, 0.4, slope) * smoothstep(tree+100, tree-250, h) * smoothstep(-0.3, 0.2, n)
		c = c.Lerp(RGB(0.045, 0.07, 0.035), f*0.6)
	}
	// rock on steep faces (and on lesser slopes high up, where soil is thin)
	rs := smoothstep(0.7, 1.15, slope+0.35*smoothstep(tree, sl, h)+0.12*n)
	rock := RGB(0.24, 0.225, 0.205).Mul(0.85 + 0.3*n)
	c = c.Lerp(rock, rs*smoothstep(150, 600, h+slope*600))
	// snow: lies on gentle slopes above the snow line
	sn := smoothstep(sl-150, sl+250, h) * smoothstep(1.0, 0.55, slope+0.2*n-0.15*smoothstep(sl, sl+1500, h))
	c = c.Lerp(RGB(0.82, 0.84, 0.88), sn)
	return c
}

// demNormal is the terrain normal from the elevation model alone (far views),
// with the relief scaled by ex. Returns the normal, height and slope.
func demNormal(n Vec3, fpm, ex float64) (Vec3, float64, float64) {
	lat, lon := latLonOf(n)
	h := demAt(lat, lon)
	if h <= 0.5 {
		return n, h, 0
	}
	e := max(fpm, 3000)
	da := e / gEarthR / deg
	cl := max(math.Cos(lat*deg), 0.05)
	ge := (demAt(lat, lon+da/cl) - demAt(lat, lon-da/cl)) / (2 * e) * ex
	gn := (demAt(lat+da, lon) - demAt(lat-da, lon)) / (2 * e) * ex
	lo := lon * deg
	la := lat * deg
	east := Vec3{-math.Sin(lo), math.Cos(lo), 0}
	north := Vec3{-math.Sin(la) * math.Cos(lo), -math.Sin(la) * math.Sin(lo), math.Cos(la)}
	gv := east.Mul(ge).Add(north.Mul(gn))
	return n.Sub(gv).Norm(), h, gv.Len()
}

// terrDetail adds roughness below the cache's resolution: the normal nT gets
// small bumps (stronger on rock) and a mottling value (-1..1) is returned for
// the materials. key is the unit key direction, fpm the pixel footprint (m).
func terrDetail(nT, key Vec3, fpm, slope float64) (Vec3, float64) {
	m := FBM(key.Mul(gEarthR/90), octFor(fpm, 1.0/90, 4), 2.1, 0.5)
	rocky := 0.35 + 0.65*smoothstep(0.4, 1, slope)
	a1 := 0.3 * smoothstep(22, 5, fpm) * rocky
	if a1 <= 0.001 {
		return nT, m
	}
	p := key.Mul(gEarthR / 14)
	b := Vec3{Noise3(p.X, p.Y, p.Z), Noise3(p.X+31.7, p.Y, p.Z), Noise3(p.X, p.Y+47.3, p.Z)}.Mul(a1)
	if a2 := 0.2 * smoothstep(5, 1.2, fpm) * rocky; a2 > 0.001 {
		q := key.Mul(gEarthR / 3.5)
		b = b.Add(Vec3{Noise3(q.X, q.Y, q.Z), Noise3(q.X+31.7, q.Y, q.Z), Noise3(q.X, q.Y+47.3, q.Z)}.Mul(a2))
	}
	b = b.Sub(nT.Mul(b.Dot(nT)))
	return nT.Add(b).Norm(), m
}
