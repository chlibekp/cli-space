package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/jpeg"
	"image/png"
	"math"
)

// Earth imagery: NASA Blue Marble (public domain) and a land/ocean mask derived from
// public domain GLOBE elevation data. Both are equirectangular, north up, lon -180..180.

//go:embed assets/earth_color.jpg
var earthColorJPG []byte

//go:embed assets/earth_land.png
var earthLandPNG []byte

type Tex struct {
	W, H int
	Pix  []Col
}

type TexF struct {
	W, H int
	Pix  []float32
}

var (
	earthTex    *Tex
	earthLand   *TexF
	earthLights *TexF
)

func loadTextures() error {
	img, err := jpeg.Decode(bytes.NewReader(earthColorJPG))
	if err != nil {
		return err
	}
	earthTex = imageToTex(img)
	limg, err := png.Decode(bytes.NewReader(earthLandPNG))
	if err != nil {
		return err
	}
	earthLand = imageToTexF(limg)
	earthLights = buildNightLights(earthLand.W/2, earthLand.H/2)
	loadElevation()
	return nil
}

func imageToTex(img image.Image) *Tex {
	b := img.Bounds()
	t := &Tex{W: b.Dx(), H: b.Dy(), Pix: make([]Col, b.Dx()*b.Dy())}
	var lut [256]float32
	for i := range lut {
		lut[i] = float32(srgbToLin(float64(i) / 255))
	}
	switch im := img.(type) {
	case *image.YCbCr:
		for y := 0; y < t.H; y++ {
			for x := 0; x < t.W; x++ {
				yi := im.YOffset(x+b.Min.X, y+b.Min.Y)
				ci := im.COffset(x+b.Min.X, y+b.Min.Y)
				r, g, bb := ycbcrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
				t.Pix[y*t.W+x] = Col{lut[r], lut[g], lut[bb]}
			}
		}
	default:
		for y := 0; y < t.H; y++ {
			for x := 0; x < t.W; x++ {
				r, g, bb, _ := img.At(x+b.Min.X, y+b.Min.Y).RGBA()
				t.Pix[y*t.W+x] = Col{lut[r>>8], lut[g>>8], lut[bb>>8]}
			}
		}
	}
	return t
}

func ycbcrToRGB(y, cb, cr uint8) (uint8, uint8, uint8) {
	yy := int32(y) * 0x10101
	cb1 := int32(cb) - 128
	cr1 := int32(cr) - 128
	r := yy + 91881*cr1
	g := yy - 22554*cb1 - 46802*cr1
	b := yy + 116130*cb1
	c := func(v int32) uint8 {
		if uint32(v)&0xff000000 == 0 {
			return uint8(v >> 16)
		}
		if v < 0 {
			return 0
		}
		return 255
	}
	return c(r), c(g), c(b)
}

func imageToTexF(img image.Image) *TexF {
	b := img.Bounds()
	t := &TexF{W: b.Dx(), H: b.Dy(), Pix: make([]float32, b.Dx()*b.Dy())}
	if g, ok := img.(*image.Gray); ok {
		for y := 0; y < t.H; y++ {
			for x := 0; x < t.W; x++ {
				t.Pix[y*t.W+x] = float32(g.Pix[y*g.Stride+x]) / 255
			}
		}
		return t
	}
	for y := 0; y < t.H; y++ {
		for x := 0; x < t.W; x++ {
			r, _, _, _ := img.At(x+b.Min.X, y+b.Min.Y).RGBA()
			t.Pix[y*t.W+x] = float32(r) / 65535
		}
	}
	return t
}

// uv from latitude/longitude in degrees
func latLonUV(lat, lon float64) (float64, float64) {
	return (lon + 180) / 360, (90 - lat) / 180
}

func (t *Tex) Sample(u, v float64) Col {
	x := u*float64(t.W) - 0.5
	y := v*float64(t.H) - 0.5
	x0 := math.Floor(x)
	y0 := math.Floor(y)
	fx, fy := float32(x-x0), float32(y-y0)
	ix, iy := int(x0), int(y0)
	get := func(i, j int) Col {
		i %= t.W
		if i < 0 {
			i += t.W
		}
		if j < 0 {
			j = 0
		}
		if j >= t.H {
			j = t.H - 1
		}
		return t.Pix[j*t.W+i]
	}
	a, b, c, d := get(ix, iy), get(ix+1, iy), get(ix, iy+1), get(ix+1, iy+1)
	top := Col{a.R + (b.R-a.R)*fx, a.G + (b.G-a.G)*fx, a.B + (b.B-a.B)*fx}
	bot := Col{c.R + (d.R-c.R)*fx, c.G + (d.G-c.G)*fx, c.B + (d.B-c.B)*fx}
	return Col{top.R + (bot.R-top.R)*fy, top.G + (bot.G-top.G)*fy, top.B + (bot.B-top.B)*fy}
}

func (t *TexF) Sample(u, v float64) float64 {
	x := u*float64(t.W) - 0.5
	y := v*float64(t.H) - 0.5
	x0 := math.Floor(x)
	y0 := math.Floor(y)
	fx, fy := x-x0, y-y0
	ix, iy := int(x0), int(y0)
	get := func(i, j int) float64 {
		i %= t.W
		if i < 0 {
			i += t.W
		}
		if j < 0 {
			j = 0
		}
		if j >= t.H {
			j = t.H - 1
		}
		return float64(t.Pix[j*t.W+i])
	}
	a, b, c, d := get(ix, iy), get(ix+1, iy), get(ix, iy+1), get(ix+1, iy+1)
	return mix(mix(a, b, fx), mix(c, d, fx), fy)
}

// buildNightLights synthesises a city-lights map from the city list: a bright core per
// city, satellite towns, and a sparse scatter of small settlements/roads on land.
func buildNightLights(W, H int) *TexF {
	t := &TexF{W: W, H: H, Pix: make([]float32, W*H)}
	kmPerDeg := 111.32
	splat := func(lat, lon, rKm, inten float64) {
		latSpan := 3 * rKm / kmPerDeg
		cl := math.Cos(lat * deg)
		if cl < 0.05 {
			cl = 0.05
		}
		lonSpan := latSpan / cl
		y0 := int((90 - (lat + latSpan)) / 180 * float64(H))
		y1 := int((90 - (lat - latSpan)) / 180 * float64(H))
		x0 := int((lon - lonSpan + 180) / 360 * float64(W))
		x1 := int((lon + lonSpan + 180) / 360 * float64(W))
		for y := y0; y <= y1; y++ {
			if y < 0 || y >= H {
				continue
			}
			plat := 90 - (float64(y)+0.5)/float64(H)*180
			for x := x0; x <= x1; x++ {
				plon := (float64(x)+0.5)/float64(W)*360 - 180
				dy := (plat - lat) * kmPerDeg
				dx := (plon - lon) * kmPerDeg * cl
				d2 := (dx*dx + dy*dy) / (rKm * rKm)
				if d2 > 9 {
					continue
				}
				xi := ((x % W) + W) % W
				t.Pix[y*W+xi] += float32(inten * math.Exp(-d2))
			}
		}
	}
	s := uint32(424242)
	rnd := func() float64 {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		return float64(s) / 4294967296.0
	}
	minR := 180.0 / float64(H) * kmPerDeg * 0.7
	for _, c := range Cities {
		r := 9 * math.Sqrt(c.Pop)
		splat(c.Lat, c.Lon, math.Max(r, minR), 1.4)
		// satellite towns
		n := int(10 * math.Pow(c.Pop, 0.7))
		for i := 0; i < n; i++ {
			ang := rnd() * 2 * math.Pi
			dist := r * (1 + 5*math.Pow(rnd(), 1.5))
			la := c.Lat + dist*math.Sin(ang)/kmPerDeg
			lo := c.Lon + dist*math.Cos(ang)/(kmPerDeg*math.Max(0.1, math.Cos(c.Lat*deg)))
			splat(la, lo, math.Max(minR, 3+6*rnd()), 0.35+0.4*rnd())
		}
		// regional scatter (towns, highways)
		n = int(60 * math.Pow(c.Pop, 0.6))
		for i := 0; i < n; i++ {
			ang := rnd() * 2 * math.Pi
			dist := r + 700*math.Pow(rnd(), 1.8)
			la := c.Lat + dist*math.Sin(ang)/kmPerDeg
			lo := c.Lon + dist*math.Cos(ang)/(kmPerDeg*math.Max(0.1, math.Cos(c.Lat*deg)))
			splat(la, lo, minR, 0.08+0.2*rnd()*rnd())
		}
	}
	// mask to land
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			u := (float64(x) + 0.5) / float64(W)
			v := (float64(y) + 0.5) / float64(H)
			l := earthLand.Sample(u, v)
			p := t.Pix[y*W+x] * float32(clamp(l*1.3, 0, 1))
			if p > 2 {
				p = 2
			}
			t.Pix[y*W+x] = p
		}
	}
	return t
}
