package main

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
)

// The ring map: a coarse land-use image of the wider city (default 20 km
// square, 10 m pixels) used for the distant ground around the detailed
// centre. Each pixel is one byte: the low nibble is the ground class
// (osmcity.go gc* constants), the high nibble the share of the pixel covered
// by buildings (0-15).

const ringRes = 10.0

// ground classes (keep in sync with osmcity.go)
const (
	gcPaved = iota
	gcWater
	gcPark
	gcGrass
	gcWood
	gcPitch
	gcCemetery
	gcRailway
	gcParking
	gcPlaza
	gcSand
	gcBuild
	gcRoad
	gcWalk
	gcRail
	gcGarden
)

func ringMap(p place, pbfPath, dst string, rkm float64) error {
	q := p
	q.r = rkm
	els, err := loadPBF(pbfPath, q)
	if err != nil {
		return err
	}
	cl := math.Cos(p.lat * math.Pi / 180)
	proj := func(g ll) pt {
		return pt{(g.Lon - p.lon) * math.Pi / 180 * earthR * cl, (g.Lat - p.lat) * math.Pi / 180 * earthR}
	}
	half := rkm * 1000
	n := int(2 * half / ringRes)
	const sub = 4
	ns := n * sub
	sres := ringRes / sub
	cls := make([]uint8, n*n)
	bbits := make([]uint64, (ns*ns+63)/64)
	rbits := make([]uint64, (ns*ns+63)/64)
	set := func(b []uint64, k int) { b[k>>6] |= 1 << (k & 63) }

	fill := func(rings [][]pt, res float64, nn int, f func(k int)) {
		y0, y1 := math.Inf(1), math.Inf(-1)
		for _, r := range rings {
			for _, v := range r {
				y0, y1 = math.Min(y0, v.y), math.Max(y1, v.y)
			}
		}
		j0 := int(math.Max(0, math.Floor((y0+half)/res)))
		j1 := int(math.Min(float64(nn-1), math.Ceil((y1+half)/res)))
		var xs []float64
		for j := j0; j <= j1; j++ {
			y := -half + (float64(j)+0.5)*res
			xs = xs[:0]
			for _, r := range rings {
				for i, k := 0, len(r)-1; i < len(r); k, i = i, i+1 {
					a, b := r[i], r[k]
					if (a.y > y) != (b.y > y) {
						xs = append(xs, a.x+(y-a.y)*(b.x-a.x)/(b.y-a.y))
					}
				}
			}
			for i := 1; i < len(xs); i++ {
				for k := i; k > 0 && xs[k-1] > xs[k]; k-- {
					xs[k-1], xs[k] = xs[k], xs[k-1]
				}
			}
			for k := 0; k+1 < len(xs); k += 2 {
				i0 := int(math.Max(0, math.Ceil((xs[k]+half)/res-0.5)))
				i1 := int(math.Min(float64(nn-1), math.Floor((xs[k+1]+half)/res-0.5)))
				for i := i0; i <= i1; i++ {
					f(j*nn + i)
				}
			}
		}
	}
	stroke := func(a, b pt, w float64) {
		x0, x1 := math.Min(a.x, b.x)-w, math.Max(a.x, b.x)+w
		y0, y1 := math.Min(a.y, b.y)-w, math.Max(a.y, b.y)+w
		i0, i1 := max(int((x0+half)/sres), 0), min(int((x1+half)/sres), ns-1)
		j0, j1 := max(int((y0+half)/sres), 0), min(int((y1+half)/sres), ns-1)
		ex, ey := b.x-a.x, b.y-a.y
		l2 := ex*ex + ey*ey
		for j := j0; j <= j1; j++ {
			y := -half + (float64(j)+0.5)*sres
			for i := i0; i <= i1; i++ {
				x := -half + (float64(i)+0.5)*sres
				t := 0.0
				if l2 > 0 {
					t = math.Max(0, math.Min(1, ((x-a.x)*ex+(y-a.y)*ey)/l2))
				}
				if math.Hypot(x-a.x-ex*t, y-a.y-ey*t) < w {
					set(rbits, j*ns+i)
				}
			}
		}
	}
	areaCls := []uint8{0, gcWater, gcPark, gcGrass, gcWood, gcPitch, gcCemetery, gcRailway, gcParking, gcPlaza, gcSand, gcPaved, gcPlaza, gcGarden}
	ringsOf := func(e *elem) [][]pt {
		if e.Type == "way" {
			if len(e.Geometry) < 4 {
				return nil
			}
			r := make([]pt, len(e.Geometry))
			for i, g := range e.Geometry {
				r[i] = proj(g)
			}
			return [][]pt{r}
		}
		var segs [][]pt
		for _, m := range e.Members {
			s := make([]pt, len(m.Geometry))
			for i, g := range m.Geometry {
				s[i] = proj(g)
			}
			if len(s) > 1 {
				segs = append(segs, s)
			}
		}
		return assemble(segs)
	}
	// areas: large first, water last
	type ar struct {
		rings [][]pt
		c     uint8
		a     float64
	}
	var areas []ar
	nb := 0
	for i := range els {
		e := &els[i]
		t := e.Tags
		if t == nil || e.Type == "node" {
			continue
		}
		_, isB := t["building"]
		_, isP := t["building:part"]
		if isB && !isP {
			if rs := ringsOf(e); rs != nil {
				fill(rs, sres, ns, func(k int) { set(bbits, k) })
				nb++
			}
			continue
		}
		if hw, ok := t["highway"]; ok && e.Type == "way" && t["area"] != "yes" && t["tunnel"] != "yes" {
			c, w := roadClass(hw)
			if c == 0 || c >= rFootway {
				continue
			}
			for k := 0; k+1 < len(e.Geometry); k++ {
				stroke(proj(e.Geometry[k]), proj(e.Geometry[k+1]), w/2+1)
			}
			continue
		}
		if c := areaClass(t); c != 0 && int(c) < len(areaCls) {
			if rs := ringsOf(e); rs != nil {
				areas = append(areas, ar{rs, areaCls[c], ringArea(rs)})
			}
		}
	}
	for pass := 0; pass < 2; pass++ {
		// big ones first
		for i := 1; i < len(areas); i++ {
			for k := i; k > 0 && areas[k-1].a < areas[k].a; k-- {
				areas[k-1], areas[k] = areas[k], areas[k-1]
			}
		}
		for _, a := range areas {
			if (a.c == gcWater) != (pass == 1) {
				continue
			}
			c := a.c
			fill(a.rings, ringRes, n, func(k int) { cls[k] = c })
		}
	}
	img := image.NewGray(image.Rect(0, 0, n, n))
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			bc, rc := 0, 0
			for sj := 0; sj < sub; sj++ {
				for si := 0; si < sub; si++ {
					k := (j*sub+sj)*ns + i*sub + si
					if bbits[k>>6]&(1<<(k&63)) != 0 {
						bc++
					} else if rbits[k>>6]&(1<<(k&63)) != 0 {
						rc++
					}
				}
			}
			c := cls[j*n+i]
			if rc*4 >= sub*sub && c != gcWater {
				c = gcRoad
			}
			bf := bc * 15 / (sub * sub)
			// image rows run north to south
			img.Pix[(n-1-j)*n+i] = uint8(bf<<4) | c
		}
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(f, img); err != nil {
		return err
	}
	f.Close()
	st, _ := os.Stat(dst)
	fmt.Printf("%s: ring map %dx%d (%d buildings) -> %s (%.0f kB)\n", p.name, n, n, nb, dst, float64(st.Size())/1024)
	return nil
}
