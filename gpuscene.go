package main

// GPU rendering (window only). The CPU still draws what suits it: stars,
// ships and stations, interiors and the nearby 3D city. It hands that
// picture to the window with a depth buffer. The GPU then draws Earth into
// it by depth at screen resolution: atmosphere, clouds, the textured surface
// and the terrain. It also does all the post-processing (bloom, streaks, sun
// glare, tone mapping, grade). The terminal and -shot paths keep the
// all-CPU renderer.
//
// This file holds the CPU side: what a frame hands over and how it is
// packed into 8-bit images (the GPU images are 8 bits per channel, so HDR
// colours are stored as RGBE and depths as 24-bit logarithms).

import "math"

// gpuFrame is everything the GPU passes need for one frame.
type gpuFrame struct {
	W, H   int // CPU picture size
	col    []byte
	dep    []byte
	ov     bool // an interior overlay (cockpit, station) is in front
	ovCol  []byte
	ovTr   []byte
	cam    gpuCam
	earth  gpuEarth
	glare  []sunGlare
	glow   Col     // re-entry glow
	fade   float64 // 0 normal .. 1 black (stepping through the airlock)
	post   bool
	letter bool
}

type gpuCam struct {
	R, U, F               Vec3
	Cx, Cy, Scale, Aspect float64
	PixAng                float64
	W, H                  int
}

// gpuEarth is Earth's shading state for the GPU (body-scaled space, km).
type gpuEarth struct {
	On             bool
	AX, AY, AZ     Vec3
	K, R, Ra, Rc   float64
	OS             Vec3
	C0, Ca, Cc, Ct float64 // |o|² - radius² for the sea, air, cloud and terrain shells
	LS, L          Vec3
	SunCol         Col
	SunAng         float64
	Atmo           Atmos
	ODMaxR, ODMaxM float64
	Clouds         bool
	CloudCS        [2]float64
	CloudT         [3]float64
	Seed           float64
	CamAlt         float64
	Occ            [4][4]float64
	NOcc           int
	Terr           *tGen
	TerrMarch      bool
	TA             Vec3 // (o·E, o·N, o·U) of the terrain frame, scaled-z
	Expo           float64
	Near           float64 // the CPU draws the ground nearer than this (km)
}

// fillEarth records Earth's state for the GPU from its body context.
func (r *Renderer) fillEarth(bc *bodyCtx) {
	e := &r.G.earth
	b := bc.b
	*e = gpuEarth{On: true, AX: b.AX, AY: b.AY, AZ: b.AZ, K: bc.k, R: bc.R, Ra: bc.Ra, Rc: bc.Rc, OS: bc.oS}
	oo := bc.oS.Len2()
	e.C0 = oo - bc.R*bc.R
	e.Ca = oo - bc.Ra*bc.Ra
	e.Cc = oo - bc.Rc*bc.Rc
	e.LS, e.L = bc.LS, bc.L
	e.SunCol = bc.sunCol
	e.SunAng = bc.sunAng
	e.CamAlt = bc.camAlt
	e.Expo = r.Exposure
	if gc := curGround; gc != nil && gc.on3D && gc.b == b {
		e.Near = gc.maxT / 1000
	}
	if bc.atmo != nil {
		e.Atmo = *bc.atmo
		lut := bc.odLUT
		e.ODMaxR, e.ODMaxM = odMax(lut)
	}
	e.Clouds = bc.clouds
	rot := r.T * 2e-6
	e.CloudCS = [2]float64{math.Cos(rot), math.Sin(rot)}
	e.CloudT = [3]float64{math.Mod(r.T*1e-7, 1000), math.Mod(r.T*3e-7, 1000), math.Mod(r.T*2e-4, 1000)}
	e.Seed = float64(b.Seed)
	for _, o := range bc.occ {
		if e.NOcc == len(e.Occ) {
			break
		}
		p := o.Pos.Sub(b.Pos)
		e.Occ[e.NOcc] = [4]float64{p.X, p.Y, p.Z, o.Radius}
		e.NOcc++
	}
	if g := bc.terr; g != nil {
		e.Terr = g
		e.TerrMarch = bc.terrMarch
		k := bc.k
		o := bc.oS
		e.TA = Vec3{o.X*g.E.X + o.Y*g.E.Y + o.Z*g.E.Z*k, o.X*g.N.X + o.Y*g.N.Y + o.Z*g.N.Z*k, o.X*g.U.X + o.Y*g.U.Y + o.Z*g.U.Z*k}
		rt := bc.R + (g.hmax+30)/1000
		e.Ct = oo - rt*rt
	}
}

// odMax is the largest optical depth in an atmosphere's table (for packing).
func odMax(t *odTable) (float64, float64) {
	if t == nil {
		return 1, 1
	}
	var mr, mm float32
	for _, v := range t.v {
		mr = max(mr, v[0])
		mm = max(mm, v[1])
	}
	return float64(max(mr, 1e-6)), float64(max(mm, 1e-6))
}

// ---------------------------------------------------------------------------
// Packing

// encodeRGBE packs HDR colours as 8-bit mantissas with a shared exponent in
// alpha (value = byte/255 · 2^(alpha-128)).
func encodeRGBE(src []Col, dst []byte) {
	parRows(len(src)/256+1, func(a, b int) {
		for i := a * 256; i < min(b*256, len(src)); i++ {
			c := src[i]
			m := max(c.R, max(c.G, c.B))
			p := dst[i*4 : i*4+4 : i*4+4]
			if !(m > 1e-9) {
				p[0], p[1], p[2], p[3] = 0, 0, 0, 0
				continue
			}
			_, e := math.Frexp(float64(m))
			e = min(max(e, -100), 100)
			s := float32(math.Ldexp(255, -e))
			p[0] = uint8(min(c.R*s+0.5, 255))
			p[1] = uint8(min(c.G*s+0.5, 255))
			p[2] = uint8(min(c.B*s+0.5, 255))
			p[3] = uint8(e + 128)
		}
	})
}

// encodeDepth packs depths (km along the view axis) as 24-bit log2 values;
// infinity is all ones.
func encodeDepth(src []float64, dst []byte) {
	parRows(len(src)/256+1, func(a, b int) {
		for i := a * 256; i < min(b*256, len(src)); i++ {
			d := src[i]
			v := uint32(0xFFFFFF)
			if d < 1e30 {
				f := (math.Log2(max(d, 1e-12)) + 40) / 80
				v = uint32(clamp(f, 0, 0.9999999) * 0xFFFFFF)
			}
			p := dst[i*4 : i*4+4 : i*4+4]
			p[0], p[1], p[2], p[3] = uint8(v>>16), uint8(v>>8), uint8(v), 255
		}
	})
}

// encodeTrans packs the interior's see-through factor (0..1 per channel).
func encodeTrans(src []Col, dst []byte) {
	parRows(len(src)/256+1, func(a, b int) {
		for i := a * 256; i < min(b*256, len(src)); i++ {
			c := src[i]
			p := dst[i*4 : i*4+4 : i*4+4]
			p[0] = uint8(clamp01f(c.R)*255 + 0.5)
			p[1] = uint8(clamp01f(c.G)*255 + 0.5)
			p[2] = uint8(clamp01f(c.B)*255 + 0.5)
			p[3] = 255
		}
	})
}

// ---------------------------------------------------------------------------
// Data textures

// Atlas layout (gpuAtlasW × gpuAtlasH, RGBA8):
//
//	(0,0)    2048×1024  Earth colour, sqrt-encoded
//	(2048,0) 2048×1024  R land, G city density, B elevation (sqrt of h/9000 m)
//	(0,1024) 512×64     optical depth table: left half Rayleigh, right half
//	                    Mie (16-bit, sqrt-encoded, scaled by ODMax); B = lit
//	(0,1088) 2048×1024  large-scale cloud field, baked on the GPU
const (
	gpuAtlasW = 4096
	gpuAtlasH = 2112
	gpuTexW   = 2048
	gpuTexH   = 1024
)

// buildAtlas fills the data atlas (once; the data never changes).
func buildAtlas(lut *odTable, maxR, maxM float64) []byte {
	pix := make([]byte, gpuAtlasW*gpuAtlasH*4)
	parRows(gpuTexH, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			v := (float64(y) + 0.5) / gpuTexH
			for x := 0; x < gpuTexW; x++ {
				u := (float64(x) + 0.5) / gpuTexW
				c := earthTex.Sample(u, v)
				o := (y*gpuAtlasW + x) * 4
				pix[o] = uint8(math.Sqrt(clamp(float64(c.R), 0, 1))*255 + 0.5)
				pix[o+1] = uint8(math.Sqrt(clamp(float64(c.G), 0, 1))*255 + 0.5)
				pix[o+2] = uint8(math.Sqrt(clamp(float64(c.B), 0, 1))*255 + 0.5)
				pix[o+3] = 255
				land := earthLand.Sample(u, v)
				dens := clamp(earthLights.Sample(u, v)/1.4, 0, 1)
				lat := 90 - v*180
				lon := u*360 - 180
				h := demAt(lat, lon)
				o = (y*gpuAtlasW + gpuTexW + x) * 4
				pix[o] = uint8(clamp(land, 0, 1)*255 + 0.5)
				pix[o+1] = uint8(dens*255 + 0.5)
				pix[o+2] = uint8(math.Sqrt(clamp(h/elevMax, 0, 1))*255 + 0.5)
				pix[o+3] = 255
			}
		}
	})
	if lut != nil {
		for i := 0; i < odNH; i++ {
			for j := 0; j < odNM; j++ {
				e := lut.v[i*odNM+j]
				put := func(x int, v, m float64) {
					q := uint32(math.Sqrt(clamp(v/m, 0, 1)) * 65535)
					o := ((gpuTexH+i)*gpuAtlasW + x) * 4
					pix[o], pix[o+1] = uint8(q>>8), uint8(q)
					pix[o+2] = uint8(clamp(float64(e[2]), 0, 1)*255 + 0.5)
					pix[o+3] = 255
				}
				put(j, float64(e[0]), maxR)
				put(odNM+j, float64(e[1]), maxM)
			}
		}
	}
	return pix
}

// Terrain atlas: the 13 cache levels as 257×257 tiles in a 4×4 grid, heights
// 16-bit in R and G (0..10000 m).
const (
	gpuTerrW  = 4 * tN
	gpuTerrH  = 4 * tN
	gpuTerrMx = 10000.0
)

// terrTile packs one level's heights.
func terrTile(l *tLevel, dst []byte) {
	for i, h := range l.h {
		q := uint32(clamp(float64(h)/gpuTerrMx, 0, 1) * 65535)
		dst[i*4], dst[i*4+1], dst[i*4+2], dst[i*4+3] = uint8(q>>8), uint8(q), 0, 255
	}
}

// ---------------------------------------------------------------------------
// Renderer hooks

// gpuActive reports whether this frame hands Earth and post-processing to
// the GPU.
func (r *Renderer) gpuActive() bool {
	return r.GPU && r.QTEffect <= 0.01 && !dbgFlags["cpu"]
}

// beginOverlay starts drawing an interior in front of the picture so far:
// with the GPU, the picture behind is kept apart and composited later.
func (r *Renderer) beginOverlay() {
	if !r.gpuOn {
		return
	}
	n := len(r.FB)
	if len(r.ovTr) != n {
		r.ovTr = make([]Col, n)
		r.bgFB = make([]Col, n)
		r.bgDep = make([]float64, n)
	}
	copy(r.bgFB, r.FB)
	copy(r.bgDep, r.Depth)
	white := RGB(1, 1, 1)
	for i := range r.FB {
		r.FB[i] = Col{}
		r.ovTr[i] = white
	}
	r.ovOn = true
}

// endOverlay finishes the interior: meshes drawn over it (parked craft) hide
// the picture behind completely.
func (r *Renderer) endOverlay() {
	if !r.ovOn {
		return
	}
	for i := range r.FB {
		if r.Depth[i] < r.bgDep[i] {
			r.ovTr[i] = Col{}
		}
	}
	r.ovOn = false
	r.G.ov = true
}

// finishPost ends a frame: glare and bloom on the CPU, or just the glare
// sources for the GPU.
func (r *Renderer) finishPost() {
	if r.gpuOn {
		r.glareSources()
		r.G.glare = append(r.G.glare[:0], r.SunScreen...)
		return
	}
	r.drawGlare()
	r.bloom()
}

// gpuFill packs a rendered frame for the GPU into f (whose buffers it reuses).
func gpuFill(r *Renderer, f *gpuFrame) {
	n := r.W * r.H * 4
	grow := func(b []byte) []byte {
		if len(b) != n {
			return make([]byte, n)
		}
		return b
	}
	f.W, f.H = r.W, r.H
	f.col, f.dep = grow(f.col), grow(f.dep)
	f.ov = r.G.ov
	if f.ov {
		f.ovCol, f.ovTr = grow(f.ovCol), grow(f.ovTr)
		encodeRGBE(r.bgFB, f.col)
		encodeDepth(r.bgDep, f.dep)
		encodeRGBE(r.FB, f.ovCol)
		encodeTrans(r.ovTr, f.ovTr)
	} else {
		encodeRGBE(r.FB, f.col)
		encodeDepth(r.Depth, f.dep)
	}
	f.cam = gpuCam{R: r.R, U: r.Up, F: r.F, Cx: r.cx, Cy: r.cy, Scale: r.scale, Aspect: r.Aspect, PixAng: r.pixAng, W: r.W, H: r.H}
	f.earth = r.G.earth
	f.glare = append(f.glare[:0], r.G.glare...)
	f.glow = r.G.glow
	f.fade = r.G.fade
	f.post = Post.On
	f.letter = Post.Letterbox
}
