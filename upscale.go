//go:build (darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window)

package main

// The 3D picture is rendered at a lower resolution than the window (dynamic
// resolution) and scaled up on the GPU. A plain bilinear stretch looks soft
// and blocky; this shader reconstructs it with a Catmull-Rom bicubic filter,
// sharpens a little, and clamps to the neighbouring pixels so edges stay
// crisp without ringing halos.

import (
	"github.com/hajimehoshi/ebiten/v2"
)

const upscaleKage = `//kage:unit pixels
package main

var Sharp float
var Grain float
var Edge float
var Seed float

func tex(p vec2) vec3 {
	o := imageSrc0Origin()
	s := imageSrc0Size()
	q := clamp(p, vec2(0.5), s-vec2(0.5))
	return imageSrc0UnsafeAt(o + q).rgb
}

// bilinear sample at p (texel space, centres at integers)
func bil(p vec2) vec3 {
	i := floor(p)
	f := p - i
	c := i + vec2(0.5)
	a := tex(c)
	b := tex(c + vec2(1, 0))
	d := tex(c + vec2(0, 1))
	e := tex(c + vec2(1, 1))
	return mix(mix(a, b, f.x), mix(d, e, f.x), f.y)
}

func luma(c vec3) float {
	return dot(c, vec3(0.299, 0.587, 0.114))
}

func Fragment(dst vec4, src vec2, color vec4) vec4 {
	o := imageSrc0Origin()
	p := src - o - vec2(0.5)
	i := floor(p)
	f := p - i
	c := i + vec2(0.5)
	// Catmull-Rom weights per axis
	w0 := f * (-0.5 + f*(1.0-0.5*f))
	w1 := 1.0 + f*f*(-2.5+1.5*f)
	w2 := f * (0.5 + f*(2.0-1.5*f))
	w3 := f * f * (-0.5 + 0.5*f)
	r0 := tex(c+vec2(-1, -1))*w0.x + tex(c+vec2(0, -1))*w1.x + tex(c+vec2(1, -1))*w2.x + tex(c+vec2(2, -1))*w3.x
	a := tex(c + vec2(0, 0))
	b := tex(c + vec2(1, 0))
	d := tex(c + vec2(0, 1))
	e := tex(c + vec2(1, 1))
	r1 := tex(c+vec2(-1, 0))*w0.x + a*w1.x + b*w2.x + tex(c+vec2(2, 0))*w3.x
	r2 := tex(c+vec2(-1, 1))*w0.x + d*w1.x + e*w2.x + tex(c+vec2(2, 1))*w3.x
	r3 := tex(c+vec2(-1, 2))*w0.x + tex(c+vec2(0, 2))*w1.x + tex(c+vec2(1, 2))*w2.x + tex(c+vec2(2, 2))*w3.x
	col := r0*w0.y + r1*w1.y + r2*w2.y + r3*w3.y
	// a little extra contrast against the bilinear blur
	bil := mix(mix(a, b, f.x), mix(d, e, f.x), f.y)
	col += (col - bil) * Sharp
	// no overshoot beyond the four nearest pixels: no halos
	lo := min(min(a, b), min(d, e))
	hi := max(max(a, b), max(d, e))
	col = clamp(col, lo, hi)
	// edges: blend in samples taken along the edge, so diagonal edges come
	// out as smooth lines instead of the low resolution's staircase
	la := luma(a)
	lb := luma(b)
	ld := luma(d)
	le := luma(e)
	gx := (lb-la)*(1-f.y) + (le-ld)*f.y
	gy := (ld-la)*(1-f.x) + (le-lb)*f.x
	gl := length(vec2(gx, gy))
	if gl > 0.01 {
		t := vec2(-gy, gx) / gl
		s := smoothstep(0.02, 0.12, gl) * Edge
		along := (bil(p+t*0.75) + bil(p-t*0.75) + bil(p+t*1.6) + bil(p-t*1.6)) * 0.25
		col = mix(col, (col+along*2)/3, s)
	}
	// film grain at screen resolution, strongest in the mid-tones
	l := dot(col, vec3(0.2126, 0.7152, 0.0722))
	n := fract(sin(dot(dst.xy+vec2(Seed, Seed*0.37), vec2(12.9898, 78.233)))*43758.5453) - 0.5
	col += n * Grain * sqrt(clamp(l, 0, 1)) * (1 - 0.7*l)
	return vec4(col, 1)
}
`

type upscaler struct {
	sh    *ebiten.Shader
	verts [4]ebiten.Vertex
	idx   [6]uint16
	bad   bool
	seed  float64
}

// draw scales src over the whole of dst; false if the shader is unavailable
// (the caller then falls back to bilinear filtering).
func (u *upscaler) draw(dst, src *ebiten.Image, sharp, edge, grain float64) bool {
	if u.bad {
		return false
	}
	if u.sh == nil {
		sh, err := ebiten.NewShader([]byte(upscaleKage))
		if err != nil {
			u.bad = true
			return false
		}
		u.sh = sh
		u.idx = [6]uint16{0, 1, 2, 1, 3, 2}
	}
	sw, sh := float32(src.Bounds().Dx()), float32(src.Bounds().Dy())
	dw, dh := float32(dst.Bounds().Dx()), float32(dst.Bounds().Dy())
	for k := range u.verts {
		x, y := float32(k&1), float32(k>>1)
		u.verts[k] = ebiten.Vertex{DstX: x * dw, DstY: y * dh, SrcX: x * sw, SrcY: y * sh, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
	}
	u.seed = (u.seed + 17.31)
	if u.seed > 1000 {
		u.seed -= 1000
	}
	op := &ebiten.DrawTrianglesShaderOptions{Uniforms: map[string]any{"Sharp": float32(sharp), "Edge": float32(edge), "Grain": float32(grain), "Seed": float32(u.seed)}}
	op.Images[0] = src
	dst.DrawTrianglesShader(u.verts[:], u.idx[:], u.sh, op)
	return true
}
