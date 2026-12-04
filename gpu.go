//go:build (darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window)

package main

// GPU passes of the window (see gpuscene.go for what the CPU hands over):
//
//	scene    Earth drawn into the CPU picture by depth, at GPU resolution
//	compose  interior overlay, sun glare, re-entry glow
//	bright   the bright parts at quarter size, for bloom and streaks
//	blur     gaussian blurs of those
//	final    grade and tone map
//
// The window then scales the result to the screen.

import (
	"image"
	"image/png"
	"math"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

type gpuState struct {
	bad   bool
	ready atomic.Bool // shaders compiled and data atlas built
	once  sync.Once

	scene, compose, bright, blur, final, cloud *ebiten.Shader
	cloudKey                                   [3]float32 // what the cloud map was baked for
	cloudAge                                   int
	cloudBaked                                 bool

	atlasPix   []byte
	maxR, maxM float64
	atlas      *ebiten.Image
	terr       *ebiten.Image
	terrLv     [tLevels]*tLevel
	terrBuf    []byte

	cpuCol, cpuDep, ovCol, ovTr *ebiten.Image
	sceneI, compI, postI        *ebiten.Image
	bloomA, bloomB, strA, strB  *ebiten.Image

	scale   float64 // GPU resolution relative to the screen (adaptive)
	fixed   bool    // scale set by the environment
	lastAdj time.Time
	seed    float64

	shotPath  string
	shotAfter int
	shots     int
	verts     [4]ebiten.Vertex
	idx       [6]uint16
}

// gpuMaxPixels caps the GPU picture (the shading cost grows with it).
const gpuMaxPixels = 2.2e6

// init starts building the GPU data in the background; ready is set once
// the window may hand frames to the GPU.
func (s *gpuState) init() {
	s.once.Do(func() {
		s.scale = 1
		if v, err := strconv.ParseFloat(os.Getenv("CLISPACE_GPUSCALE"), 64); err == nil && v > 0 {
			s.scale, s.fixed = clamp(v, 0.1, 1), true
		}
		s.shotPath = os.Getenv("CLISPACE_GPUSHOT")
		s.shotAfter = 30
		if n, err := strconv.Atoi(os.Getenv("CLISPACE_GPUSHOT_FRAMES")); err == nil && n > 0 {
			s.shotAfter = n
		}
		if dbgFlags["cpu"] {
			s.bad = true
			return
		}
		var err error
		mk := func(src string) *ebiten.Shader {
			if err != nil {
				return nil
			}
			var sh *ebiten.Shader
			sh, err = ebiten.NewShader([]byte(src))
			return sh
		}
		s.scene = mk(gpuSceneKage)
		s.compose = mk(gpuComposeKage)
		s.bright = mk(gpuBrightKage)
		s.blur = mk(gpuBlurKage)
		s.final = mk(gpuFinalKage)
		s.cloud = mk(gpuCloudKage)
		if err != nil {
			s.bad = true
			return
		}
		s.idx = [6]uint16{0, 1, 2, 1, 3, 2}
		go func() {
			a := earthAtmo()
			R := 6378.137
			lut := getODTable(a, R, R+a.H)
			s.maxR, s.maxM = odMax(lut)
			s.atlasPix = buildAtlas(lut, s.maxR, s.maxM)
			s.ready.Store(true)
		}()
	})
}

// size returns the GPU picture size for a screen size.
func (s *gpuState) size(sw, sh int) (int, int) {
	k := s.scale
	if p := float64(sw) * float64(sh) * k * k; p > gpuMaxPixels {
		k *= math.Sqrt(gpuMaxPixels / p)
	}
	return max(int(float64(sw)*k), 64), max(int(float64(sh)*k), 64)
}

// adapt lowers the GPU resolution when the window cannot keep up.
func (s *gpuState) adapt() {
	if s.fixed {
		return
	}
	now := time.Now()
	if now.Sub(s.lastAdj) < 1500*time.Millisecond {
		return
	}
	s.lastAdj = now
	fps := ebiten.ActualFPS()
	if fps <= 0 {
		return
	}
	const target = 60.0
	switch {
	case fps < target*0.8 && s.scale > 0.3:
		s.scale = max(s.scale*0.85, 0.3)
	case fps > target*0.95 && s.scale < 1:
		s.scale = min(s.scale*1.08, 1)
	}
}

func fitImage(img **ebiten.Image, w, h int) *ebiten.Image {
	if *img == nil || (*img).Bounds().Dx() != w || (*img).Bounds().Dy() != h {
		if *img != nil {
			(*img).Deallocate()
		}
		*img = ebiten.NewImageWithOptions(image.Rect(0, 0, w, h), &ebiten.NewImageOptions{Unmanaged: true})
	}
	return *img
}

// pass draws a shader over all of dst.
func (s *gpuState) pass(dst *ebiten.Image, sh *ebiten.Shader, u map[string]any, imgs ...*ebiten.Image) {
	w, h := float32(dst.Bounds().Dx()), float32(dst.Bounds().Dy())
	iw, ih := w, h
	if len(imgs) > 0 {
		iw, ih = float32(imgs[0].Bounds().Dx()), float32(imgs[0].Bounds().Dy())
	}
	ox, oy := float32(dst.Bounds().Min.X), float32(dst.Bounds().Min.Y)
	for k := range s.verts {
		x, y := float32(k&1), float32(k>>1)
		s.verts[k] = ebiten.Vertex{DstX: ox + x*w, DstY: oy + y*h, SrcX: x * iw, SrcY: y * ih, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
	}
	op := &ebiten.DrawTrianglesShaderOptions{Uniforms: u, Blend: ebiten.BlendCopy}
	copy(op.Images[:], imgs)
	dst.DrawTrianglesShader(s.verts[:], s.idx[:], sh, op)
}

func v3(v Vec3) []float32 { return []float32{float32(v.X), float32(v.Y), float32(v.Z)} }
func c3(c Col) []float32  { return []float32{c.R, c.G, c.B} }

// camUniforms sets the camera, expressed in a frame with axes ax, ay, az.
func camUniforms(u map[string]any, c *gpuCam, ax, ay, az Vec3, gw int) {
	loc := func(v Vec3) []float32 { return v3(Vec3{v.Dot(ax), v.Dot(ay), v.Dot(az)}) }
	u["CpuSize"] = []float32{float32(c.W), float32(c.H)}
	u["CamR"] = loc(c.R)
	u["CamU"] = loc(c.U)
	u["CamF"] = loc(c.F)
	u["CamC"] = []float32{float32(c.Cx), float32(c.Cy)}
	u["CamPix"] = float32(c.PixAng)
	u["CamS"] = []float32{float32(c.Scale), float32(c.Aspect), float32(c.PixAng * float64(c.W) / float64(gw))}
}

// render draws a frame's picture on the GPU; the result is s.postI.
func (s *gpuState) render(f *gpuFrame, gw, gh int) *ebiten.Image {
	if s.atlas == nil {
		s.atlas = ebiten.NewImageWithOptions(image.Rect(0, 0, gpuAtlasW, gpuAtlasH), &ebiten.NewImageOptions{Unmanaged: true})
		s.atlas.WritePixels(s.atlasPix)
		s.atlasPix = nil
		s.terr = ebiten.NewImageWithOptions(image.Rect(0, 0, gpuTerrW, gpuTerrH), &ebiten.NewImageOptions{Unmanaged: true})
	}
	W, H := f.W, f.H
	fitImage(&s.cpuCol, W, H).WritePixels(f.col)
	fitImage(&s.cpuDep, W, H).WritePixels(f.dep)
	if f.ov {
		fitImage(&s.ovCol, W, H).WritePixels(f.ovCol)
		fitImage(&s.ovTr, W, H).WritePixels(f.ovTr)
	}
	sc := fitImage(&s.sceneI, gw, gh)
	comp := fitImage(&s.compI, gw, gh)
	post := fitImage(&s.postI, gw, gh)
	qw, qh := max((gw+3)/4, 1), max((gh+3)/4, 1)
	bA := fitImage(&s.bloomA, qw, qh)
	bB := fitImage(&s.bloomB, qw, qh)
	sA := fitImage(&s.strA, qw, qh)
	sB := fitImage(&s.strB, qw, qh)

	// scene
	u := map[string]any{}
	e := &f.earth
	if e.On {
		camUniforms(u, &f.cam, e.AX, e.AY, e.AZ, gw)
		s.earthUniforms(u, e)
	} else {
		camUniforms(u, &f.cam, V(1, 0, 0), V(0, 1, 0), V(0, 0, 1), gw)
		u["EOn"] = float32(0)
	}
	s.pass(sc, s.scene, u, s.cpuCol, s.cpuDep, s.atlas, s.terr)

	// overlay, glare, glow
	u = map[string]any{}
	camUniforms(u, &f.cam, V(1, 0, 0), V(0, 1, 0), V(0, 0, 1), gw)
	var gd, gc [16]float32
	n := min(len(f.glare), 4)
	for i := 0; i < n; i++ {
		g := f.glare[i]
		copy(gd[i*4:], []float32{float32(g.dir.X), float32(g.dir.Y), float32(g.dir.Z), float32(g.ang)})
		c := g.col.Mul(min(g.inten, 30) * 0.6)
		copy(gc[i*4:], []float32{c.R, c.G, c.B, 0})
	}
	u["GlN"] = float32(n)
	u["GlDir"] = gd[:]
	u["GlCol"] = gc[:]
	u["Glow"] = c3(f.glow)
	ov := float32(0)
	if f.ov {
		ov = 1
	}
	u["OvOn"] = ov
	if f.ov {
		s.pass(comp, s.compose, u, sc, s.ovCol, s.ovTr)
	} else {
		s.pass(comp, s.compose, u, sc, s.cpuCol, s.cpuDep)
	}

	// bloom and streaks
	s.pass(bA, s.bright, map[string]any{"Thr": float32(1)}, comp)
	sig := max(0.0078*float64(qw), 1)
	blur := func(dst, src *ebiten.Image, dx, dy, sigma float64) {
		taps := math.Ceil(3 * sigma)
		step := max(1, taps/32)
		taps = math.Ceil(taps / step)
		s.pass(dst, s.blur, map[string]any{"Dir": []float32{float32(dx), float32(dy)}, "Sigma": float32(sigma), "Taps": float32(taps), "Step": float32(step)}, src)
	}
	blur(bB, bA, 1, 0, sig)
	blur(bA, bB, 0, 1, sig)
	blur(bB, bA, 1, 0, sig)
	blur(bA, bB, 0, 1, sig)
	on := float32(0)
	if f.post {
		on = 1
		s.pass(sA, s.bright, map[string]any{"Thr": float32(2.5)}, comp)
		blur(sB, sA, 1, 0, 0.041*float64(qw))
	} else {
		sB = sA
		s.pass(sA, s.bright, map[string]any{"Thr": float32(1e9)}, comp)
	}

	// grade and tone map
	letter := float32(0)
	if f.letter {
		letter = 1
	}
	s.seed += 17.31
	if s.seed > 1000 {
		s.seed -= 1000
	}
	grain := 0.05 * min(1, float64(gw*gw)/(1400*1400))
	if !f.post {
		grain = 0
	}
	s.pass(post, s.final, map[string]any{"On": on, "Letter": letter, "Grain": float32(grain), "Seed": float32(s.seed), "Fade": float32(f.fade)}, comp, bA, sB)
	s.maybeShot(post)
	return post
}

func (s *gpuState) earthUniforms(u map[string]any, e *gpuEarth) {
	f := func(x float64) float32 { return float32(x) }
	u["EOn"] = f(1)
	u["EK"] = f(e.K)
	u["ERad"] = []float32{f(e.R), f(e.Ra), f(e.Rc)}
	u["EO"] = v3(e.OS)
	u["EC"] = []float32{f(e.C0), f(e.Ca), f(e.Cc), f(e.Ct)}
	u["ELS"] = v3(e.LS)
	u["EL"] = v3(Vec3{e.L.Dot(e.AX), e.L.Dot(e.AY), e.L.Dot(e.AZ)})
	u["ESun"] = c3(e.SunCol)
	u["ESunAng"] = f(e.SunAng)
	a := &e.Atmo
	u["EBetaR"] = v3(a.BetaR)
	u["EAtmo"] = []float32{f(a.HR), f(a.BetaM), f(a.HM), f(a.G)}
	u["EMie"] = v3(a.MieCol)
	u["EAtmoSun"] = f(a.Sun)
	u["EODMax"] = []float32{f(s.maxR), f(s.maxM)}
	cl := float32(0)
	if e.Clouds {
		cl = 1
	}
	u["ECloud"] = []float32{cl, f(e.CloudCS[0]), f(e.CloudCS[1]), f(math.Mod(e.Seed, 997))}
	u["ECloudT"] = []float32{f(e.CloudT[0]), f(e.CloudT[1]), f(e.CloudT[2])}
	u["ECamAlt"] = f(e.CamAlt)
	var occ [16]float32
	for i := 0; i < e.NOcc; i++ {
		o := e.Occ[i]
		p := Vec3{o[0], o[1], o[2]}
		copy(occ[i*4:], []float32{f(p.Dot(e.AX)), f(p.Dot(e.AY)), f(p.Dot(e.AZ)), f(o[3])})
	}
	u["EOcc"] = occ[:]
	s.bakeClouds(u)
	u["ENOcc"] = f(float64(e.NOcc))
	u["EExpo"] = f(e.Expo)
	u["ENear"] = f(e.Near)

	g := e.Terr
	if g == nil {
		u["TOn"] = f(0)
		return
	}
	on := 1.0
	if e.TerrMarch {
		on = 2
	}
	u["TOn"] = f(on)
	u["TA"] = v3(e.TA)
	u["TE"] = v3(g.E)
	u["TN"] = v3(g.N)
	u["TU"] = v3(g.U)
	u["TR0"] = f(g.R0)
	u["THmax"] = f(g.hmax)
	var lv [tLevels * 4]float32
	if s.terrBuf == nil {
		s.terrBuf = make([]byte, tN*tN*4)
	}
	for L, l := range g.lv {
		if l == nil {
			continue
		}
		if s.terrLv[L] != l {
			terrTile(l, s.terrBuf)
			x, y := (L%4)*tN, (L/4)*tN
			s.terr.SubImage(image.Rect(x, y, x+tN, y+tN)).(*ebiten.Image).WritePixels(s.terrBuf)
			s.terrLv[L] = l
		}
		copy(lv[L*4:], []float32{f(l.x0), f(l.y0), f(l.is), l.hmax})
	}
	u["TLv"] = lv[:]
}

// bakeClouds redraws the cloud map when the clouds have drifted (at most
// every few frames: the drift is slow even with time running fast).
func (s *gpuState) bakeClouds(u map[string]any) {
	ct := u["ECloudT"].([]float32)
	seed := u["ECloud"].([]float32)[3]
	key := [3]float32{ct[0], ct[1], seed}
	s.cloudAge++
	moved := math.Abs(float64(key[0]-s.cloudKey[0])) + math.Abs(float64(key[1]-s.cloudKey[1]))
	if s.cloudBaked && (moved < 0.002 && key[2] == s.cloudKey[2] || s.cloudAge < 20) {
		return
	}
	s.cloudKey, s.cloudAge, s.cloudBaked = key, 0, true
	dst := s.atlas.SubImage(image.Rect(0, 1088, 2048, 2112)).(*ebiten.Image)
	s.pass(dst, s.cloud, map[string]any{"ECloudT": ct, "Seed": seed})
}

// maybeShot saves the GPU picture for testing (CLISPACE_GPUSHOT) and quits.
func (s *gpuState) maybeShot(img *ebiten.Image) {
	if s.shotPath == "" {
		return
	}
	s.shots++
	if s.shots != s.shotAfter {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pix := make([]byte, w*h*4)
	img.ReadPixels(pix)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	copy(out.Pix, pix)
	if fl, err := os.Create(s.shotPath); err == nil {
		png.Encode(fl, out)
		fl.Close()
	}
	os.Exit(0)
}
