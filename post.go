package main

import (
	"math"
)

// Cinematic post-processing for the pixel (window / -native) picture:
// anamorphic light streaks, chromatic aberration, a filmic colour grade
// (teal shadows, warm highlights, gentle S-curve), vignette, film grain and
// an optional 2.39:1 letterbox.

type PostFX struct {
	On        bool // grade, streaks, aberration, vignette, grain
	Letterbox bool
	NoHUD     bool // photo mode
	frame     uint32
	streak    []Col
	tmp       []Col
	sbufs     [][]Col // per-worker row scratch for streaks
}

// streakBufs returns one 2w scratch row per worker.
func (p *PostFX) streakBufs(w int) [][]Col {
	nw := numWorkers()
	if len(p.sbufs) != nw || len(p.sbufs[0]) != 2*w {
		p.sbufs = make([][]Col, nw)
		for i := range p.sbufs {
			p.sbufs[i] = make([]Col, 2*w)
		}
	}
	return p.sbufs
}

var Post = PostFX{On: true}

func lum(c Col) float32 { return 0.2126*c.R + 0.7152*c.G + 0.0722*c.B }

// streaks builds a horizontal anamorphic flare buffer from the bright parts.
func (p *PostFX) streaks(fb []Col, w, h int) {
	if len(p.streak) != w*h {
		p.streak = make([]Col, w*h)
		p.tmp = make([]Col, w)
	}
	rad := max(4, w/16)
	bufs := p.streakBufs(w)
	parRowsW(h, func(wk, y0, y1 int) {
		src, a := bufs[wk][:w], bufs[wk][w:]
		for y := y0; y < y1; y++ {
			row := fb[y*w : y*w+w]
			for x, c := range row {
				l := lum(c)
				if l > 2.5 {
					src[x] = c.Mul(float64((l - 2.5) / l))
				} else {
					src[x] = Col{}
				}
			}
			// three box passes ≈ a soft, long falloff
			for pass := 0; pass < 3; pass++ {
				var s Col
				r := rad >> pass
				for x := -r; x < w+r; x++ {
					if i := x + r; i < w {
						s = s.Add(src[i])
					}
					if i := x - r - 1; i >= 0 {
						s = s.Sub(src[i])
					}
					if x >= 0 && x < w {
						a[x] = s.Mul(1 / float64(2*r+1))
					}
				}
				src, a = a, src
			}
			copy(p.streak[y*w:], src)
		}
	})
}

func grainHash(x, y, f uint32) uint32 {
	h := x*374761393 + y*668265263 + f*2246822519
	h = (h ^ (h >> 13)) * 1274126177
	return h ^ (h >> 16)
}

// postRGBA tonemaps fb into dst with the cinematic effects applied.
func (p *PostFX) postRGBA(fb []Col, w, h int, dst []byte) {
	if !p.On {
		tonemapPlain(fb, w, h, dst)
		p.letterbox(w, h, dst)
		return
	}
	p.frame++
	p.streaks(fb, w, h)
	fr := p.frame
	cx, cy := float32(w)/2, float32(h)/2
	inv := 1 / float32(math.Hypot(float64(cx), float64(cy)))
	ca := float32(w) * 0.0011 // aberration at the corners, pixels
	// bilinear, so the sub-pixel colour shift stays smooth at low resolution
	sample := func(x, y float32) Col {
		x = min(max(x, 0), float32(w-1))
		y = min(max(y, 0), float32(h-1))
		ix, iy := int(x), int(y)
		fx, fy := x-float32(ix), y-float32(iy)
		ix1, iy1 := min(ix+1, w-1), min(iy+1, h-1)
		a, b := fb[iy*w+ix], fb[iy*w+ix1]
		c, d := fb[iy1*w+ix], fb[iy1*w+ix1]
		return Col{
			(a.R+(b.R-a.R)*fx)*(1-fy) + (c.R+(d.R-c.R)*fx)*fy,
			(a.G+(b.G-a.G)*fx)*(1-fy) + (c.G+(d.G-c.G)*fx)*fy,
			(a.B+(b.B-a.B)*fx)*(1-fy) + (c.B+(d.B-c.B)*fx)*fy,
		}
	}
	// grain belongs to screen pixels: on a picture that will be scaled up
	// it would turn into blotches, so the window's upscaler adds it instead
	gk := float32(0.05) * min(1, float32(w*w)/(1400*1400))
	parRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				dx, dy := (float32(x)-cx)*inv, (float32(y)-cy)*inv
				r2 := dx*dx + dy*dy
				c := fb[i]
				if r2 > 0.05 {
					o := ca * r2
					c.R = sample(float32(x)+dx*o, float32(y)+dy*o).R
					c.B = sample(float32(x)-dx*o, float32(y)-dy*o).B
				}
				st := p.streak[i]
				c.R += st.R * 0.12
				c.G += st.G * 0.17
				c.B += st.B*0.28 + lum(st)*0.06
				// exposure + vignette (natural cos^4-ish falloff)
				v := 1 - 0.22*r2 - 0.12*r2*r2
				if v < 0 {
					v = 0
				}
				e := 1.08 * v
				c.R, c.G, c.B = aces(c.R*e), aces(c.G*e), aces(c.B*e)
				// colour grade: split toning by luminance
				l := 0.2126*c.R + 0.7152*c.G + 0.0722*c.B
				sh := l * (1 - l) * (1 - l) * 0.22
				hi := l * l * l * 0.05
				c.R += -sh*0.6 + hi
				c.G += sh*0.15 + hi*0.45
				c.B += sh*0.75 - hi*0.7
				// saturation and a soft S-curve
				l = 0.2126*c.R + 0.7152*c.G + 0.0722*c.B
				c.R = l + (c.R-l)*1.12
				c.G = l + (c.G-l)*1.12
				c.B = l + (c.B-l)*1.12
				c.R, c.G, c.B = scurve(c.R), scurve(c.G), scurve(c.B)
				// film grain, stronger in the mid-tones
				g := (float32(grainHash(uint32(x), uint32(y), fr)&1023)/1023 - 0.5) * gk * float32(math.Sqrt(float64(clamp01f(l)))) * (1 - l*0.7)
				c.R += g
				c.G += g
				c.B += g
				d := dst[i*4 : i*4+4 : i*4+4]
				d[0] = gammaLUT[int(clamp01f(c.R)*4096)]
				d[1] = gammaLUT[int(clamp01f(c.G)*4096)]
				d[2] = gammaLUT[int(clamp01f(c.B)*4096)]
				d[3] = 255
			}
		}
	})
	p.letterbox(w, h, dst)
}

func scurve(x float32) float32 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	// blend of identity and smoothstep: keeps blacks lifted slightly
	s := x * x * (3 - 2*x)
	return x*0.75 + s*0.25
}

func absf(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func clamp01f(x float32) float32 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

// letterbox blacks out bars for a 2.39:1 frame.
func (p *PostFX) letterbox(w, h int, dst []byte) {
	if !p.Letterbox {
		return
	}
	bh := (h - int(float64(w)/2.39)) / 2
	if bh <= 0 {
		return
	}
	for y := 0; y < bh; y++ {
		for _, yy := range []int{y, h - 1 - y} {
			row := dst[yy*w*4 : (yy+1)*w*4]
			for i := 0; i < len(row); i += 4 {
				row[i], row[i+1], row[i+2] = 0, 0, 0
			}
		}
	}
}
