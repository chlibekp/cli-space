package main

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"strings"
	"sync"
)

// ---------------------------------------------------------------------------
// Real cities from OpenStreetMap.
//
// The centres of a few cities are built from real map data (made by
// cmd/osmfetch): every building footprint with its height and roof shape,
// streets, railways, rivers, parks and individual trees. Buildings are traced
// as extruded polygons with hipped, mansard or domed roofs; the ground is a
// prefiltered top-down map (with roofs and night lighting in its coarser
// levels), so streets stay clean at any distance. Outside the mapped square
// the procedural city carries on.
//
// Map data © OpenStreetMap contributors, ODbL 1.0.

//go:embed assets/cities
var cityFS embed.FS

type o2 struct{ x, y float64 }

type oBld struct {
	rings          [][]o2
	cum            [][]float64 // running edge length per ring
	x0, y0, x1, y1 float64
	z0, z1, eave   float64
	slope          float64 // roof rise per metre in from the edge (pitched)
	dmax           float64 // inset of the ridge (domes)
	roof, kind     uint8
	wall, roofC    Col
	fh             float64
	seed           uint32
	glass, flood   bool
	lit            float64 // share of lit windows at night
	wallNo         bool    // only the roof surface (e.g. sloping tower legs)
	lattice        bool    // open steelwork
	dx, dy         float64 // skillion: downslope direction
	p0, p1         float64 // skillion: footprint extent along it
}

type oSeg struct {
	ax, ay, bx, by float64
	hw             float64
	along          float64 // distance along the road at a
	class          uint8
}

type oTree struct{ x, y, z, r float64 }

type oLamp struct{ x, y float64 }

// ground classes
const (
	gcPaved uint8 = iota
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

// OSM classes (as written by cmd/osmfetch)
const (
	rMotorway = iota + 1
	rPrimary
	rSecondary
	rTertiary
	rResidential
	rService
	rPedestrian
	rFootway
	rCycleway
	rSteps
	rRail
	rTram
)

const (
	bGeneric = iota
	bHouse
	bApartments
	bCommercial
	bIndustrial
	bChurch
	bCivic
	bGlass
	bRoof
	bHistoric
)

type cityStyle struct {
	walls    []Col
	flat     []Col
	tile     Col
	defH     float64
	pitch    float64 // share of untagged buildings with pitched roofs
	mansard  bool
	lamp     Col
	litShare float64
}

var cityStyles = map[string]cityStyle{
	"london": {
		walls: []Col{RGB(0.42, 0.24, 0.16), RGB(0.55, 0.5, 0.42), RGB(0.62, 0.6, 0.55), RGB(0.36, 0.22, 0.15), RGB(0.5, 0.45, 0.38), RGB(0.3, 0.3, 0.32)},
		flat:  []Col{RGB(0.2, 0.2, 0.21), RGB(0.28, 0.27, 0.26), RGB(0.16, 0.16, 0.17)},
		tile:  RGB(0.15, 0.16, 0.18), defH: 15, pitch: 0.35, lamp: RGB(1, 0.82, 0.6), litShare: 0.17,
	},
	"paris": {
		walls: []Col{RGB(0.66, 0.6, 0.5), RGB(0.7, 0.64, 0.54), RGB(0.62, 0.57, 0.48), RGB(0.6, 0.58, 0.54)},
		flat:  []Col{RGB(0.3, 0.32, 0.34), RGB(0.26, 0.27, 0.28)},
		tile:  RGB(0.3, 0.33, 0.36), defH: 19, pitch: 0.9, mansard: true, lamp: RGB(1, 0.72, 0.42), litShare: 0.2,
	},
	"newyork": {
		walls: []Col{RGB(0.4, 0.22, 0.15), RGB(0.5, 0.47, 0.42), RGB(0.32, 0.3, 0.3), RGB(0.6, 0.56, 0.48), RGB(0.28, 0.2, 0.16)},
		flat:  []Col{RGB(0.18, 0.18, 0.19), RGB(0.26, 0.26, 0.26), RGB(0.34, 0.33, 0.31)},
		tile:  RGB(0.16, 0.16, 0.17), defH: 26, pitch: 0.05, lamp: RGB(1, 0.78, 0.5), litShare: 0.2,
	},
	"prague": {
		walls: []Col{RGB(0.72, 0.62, 0.44), RGB(0.68, 0.66, 0.6), RGB(0.7, 0.55, 0.45), RGB(0.6, 0.64, 0.58), RGB(0.74, 0.7, 0.6), RGB(0.66, 0.5, 0.4)},
		flat:  []Col{RGB(0.24, 0.24, 0.25)},
		tile:  RGB(0.42, 0.17, 0.1), defH: 16, pitch: 0.9, lamp: RGB(1, 0.7, 0.4), litShare: 0.17,
	},
	"tokyo": {
		walls: []Col{RGB(0.62, 0.62, 0.6), RGB(0.5, 0.5, 0.5), RGB(0.7, 0.68, 0.62), RGB(0.42, 0.44, 0.46)},
		flat:  []Col{RGB(0.3, 0.3, 0.3), RGB(0.4, 0.4, 0.39)},
		tile:  RGB(0.2, 0.22, 0.25), defH: 14, pitch: 0.15, lamp: RGB(0.95, 0.95, 1), litShare: 0.45,
	},
	"sanfrancisco": {
		walls: []Col{RGB(0.7, 0.68, 0.62), RGB(0.6, 0.6, 0.6), RGB(0.68, 0.6, 0.5), RGB(0.5, 0.55, 0.6)},
		flat:  []Col{RGB(0.3, 0.3, 0.3), RGB(0.24, 0.24, 0.25)},
		tile:  RGB(0.22, 0.22, 0.24), defH: 14, pitch: 0.2, lamp: RGB(1, 0.75, 0.45), litShare: 0.35,
	},
}

type osmCity struct {
	key        string
	name       string
	lat0, lon0 float64
	half       float64
	st         cityStyle
	bld        []oBld
	segs       []oSeg
	trees      []oTree
	lamps      []oLamp
	maxH       float64
	cs         float64 // grid cell (m)
	gx0, gy0   float64
	gn         int
	cellB      [][]int32
	cellS      [][]int32
	cellT      [][]int32
	cellL      [][]int32
	cellH      []float32
	res        float64 // ground map resolution (m)
	rx0, ry0   float64
	rn         int
	cls        []uint8
	mips       []gMip
	ring       []gMip  // the wider city, coarse
	ringCls    []uint8 // class | building share << 4
	ringHalf   float64
	mx         [6]float64 // pattern -> city (affine), set per frame
	imx        [6]float64 // city -> pattern
	rot, ref   float64
}

// a ground map level: albedo and night emission, sqrt encoded
type gMip struct {
	n        int
	res      float64
	alb, emi []uint8
}

var decA, decE [256]float32

func init() {
	for i := range decA {
		f := float32(i) / 255
		decA[i] = f * f
		decE[i] = f * f * 4
	}
}

func encA(v float64) uint8 { return uint8(math.Sqrt(clamp(v, 0, 1))*255 + 0.5) }
func encE(v float64) uint8 { return uint8(math.Sqrt(clamp(v/4, 0, 1))*255 + 0.5) }

// city files: assets/cities/<key>.osm.gz
type cityEntry struct {
	key      string
	lat, lon float64
	half     float64
}

var (
	cityIndex     []cityEntry
	cityIndexOnce sync.Once
	cityMu        sync.Mutex
	cityLoaded    = map[string]*osmCity{}
)

func osmCities() []cityEntry {
	cityIndexOnce.Do(func() {
		ents, _ := cityFS.ReadDir("assets/cities")
		for _, e := range ents {
			if !strings.HasSuffix(e.Name(), ".osm.gz") {
				continue
			}
			key := strings.TrimSuffix(e.Name(), ".osm.gz")
			r, err := cityReader(key)
			if err != nil {
				continue
			}
			var hdr [6]byte
			io.ReadFull(r, hdr[:])
			var v [3]float64
			binary.Read(r, binary.LittleEndian, &v)
			cityIndex = append(cityIndex, cityEntry{key, v[0], v[1], v[2]})
		}
	})
	return cityIndex
}

func cityReader(key string) (io.Reader, error) {
	f, err := cityFS.Open("assets/cities/" + key + ".osm.gz")
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return zr, nil
}

// nearOSMCity returns the mapped city within reach of a place, loading it on
// first use.
func nearOSMCity(lat, lon, reach float64) *osmCity {
	for _, e := range osmCities() {
		dy := (lat - e.lat) * 111195
		dx := angWrap(lon-e.lon) * 111195 * math.Cos(lat*deg)
		if r := max(e.half, 10000) + reach; math.Abs(dx) < r && math.Abs(dy) < r {
			return loadOSMCity(e.key)
		}
	}
	return nil
}

// osmSync makes loadOSMCity block (screenshots); in play a city loads in the
// background and appears when it is ready.
var osmSync bool

var cityLoading = map[string]bool{}

func loadOSMCity(key string) *osmCity {
	cityMu.Lock()
	if c, ok := cityLoaded[key]; ok {
		cityMu.Unlock()
		return c
	}
	if cityLoading[key] {
		cityMu.Unlock()
		return nil
	}
	cityLoading[key] = true
	cityMu.Unlock()
	load := func() *osmCity {
		c, _ := parseOSMCity(key)
		cityMu.Lock()
		defer cityMu.Unlock()
		// keep one city in memory
		for k := range cityLoaded {
			delete(cityLoaded, k)
		}
		cityLoaded[key] = c
		delete(cityLoading, key)
		return c
	}
	if osmSync {
		return load()
	}
	go load()
	return nil
}

func parseOSMCity(key string) (*osmCity, error) {
	zr, err := cityReader(key)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(raw, []byte("OSMC2\n")) {
		return nil, errors.New("bad city file")
	}
	br := bytes.NewReader(raw[6:])
	var hdr [3]float64
	binary.Read(br, binary.LittleEndian, &hdr)
	c := &osmCity{key: key, lat0: hdr[0], lon0: hdr[1], half: hdr[2]}
	st, ok := cityStyles[key]
	if !ok {
		st = cityStyles["london"]
	}
	c.st = st
	u := func() uint64 { v, _ := binary.ReadUvarint(br); return v }
	b1 := func() uint8 { v, _ := br.ReadByte(); return v }
	pts := func() []o2 {
		n := int(u())
		ps := make([]o2, n)
		var x, y int64
		for i := range ps {
			dx, _ := binary.ReadVarint(br)
			dy, _ := binary.ReadVarint(br)
			x += dx
			y += dy
			ps[i] = o2{float64(x) / 10, float64(y) / 10}
		}
		return ps
	}
	type rawB struct {
		kind, roof, mat, flags uint8
		h, minH, roofH         float64
		levels                 int
		roofDir                float64
		col, rcol              Col
		rings                  [][]o2
	}
	nb := int(u())
	bs := make([]rawB, nb)
	for i := range bs {
		b := &bs[i]
		b.kind, b.roof, b.mat, b.flags = b1(), b1(), b1(), b1()
		b.h = float64(u()) / 10
		b.minH = float64(u()) / 10
		b.roofH = float64(u()) / 10
		b.levels = int(u())
		b.roofDir = float64(u())
		if b.flags&1 != 0 {
			r, g, bb := float64(b1())/255, float64(b1())/255, float64(b1())/255
			b.col = RGB(r*r, g*g, bb*bb).Mul(0.85)
		}
		if b.flags&2 != 0 {
			r, g, bb := float64(b1())/255, float64(b1())/255, float64(b1())/255
			b.rcol = RGB(r*r, g*g, bb*bb).Mul(0.8)
		}
		nr := int(u())
		for k := 0; k < nr; k++ {
			if r := pts(); len(r) >= 3 {
				b.rings = append(b.rings, r)
			}
		}
	}
	type rawR struct {
		class uint8
		w     float64
		layer int8
		lit   bool
		pts   []o2
	}
	nr := int(u())
	rs := make([]rawR, nr)
	for i := range rs {
		r := &rs[i]
		r.class = b1()
		r.w = float64(b1()) / 4
		r.layer = int8(b1())
		r.lit = b1() != 0
		r.pts = pts()
	}
	na := int(u())
	as := make([]rawA, na)
	for i := range as {
		as[i].class = b1()
		n := int(u())
		for k := 0; k < n; k++ {
			if r := pts(); len(r) >= 3 {
				as[i].rings = append(as[i].rings, r)
			}
		}
	}
	treePts := pts()

	// buildings
	for i := range bs {
		rb := &bs[i]
		if len(rb.rings) == 0 {
			continue
		}
		var b oBld
		b.rings = rb.rings
		b.x0, b.y0, b.x1, b.y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, r := range b.rings {
			cum := make([]float64, len(r)+1)
			for k, p := range r {
				b.x0, b.y0 = min(b.x0, p.x), min(b.y0, p.y)
				b.x1, b.y1 = max(b.x1, p.x), max(b.y1, p.y)
				q := r[(k+1)%len(r)]
				cum[k+1] = cum[k] + math.Hypot(q.x-p.x, q.y-p.y)
			}
			b.cum = append(b.cum, cum)
		}
		cx, cy := (b.x0+b.x1)/2, (b.y0+b.y1)/2
		b.seed = hash3(int(cx*7), int(cy*7), 41)
		area := ringsArea(b.rings)
		hv := 0.8 + 0.4*hashf(b.seed>>3)
		h := rb.h
		if h <= 0 {
			switch rb.kind {
			case bHouse:
				h = 7.5 * hv
			case bApartments:
				h = max(12, st.defH) * hv
			case bCommercial:
				h = st.defH * 1.1 * hv
			case bIndustrial:
				h = 8 * hv
			case bChurch:
				h = 18 * hv
			case bCivic, bHistoric:
				h = max(16, st.defH) * hv
			case bRoof:
				h = 5
			default:
				h = st.defH * hv
			}
			if area < 25 {
				h = 3
			} else if area < 80 {
				h = min(h, 7)
			}
		}
		b.z1 = h
		b.z0 = min(rb.minH, h-0.5)
		if rb.kind == bRoof && rb.minH == 0 {
			b.z0 = max(0, h-1)
		}
		b.kind = rb.kind
		// roof
		b.roof = rb.roof
		b.eave = h
		inr := inradius(b.rings, b.x0, b.y0, b.x1, b.y1)
		b.dmax = inr
		untagged := rb.h <= 0 || rb.levels > 0 && rb.roof == 0
		if b.roof == 0 && untagged && rb.kind != bRoof && rb.kind != bIndustrial && area < 6000 {
			if st.mansard && h > 12 {
				b.roof = 7 // mansard: steep band, flat top
			} else if hashf(b.seed>>9) < st.pitch || rb.kind == bHouse {
				b.roof = 2
			}
		}
		switch b.roof {
		case 1, 2, 3, 6:
			rh := rb.roofH
			if rh <= 0 {
				rh = min(inr*0.75, 6)
				if b.roof == 6 || b.roof == 3 {
					rh = min(inr*1.4, 25)
				}
			}
			rh = min(rh, h-b.z0-1)
			if rh > 0.3 && inr > 0.5 {
				b.eave = h - rh
				b.slope = rh / inr
			} else {
				b.roof = 0
			}
		case 4:
			rh := rb.roofH
			if rh <= 0 {
				rh = min(inr, h*0.4)
			}
			b.eave = h - rh
		case 5:
			rh := rb.roofH
			if rh <= 0 {
				rh = min(3, h-b.z0-0.5)
			}
			rh = min(rh, h-b.z0)
			b.eave = h - rh
			b.dx, b.dy = math.Sin(rb.roofDir*deg), math.Cos(rb.roofDir*deg)
			b.p0, b.p1 = math.Inf(1), math.Inf(-1)
			for _, p := range b.rings[0] {
				q := p.x*b.dx + p.y*b.dy
				b.p0, b.p1 = min(b.p0, q), max(b.p1, q)
			}
			if b.p1-b.p0 < 0.1 || rh < 0.2 {
				b.roof = 0
				b.eave = h
			}
		case 7:
			b.eave = h - 4
			b.slope = 1.6
		default:
			b.roof = 0
		}
		// materials
		b.wall = st.walls[(b.seed>>5)%uint32(len(st.walls))].Mul(0.85 + 0.3*hashf(b.seed>>11))
		switch rb.mat {
		case 1:
			b.glass = true
		case 2:
			b.wall = RGB(0.4, 0.22, 0.15).Mul(0.85 + 0.3*hashf(b.seed>>11))
		case 3:
			b.wall = RGB(0.62, 0.58, 0.5)
		case 4:
			b.wall = RGB(0.5, 0.5, 0.48)
		case 6:
			b.wall = RGB(0.72, 0.7, 0.64)
		}
		if rb.flags&1 != 0 {
			b.wall = rb.col
		}
		b.roofC = st.flat[(b.seed>>13)%uint32(len(st.flat))]
		if b.roof != 0 {
			b.roofC = st.tile.Mul(0.85 + 0.3*hashf(b.seed>>15))
		}
		if b.roof == 4 {
			b.roofC = RGB(0.2, 0.36, 0.3) // copper
			if hashf(b.seed>>17) < 0.5 {
				b.roofC = RGB(0.32, 0.33, 0.35) // lead
			}
		}
		if rb.flags&2 != 0 {
			b.roofC = rb.rcol
		}
		tall := h > 60
		if tall && (rb.kind == bCommercial || rb.kind == bGeneric || rb.kind == bApartments) && hashf(b.seed>>19) < 0.8 {
			b.glass = true
		}
		b.fh = 3.3
		switch rb.kind {
		case bHouse:
			b.fh = 2.9
		case bCommercial:
			b.fh = 3.8
		case bChurch, bCivic, bHistoric:
			b.fh = 4.6
		}
		if rb.levels > 0 {
			b.fh = clamp((b.eave-b.z0)/float64(rb.levels), 2.6, 6)
		}
		if b.glass {
			b.fh = 3.9
		}
		b.wallNo = rb.flags&8 != 0
		b.lattice = rb.flags&16 != 0
		b.flood = (rb.kind == bChurch || rb.kind == bCivic || rb.kind == bHistoric) && area > 300
		b.lit = st.litShare * (0.6 + 0.8*hashf(b.seed>>21))
		if b.glass {
			b.lit *= 0.6 // offices are emptier at night
		}
		if rb.kind == bIndustrial || rb.kind == bRoof {
			b.lit = 0.05
		}
		c.bld = append(c.bld, b)
		c.maxH = max(c.maxH, b.z1)
	}

	// roads -> segments and lamps
	for _, r := range rs {
		if r.layer < 0 {
			continue
		}
		along := 0.0
		next := 0.0
		side := 1.0
		for k := 0; k+1 < len(r.pts); k++ {
			a, b := r.pts[k], r.pts[k+1]
			l := math.Hypot(b.x-a.x, b.y-a.y)
			if l < 0.01 {
				continue
			}
			c.segs = append(c.segs, oSeg{a.x, a.y, b.x, b.y, r.w / 2, along, r.class})
			if r.lit && (r.class <= rResidential || r.class == rPedestrian) {
				sp := 30.0
				if r.class == rPedestrian {
					sp = 22
				}
				for next < along+l {
					f := (next - along) / l
					px, py := a.x+(b.x-a.x)*f, a.y+(b.y-a.y)*f
					nx, ny := -(b.y-a.y)/l, (b.x-a.x)/l
					off := r.w/2 + 0.6
					if r.class == rPedestrian {
						off = r.w / 2 * 0.8
					}
					if r.w >= 12 {
						c.lamps = append(c.lamps, oLamp{px + nx*off, py + ny*off}, oLamp{px - nx*off, py - ny*off})
					} else {
						c.lamps = append(c.lamps, oLamp{px + nx*off*side, py + ny*off*side})
						side = -side
					}
					next += sp
				}
			}
			along += l
		}
	}
	for _, p := range treePts {
		hs := hash3(int(p.x*10), int(p.y*10), 3)
		r := 2.5 + 2.5*hashf(hs)
		c.trees = append(c.trees, oTree{p.x, p.y, r + 2 + 3*hashf(hs>>8), r})
	}

	// ground map
	c.res = 2
	if c.half > 2600 {
		c.res = 2.5
	}
	m := c.half + 150
	c.rx0, c.ry0 = -m, -m
	c.rn = int(2 * m / c.res)
	c.rasterize(as)
	// trees in parks and woods
	{
		const sp = 9.0
		for y := -m; y < m; y += sp {
			for x := -m; x < m; x += sp {
				hs := hash3(int(x*3), int(y*3), 19)
				px, py := x+sp*hashf(hs), y+sp*hashf(hs>>8)
				p := 0.0
				switch c.classAt(px, py) {
				case gcPark:
					p = 0.4
				case gcWood:
					p = 0.9
				case gcCemetery:
					p = 0.35
				case gcGrass:
					p = 0.06
				}
				if hashf(hs>>16) < p {
					r := 3 + 3.5*hashf(hs>>20)
					c.trees = append(c.trees, oTree{px, py, r + 2 + 4*hashf(hs>>4), r})
				}
			}
		}
	}
	c.buildMips()
	c.loadRing()
	c.buildGrid()
	return c, nil
}

func ringsArea(rs [][]o2) float64 {
	a := 0.0
	for k, r := range rs {
		s := 0.0
		for i := range r {
			j := (i + 1) % len(r)
			s += r[i].x*r[j].y - r[j].x*r[i].y
		}
		if k == 0 {
			a += math.Abs(s) / 2
		} else {
			a -= math.Abs(s) / 2
		}
	}
	return math.Abs(a)
}

func inRings(rs [][]o2, x, y float64) bool {
	in := false
	for _, r := range rs {
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			a, b := r[i], r[j]
			if (a.y > y) != (b.y > y) && x < (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x {
				in = !in
			}
		}
	}
	return in
}

// edgeDist: distance to the nearest edge and the direction away from it.
func edgeDist(rs [][]o2, x, y float64) (d, gx, gy float64) {
	d2 := math.Inf(1)
	var bx, by float64
	for _, r := range rs {
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			a, b := r[j], r[i]
			ex, ey := b.x-a.x, b.y-a.y
			l2 := ex*ex + ey*ey
			t := 0.0
			if l2 > 0 {
				t = clamp(((x-a.x)*ex+(y-a.y)*ey)/l2, 0, 1)
			}
			dx, dy := x-(a.x+ex*t), y-(a.y+ey*t)
			if dd := dx*dx + dy*dy; dd < d2 {
				d2, bx, by = dd, dx, dy
			}
		}
	}
	d = math.Sqrt(d2)
	if d > 1e-6 {
		gx, gy = bx/d, by/d
	}
	return
}

// ringsDist tells in one pass over the edges whether (x, y) is inside the
// rings (as inRings) and how far it is from the nearest edge (as edgeDist).
func ringsDist(rs [][]o2, x, y float64) (in bool, d float64) {
	d2 := math.Inf(1)
	for _, r := range rs {
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			a, b := r[i], r[j]
			if (a.y > y) != (b.y > y) && x < (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x {
				in = !in
			}
			ex, ey := a.x-b.x, a.y-b.y
			l2 := ex*ex + ey*ey
			t := 0.0
			if l2 > 0 {
				t = clamp(((x-b.x)*ex+(y-b.y)*ey)/l2, 0, 1)
			}
			dx, dy := x-(b.x+ex*t), y-(b.y+ey*t)
			d2 = min(d2, dx*dx+dy*dy)
		}
	}
	return in, math.Sqrt(d2)
}

func inradius(rs [][]o2, x0, y0, x1, y1 float64) float64 {
	best := 0.0
	n := 10
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			x := x0 + (x1-x0)*(float64(i)+0.5)/float64(n)
			y := y0 + (y1-y0)*(float64(j)+0.5)/float64(n)
			if inRings(rs, x, y) {
				d, _, _ := edgeDist(rs, x, y)
				best = max(best, d)
			}
		}
	}
	return max(best, 0.5)
}

// osmPixAng is the camera's pixel angle (lattice filtering).
var osmPixAng = 0.001

// solid: alpha test of open steelwork at a point; (ax, ay) is the
// horizontal direction along the face. Far away the lattice is drawn solid.
func (b *oBld) solid(x, y, z, t, ax, ay float64) bool {
	if t*osmPixAng > 0.9 {
		return true
	}
	l := math.Hypot(ax, ay)
	if l < 1e-9 {
		ax, ay, l = 1, 1, math.Sqrt2
	}
	s := (x*ax + y*ay) / l
	const p = 4.2
	w := 0.14
	fr := func(v float64) float64 { v = v / p; return v - math.Floor(v) }
	in := func(f float64) bool { return f < w || f > 1-w }
	return in(fr(z)) || in(fr(s+z)) || in(fr(s-z)) || in(fr(s*0.5))
}

// roofIn: whether (x, y) is inside the footprint and the roof height there
// (roofAt without the gradient, and with one pass over the edges).
func (b *oBld) roofIn(x, y float64) (h float64, in bool) {
	switch b.roof {
	case 0:
		return b.z1, inRings(b.rings, x, y)
	case 5:
		h, _, _ = b.roofAt(x, y)
		return h, inRings(b.rings, x, y)
	}
	in, d := ringsDist(b.rings, x, y)
	return b.roofD(d), in
}

// roofH: the roof height at (x, y), without the gradient.
func (b *oBld) roofH(x, y float64) float64 {
	switch b.roof {
	case 0, 5:
		h, _, _ := b.roofAt(x, y)
		return h
	}
	d, _, _ := edgeDist(b.rings, x, y)
	return b.roofD(d)
}

// roofD: the height of a hipped or domed roof at distance d from the eaves.
func (b *oBld) roofD(d float64) float64 {
	if b.roof == 4 {
		f := clamp(d/b.dmax, 0, 1)
		return b.eave + (b.z1-b.eave)*math.Sqrt(max(1e-4, 1-(1-f)*(1-f)))
	}
	return min(b.eave+b.slope*d, b.z1)
}

// roofAt: roof height over a point of the footprint and its gradient.
func (b *oBld) roofAt(x, y float64) (h, gx, gy float64) {
	switch b.roof {
	case 0:
		return b.z1, 0, 0
	case 5:
		f := (x*b.dx + y*b.dy - b.p0) / (b.p1 - b.p0)
		g := (b.z1 - b.eave) / (b.p1 - b.p0)
		return b.z1 - (b.z1-b.eave)*clamp(f, 0, 1), -b.dx * g, -b.dy * g
	case 4:
		d, ex, ey := edgeDist(b.rings, x, y)
		f := clamp(d/b.dmax, 0, 1)
		s := math.Sqrt(max(1e-4, 1-(1-f)*(1-f)))
		rh := b.z1 - b.eave
		g := rh * (1 - f) / s / b.dmax
		return b.eave + rh*s, ex * g, ey * g
	default:
		d, ex, ey := edgeDist(b.rings, x, y)
		h = b.eave + b.slope*d
		if h >= b.z1 {
			return b.z1, 0, 0
		}
		return h, ex * b.slope, ey * b.slope
	}
}

// ---------------------------------------------------------------------------
// ground map

func (c *osmCity) pix(x, y float64) (int, int) {
	return int((x - c.rx0) / c.res), int((y - c.ry0) / c.res)
}

func (c *osmCity) classAt(x, y float64) uint8 {
	i, j := c.pix(x, y)
	if i < 0 || j < 0 || i >= c.rn || j >= c.rn {
		return gcPaved
	}
	return c.cls[j*c.rn+i]
}

// fillRings calls f for every map pixel inside the polygon (even-odd).
func (c *osmCity) fillRings(rs [][]o2, f func(k int)) {
	y0, y1 := math.Inf(1), math.Inf(-1)
	for _, r := range rs {
		for _, p := range r {
			y0, y1 = min(y0, p.y), max(y1, p.y)
		}
	}
	j0 := int(max(0, math.Floor((y0-c.ry0)/c.res)))
	j1 := int(min(float64(c.rn-1), math.Ceil((y1-c.ry0)/c.res)))
	var xs []float64
	for j := j0; j <= j1; j++ {
		y := c.ry0 + (float64(j)+0.5)*c.res
		xs = xs[:0]
		for _, r := range rs {
			for i, k := 0, len(r)-1; i < len(r); k, i = i, i+1 {
				a, b := r[i], r[k]
				if (a.y > y) != (b.y > y) {
					xs = append(xs, a.x+(y-a.y)*(b.x-a.x)/(b.y-a.y))
				}
			}
		}
		sortF(xs)
		for k := 0; k+1 < len(xs); k += 2 {
			i0 := int(max(0, math.Ceil((xs[k]-c.rx0)/c.res-0.5)))
			i1 := int(min(float64(c.rn-1), math.Floor((xs[k+1]-c.rx0)/c.res-0.5)))
			for i := i0; i <= i1; i++ {
				f(j*c.rn + i)
			}
		}
	}
}

func sortF(a []float64) {
	for i := 1; i < len(a); i++ {
		v := a[i]
		j := i - 1
		for j >= 0 && a[j] > v {
			a[j+1] = a[j]
			j--
		}
		a[j+1] = v
	}
}

// thick line: f(k, d) for pixels within w of the segment (d = distance)
func (c *osmCity) strokeSeg(ax, ay, bx, by, w float64, f func(k int, d float64)) {
	x0, x1 := min(ax, bx)-w, max(ax, bx)+w
	y0, y1 := min(ay, by)-w, max(ay, by)+w
	i0, j0 := c.pix(x0, y0)
	i1, j1 := c.pix(x1, y1)
	i0, j0 = max(i0, 0), max(j0, 0)
	i1, j1 = min(i1, c.rn-1), min(j1, c.rn-1)
	ex, ey := bx-ax, by-ay
	l2 := ex*ex + ey*ey
	for j := j0; j <= j1; j++ {
		y := c.ry0 + (float64(j)+0.5)*c.res
		for i := i0; i <= i1; i++ {
			x := c.rx0 + (float64(i)+0.5)*c.res
			t := 0.0
			if l2 > 0 {
				t = clamp(((x-ax)*ex+(y-ay)*ey)/l2, 0, 1)
			}
			d := math.Hypot(x-ax-ex*t, y-ay-ey*t)
			if d < w {
				f(j*c.rn+i, d)
			}
		}
	}
}

var groundCols = map[uint8]Col{
	gcPaved:    RGB(0.2, 0.195, 0.19),
	gcWater:    RGB(0.02, 0.035, 0.04),
	gcPark:     RGB(0.07, 0.13, 0.045),
	gcGrass:    RGB(0.09, 0.15, 0.05),
	gcWood:     RGB(0.03, 0.07, 0.025),
	gcPitch:    RGB(0.08, 0.2, 0.06),
	gcCemetery: RGB(0.08, 0.12, 0.06),
	gcRailway:  RGB(0.2, 0.17, 0.14),
	gcParking:  RGB(0.1, 0.1, 0.105),
	gcPlaza:    RGB(0.34, 0.32, 0.29),
	gcSand:     RGB(0.45, 0.4, 0.3),
	gcRoad:     RGB(0.07, 0.07, 0.075),
	gcWalk:     RGB(0.3, 0.29, 0.27),
	gcRail:     RGB(0.16, 0.13, 0.11),
	gcGarden:   RGB(0.1, 0.125, 0.07),
}

type rawA struct {
	class uint8
	rings [][]o2
}

func (c *osmCity) rasterize(as []rawA) {
	n := c.rn * c.rn
	c.cls = make([]uint8, n)
	areaCls := []uint8{0, gcWater, gcPark, gcGrass, gcWood, gcPitch, gcCemetery, gcRailway, gcParking, gcPlaza, gcSand, gcPaved, gcPlaza, gcGarden}
	// largest first (sorted by the converter), water last so rivers win
	for pass := 0; pass < 2; pass++ {
		for _, a := range as {
			if int(a.class) >= len(areaCls) {
				continue
			}
			k := areaCls[a.class]
			if (k == gcWater) != (pass == 1) {
				continue
			}
			c.fillRings(a.rings, func(i int) { c.cls[i] = k })
		}
	}
	// footways, then pavements along roads, then carriageways, then rails
	for _, s := range c.segs {
		if s.class == rFootway || s.class == rCycleway || s.class == rSteps || s.class == rPedestrian {
			c.strokeSeg(s.ax, s.ay, s.bx, s.by, s.hw+0.5, func(i int, d float64) {
				if c.cls[i] != gcWater || s.class == rPedestrian {
					c.cls[i] = gcWalk
				}
			})
		}
	}
	for _, s := range c.segs {
		if s.class >= rMotorway && s.class <= rResidential {
			c.strokeSeg(s.ax, s.ay, s.bx, s.by, s.hw+2.8, func(i int, d float64) {
				if c.cls[i] != gcWater {
					c.cls[i] = gcWalk
				}
			})
		}
	}
	for _, s := range c.segs {
		if s.class >= rMotorway && s.class <= rService {
			c.strokeSeg(s.ax, s.ay, s.bx, s.by, s.hw+0.7, func(i int, d float64) { c.cls[i] = gcRoad })
		}
	}
	for _, s := range c.segs {
		if s.class == rRail || s.class == rTram {
			c.strokeSeg(s.ax, s.ay, s.bx, s.by, s.hw+0.5, func(i int, d float64) {
				if s.class == rRail || c.cls[i] != gcRoad {
					c.cls[i] = gcRail
				}
			})
		}
	}
	// footprints (the ground under buildings is never seen; mark it so the
	// far map can use roof colours there)
	for i := range c.bld {
		b := &c.bld[i]
		if b.z0 > 2 {
			continue
		}
		c.fillRings(b.rings, func(k int) { c.cls[k] = gcBuild })
	}
}

func (c *osmCity) buildMips() {
	n := c.rn
	// level 0: ground only (buildings are 3D), plus lamp pools
	alb := make([]float32, n*n*3)
	for k, cl := range c.cls {
		col := groundCols[cl]
		if cl == gcBuild {
			col = groundCols[gcPaved]
		}
		x := float64(k%n) + 0.5
		y := float64(k/n) + 0.5
		if cl == gcGarden {
			// lawns, patios and sheds behind the houses
			col = col.Lerp(groundCols[gcPaved], smoothstep(0.05, 0.45, Noise3(x*0.35, y*0.35, 2.2)))
		}
		v := 0.9 + 0.2*Noise3(x*0.11, y*0.11, 4.4)
		fv := float32(v)
		alb[k*3], alb[k*3+1], alb[k*3+2] = col.R*fv, col.G*fv, col.B*fv
	}
	pool := make([]float32, n*n)
	for _, l := range c.lamps {
		const r = 14.0
		i0, j0 := c.pix(l.x-r, l.y-r)
		i1, j1 := c.pix(l.x+r, l.y+r)
		for j := max(j0, 0); j <= min(j1, n-1); j++ {
			y := c.ry0 + (float64(j)+0.5)*c.res
			for i := max(i0, 0); i <= min(i1, n-1); i++ {
				x := c.rx0 + (float64(i)+0.5)*c.res
				d2 := (x-l.x)*(x-l.x) + (y-l.y)*(y-l.y)
				pool[j*n+i] += float32(math.Exp(-d2 / 60))
			}
		}
	}
	lamp := c.st.lamp
	l0 := gMip{n: n, res: c.res, alb: make([]uint8, n*n*3), emi: make([]uint8, n*n*3)}
	for k := 0; k < n*n; k++ {
		p := float64(pool[k])
		p = p / (1 + 0.4*p)
		for ch := 0; ch < 3; ch++ {
			a := float64(alb[k*3+ch])
			l0.alb[k*3+ch] = encA(a)
			l0.emi[k*3+ch] = encE(a * p * 2.4 * [3]float64{float64(lamp.R), float64(lamp.G), float64(lamp.B)}[ch])
		}
	}
	c.mips = []gMip{l0}
	// the far map: roofs, window glow, lamp heads
	emi := make([]float32, n*n*3)
	for k := 0; k < n*n; k++ {
		for ch := 0; ch < 3; ch++ {
			emi[k*3+ch] = decE[l0.emi[k*3+ch]]
		}
	}
	for i := range c.bld {
		b := &c.bld[i]
		rc := b.roofC.Lerp(b.wall, 0.15)
		glow := 0.02 * b.lit * clamp(b.z1/15, 0.5, 4)
		c.fillRings(b.rings, func(k int) {
			alb[k*3], alb[k*3+1], alb[k*3+2] = rc.R, rc.G, rc.B
			emi[k*3] += float32(glow)
			emi[k*3+1] += float32(glow * 0.8)
			emi[k*3+2] += float32(glow * 0.55)
		})
	}
	for _, l := range c.lamps {
		i, j := c.pix(l.x, l.y)
		if i >= 0 && j >= 0 && i < n && j < n {
			k := j*n + i
			e := 0.5 / (c.res * c.res)
			emi[k*3] += lamp.R * float32(e)
			emi[k*3+1] += lamp.G * float32(e)
			emi[k*3+2] += lamp.B * float32(e)
		}
	}
	for n > 8 {
		m := n / 2
		a2 := make([]float32, m*m*3)
		e2 := make([]float32, m*m*3)
		for j := 0; j < m; j++ {
			for i := 0; i < m; i++ {
				for ch := 0; ch < 3; ch++ {
					s, e := float32(0), float32(0)
					for dj := 0; dj < 2; dj++ {
						for di := 0; di < 2; di++ {
							k := ((2*j+dj)*n + 2*i + di) * 3
							s += alb[k+ch]
							e += emi[k+ch]
						}
					}
					a2[(j*m+i)*3+ch] = s / 4
					e2[(j*m+i)*3+ch] = e / 4
				}
			}
		}
		lv := gMip{n: m, res: c.mips[len(c.mips)-1].res * 2, alb: make([]uint8, m*m*3), emi: make([]uint8, m*m*3)}
		for k := range a2 {
			lv.alb[k] = encA(float64(a2[k]))
			lv.emi[k] = encE(float64(e2[k]))
		}
		c.mips = append(c.mips, lv)
		alb, emi, n = a2, e2, m
	}
}

// sample: bilinear lookup of a level at city coordinates
func (c *osmCity) sample(l int, x, y float64) (a, e Col) {
	return sampleMip(&c.mips[l], c.rx0, c.ry0, x, y)
}

func sampleMip(m *gMip, x0, y0, x, y float64) (a, e Col) {
	fx := (x-x0)/m.res - 0.5
	fy := (y-y0)/m.res - 0.5
	i0, j0 := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := fx-float64(i0), fy-float64(j0)
	var sa, se [3]float64
	for dj := 0; dj < 2; dj++ {
		for di := 0; di < 2; di++ {
			i := min(max(i0+di, 0), m.n-1)
			j := min(max(j0+dj, 0), m.n-1)
			w := (tx*float64(di) + (1-tx)*float64(1-di)) * (ty*float64(dj) + (1-ty)*float64(1-dj))
			k := (j*m.n + i) * 3
			for ch := 0; ch < 3; ch++ {
				sa[ch] += w * float64(decA[m.alb[k+ch]])
				se[ch] += w * float64(decE[m.emi[k+ch]])
			}
		}
	}
	return RGB(sa[0], sa[1], sa[2]), RGB(se[0], se[1], se[2])
}

// ---------------------------------------------------------------------------
// acceleration grid

func (c *osmCity) buildGrid() {
	c.cs = 24
	m := c.half + 300
	c.gx0, c.gy0 = -m, -m
	c.gn = int(2*m/c.cs) + 1
	nn := c.gn * c.gn
	c.cellB = make([][]int32, nn)
	c.cellS = make([][]int32, nn)
	c.cellT = make([][]int32, nn)
	c.cellL = make([][]int32, nn)
	c.cellH = make([]float32, nn)
	box := func(x0, y0, x1, y1 float64, f func(k int)) {
		i0 := max(int((x0-c.gx0)/c.cs), 0)
		j0 := max(int((y0-c.gy0)/c.cs), 0)
		i1 := min(int((x1-c.gx0)/c.cs), c.gn-1)
		j1 := min(int((y1-c.gy0)/c.cs), c.gn-1)
		for j := j0; j <= j1; j++ {
			for i := i0; i <= i1; i++ {
				f(j*c.gn + i)
			}
		}
	}
	for bi := range c.bld {
		b := &c.bld[bi]
		box(b.x0, b.y0, b.x1, b.y1, func(k int) {
			c.cellB[k] = append(c.cellB[k], int32(bi))
			c.cellH[k] = float32(max(float64(c.cellH[k]), b.z1))
		})
	}
	for ti, t := range c.trees {
		box(t.x-t.r, t.y-t.r, t.x+t.r, t.y+t.r, func(k int) {
			c.cellT[k] = append(c.cellT[k], int32(ti))
			c.cellH[k] = float32(max(float64(c.cellH[k]), t.z+t.r))
		})
	}
	for si, s := range c.segs {
		w := s.hw + 3.5
		box(min(s.ax, s.bx)-w, min(s.ay, s.by)-w, max(s.ax, s.bx)+w, max(s.ay, s.by)+w, func(k int) {
			c.cellS[k] = append(c.cellS[k], int32(si))
		})
	}
	for li, l := range c.lamps {
		box(l.x-1, l.y-1, l.x+1, l.y+1, func(k int) { c.cellL[k] = append(c.cellL[k], int32(li)) })
	}
}

func (c *osmCity) cell(x, y float64) int {
	i, j := int(math.Floor((x-c.gx0)/c.cs)), int(math.Floor((y-c.gy0)/c.cs))
	if i < 0 || j < 0 || i >= c.gn || j >= c.gn {
		return -1
	}
	return j*c.gn + i
}

// ---------------------------------------------------------------------------
// frame setup: the affine map between pattern coordinates and city metres

func (c *osmCity) setFrame(rot, ref float64) {
	c.rot, c.ref = rot, ref
	cR, sR := math.Cos(-rot), math.Sin(-rot)
	a := math.Cos(c.lat0*deg) / math.Cos(ref*deg)
	e0 := c.lon0 * deg * gEarthR * math.Cos(c.lat0*deg)
	n0 := c.lat0 * deg * gEarthR
	// e = a*(cR*X - sR*Y) - e0 ; n = sR*X + cR*Y - n0
	c.mx = [6]float64{a * cR, -a * sR, -e0, sR, cR, -n0}
	// inverse
	det := c.mx[0]*c.mx[4] - c.mx[1]*c.mx[3]
	i00, i01 := c.mx[4]/det, -c.mx[1]/det
	i10, i11 := -c.mx[3]/det, c.mx[0]/det
	c.imx = [6]float64{i00, i01, -(i00*c.mx[2] + i01*c.mx[5]), i10, i11, -(i10*c.mx[2] + i11*c.mx[5])}
}

func (c *osmCity) fwd(X, Y float64) (float64, float64) {
	return c.mx[0]*X + c.mx[1]*Y + c.mx[2], c.mx[3]*X + c.mx[4]*Y + c.mx[5]
}
func (c *osmCity) fwdV(X, Y float64) (float64, float64) {
	return c.mx[0]*X + c.mx[1]*Y, c.mx[3]*X + c.mx[4]*Y
}
func (c *osmCity) back(x, y float64) (float64, float64) {
	return c.imx[0]*x + c.imx[1]*y + c.imx[2], c.imx[3]*x + c.imx[4]*y + c.imx[5]
}

func (c *osmCity) covers(x, y float64) bool {
	return math.Abs(x) < c.half && math.Abs(y) < c.half
}

func (c *osmCity) en(lat, lon float64) (float64, float64) {
	return angWrap(lon-c.lon0) * deg * gEarthR * math.Cos(c.lat0*deg), (lat - c.lat0) * deg * gEarthR
}

// ---------------------------------------------------------------------------
// tracing

// hitBld intersects a ray (city coordinates, height origin oh) with a
// building. Returns the distance, face (0 wall, 2 roof, 4 underside), the
// local normal and, for walls, the ring/edge/fraction.
func (b *oBld) hit(ry *gRay, oh, tmin, tmax float64) (t float64, face int8, n Vec3, ring, edge int, s float64, ok bool) {
	// bounding box
	tx0, tx1 := (b.x0-ry.ox)*ry.ivx, (b.x1-ry.ox)*ry.ivx
	if tx0 > tx1 {
		tx0, tx1 = tx1, tx0
	}
	ty0, ty1 := (b.y0-ry.oy)*ry.ivy, (b.y1-ry.oy)*ry.ivy
	if ty0 > ty1 {
		ty0, ty1 = ty1, ty0
	}
	th0, th1 := (b.z0-oh)*ry.ivh, (b.z1-oh)*ry.ivh
	if th0 > th1 {
		th0, th1 = th1, th0
	}
	ta := max(max(tx0, ty0), max(th0, tmin))
	tb := min(min(tx1, ty1), min(th1, tmax))
	if ta > tb {
		return
	}
	t = tb + 1e-9
	// walls
	for ri, r := range b.rings {
		if b.wallNo {
			break
		}
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			a, q := r[j], r[i]
			ex, ey := q.x-a.x, q.y-a.y
			den := ry.vx*ey - ry.vy*ex
			if math.Abs(den) < 1e-12 {
				continue
			}
			wx, wy := a.x-ry.ox, a.y-ry.oy
			tt := (wx*ey - wy*ex) / den
			if tt < ta-1e-6 || tt >= t {
				continue
			}
			ss := (wx*ry.vy - wy*ry.vx) / den
			if ss < 0 || ss > 1 {
				continue
			}
			hh := oh + ry.vh*tt
			if hh < b.z0 || hh > b.eave {
				continue
			}
			if b.lattice && !b.solid(ry.ox+ry.vx*tt, ry.oy+ry.vy*tt, hh, tt, -ey, ex) {
				continue
			}
			l := math.Hypot(ex, ey)
			nx, ny := ey/l, -ex/l
			if nx*ry.vx+ny*ry.vy > 0 {
				nx, ny = -nx, -ny
			}
			t, face, n, ring, edge, s, ok = tt, 0, V(nx, ny, 0), ri, j, ss, true
		}
	}
	// underside of raised parts
	if b.z0 > 0.5 && ry.vh > 0 && !b.wallNo {
		tt := (b.z0 - oh) * ry.ivh
		if tt >= ta-1e-6 && tt < t && inRings(b.rings, ry.ox+ry.vx*tt, ry.oy+ry.vy*tt) && (!b.lattice || b.solid(ry.ox+ry.vx*tt, ry.oy+ry.vy*tt, b.z0, tt, 1, 1)) {
			t, face, n, ok = tt, 4, V(0, 0, -1), true
		}
	}
	// roof
	if b.roof == 0 {
		if ry.vh < 0 {
			tt := (b.z1 - oh) * ry.ivh
			if tt >= ta-1e-6 && tt < t && inRings(b.rings, ry.ox+ry.vx*tt, ry.oy+ry.vy*tt) && (!b.lattice || b.solid(ry.ox+ry.vx*tt, ry.oy+ry.vy*tt, b.z1, tt, 1, 1)) {
				t, face, n, ok = tt, 2, V(0, 0, 1), true
			}
		}
		return
	}
	// pitched and domed roofs: march the height field between eave and top
	te0, te1 := (b.eave-oh)*ry.ivh, (b.z1-oh)*ry.ivh
	if te0 > te1 {
		te0, te1 = te1, te0
	}
	r0, r1 := max(ta, te0), min(t, min(tb, te1))
	if r0 >= r1 {
		return
	}
	if b.roof != 4 && b.roof != 5 && !b.wallNo {
		return b.roofTrace(ry, oh, r0, r1, t, face, n, ring, edge, s, ok)
	}
	steps := int(clamp((r1-r0)/0.6, 6, 40))
	dt := (r1 - r0) / float64(steps)
	prev := math.Inf(1)
	pt := r0
	for k := 0; k <= steps; k++ {
		tt := r0 + dt*float64(k)
		x, y := ry.ox+ry.vx*tt, ry.oy+ry.vy*tt
		f := math.Inf(1)
		if rh, in := b.roofIn(x, y); in {
			f = oh + ry.vh*tt - rh
		}
		// a sheet (no walls) is crossed from either side
		cross := !math.IsInf(prev, 1) && !math.IsInf(f, 1) && (f <= 0) != (prev <= 0)
		if !b.wallNo {
			cross = f <= 0 && !math.IsInf(prev, 1) && prev > 0
		}
		if cross {
			// refine between pt and tt
			lo, hi := pt, tt
			above := prev > 0
			for it := 0; it < 7; it++ {
				mid := (lo + hi) / 2
				mx, my := ry.ox+ry.vx*mid, ry.oy+ry.vy*mid
				rh := b.roofH(mx, my)
				if (oh+ry.vh*mid-rh > 0) == above {
					lo = mid
				} else {
					hi = mid
				}
			}
			th := hi
			x, y = ry.ox+ry.vx*th, ry.oy+ry.vy*th
			_, gx, gy := b.roofAt(x, y)
			if !b.lattice || b.solid(x, y, oh+ry.vh*th, th, -b.dy, b.dx) {
				return th, 3, V(-gx, -gy, 1).Norm(), 0, 0, 0, true
			}
		}
		if f <= 0 && math.IsInf(prev, 1) && k > 0 && !b.wallNo {
			// entered the footprint already below the roof: that is a wall
			// above the eave line (gable ends), treat as roof edge
			_, gx, gy := b.roofAt(x, y)
			return tt, 3, V(-gx, -gy, 1).Norm(), 0, 0, 0, true
		}
		prev, pt = f, tt
	}
	return
}

// roofTrace finds where a ray meets a hipped, gabled or mansard roof between
// r0 and r1 (the stretch where it is between eave and ridge height). These
// roofs rise with the distance from the eaves at a bounded slope, so the
// height of the ray above the roof says how far it can safely go before it
// could touch it, and the distance to the footprint how far it can go before
// it could enter: the ray strides over open space and only takes short
// steps close to the roof. The last arguments are the wall hit so far.
func (b *oBld) roofTrace(ry *gRay, oh, r0, r1, t float64, face int8, n Vec3, ring, edge int, s float64, ok bool) (float64, int8, Vec3, int, int, float64, bool) {
	hv := math.Hypot(ry.vx, ry.vy)
	lip := math.Abs(ry.vh) + b.slope*hv // how fast the ray can close in on the roof
	const minStep, maxStep = 0.12, 0.6
	prev := math.Inf(1)
	pt := r0
	tt := r0
	for k := 0; k < 400; k++ {
		x, y := ry.ox+ry.vx*tt, ry.oy+ry.vy*tt
		in, d := ringsDist(b.rings, x, y)
		f := math.Inf(1)
		step := maxStep
		if in {
			f = oh + ry.vh*tt - b.roofD(d)
			if f > 0 {
				step = clamp(f/lip, minStep, maxStep*8)
			}
		} else if hv > 0 {
			step = clamp(d/hv, minStep, maxStep*8)
		}
		if f <= 0 && !math.IsInf(prev, 1) && prev > 0 {
			// crossed the roof between pt and tt: refine
			lo, hi := pt, tt
			for it := 0; it < 7; it++ {
				mid := (lo + hi) / 2
				if oh+ry.vh*mid-b.roofH(ry.ox+ry.vx*mid, ry.oy+ry.vy*mid) > 0 {
					lo = mid
				} else {
					hi = mid
				}
			}
			x, y = ry.ox+ry.vx*hi, ry.oy+ry.vy*hi
			_, gx, gy := b.roofAt(x, y)
			return hi, 3, V(-gx, -gy, 1).Norm(), 0, 0, 0, true
		}
		if f <= 0 && math.IsInf(prev, 1) && k > 0 {
			// entered the footprint already below the roof: that is a wall
			// above the eave line (gable ends), treat as roof edge
			_, gx, gy := b.roofAt(x, y)
			return tt, 3, V(-gx, -gy, 1).Norm(), 0, 0, 0, true
		}
		if tt >= r1 {
			break
		}
		prev, pt = f, tt
		tt = min(tt+step, r1)
	}
	return t, face, n, ring, edge, s, ok
}

// trace finds the nearest building or tree along a pattern-space ray.
func (c *osmCity) trace(pr *gRay, t0, t1 float64, any bool, h *gHit) bool {
	var ry gRay
	ry.ox, ry.oy = c.fwd(pr.ox, pr.oy)
	vx, vy := c.fwdV(pr.vx, pr.vy)
	ry.set(vx, vy, pr.vh)
	ry.oh, ry.kap = pr.oh, pr.kap
	// clip to the grid
	gx1, gy1 := c.gx0+float64(c.gn)*c.cs, c.gy0+float64(c.gn)*c.cs
	{
		ax0, ax1 := (c.gx0-ry.ox)*ry.ivx, (gx1-ry.ox)*ry.ivx
		if ax0 > ax1 {
			ax0, ax1 = ax1, ax0
		}
		ay0, ay1 := (c.gy0-ry.oy)*ry.ivy, (gy1-ry.oy)*ry.ivy
		if ay0 > ay1 {
			ay0, ay1 = ay1, ay0
		}
		t0 = max(t0, max(ax0, ay0)+1e-6)
		t1 = min(t1, min(ax1, ay1))
	}
	if t0 >= t1 {
		return false
	}
	x, y := ry.ox+ry.vx*t0, ry.oy+ry.vy*t0
	i := min(max(int(math.Floor((x-c.gx0)/c.cs)), 0), c.gn-1)
	j := min(max(int(math.Floor((y-c.gy0)/c.cs)), 0), c.gn-1)
	si, sj := 1, 1
	if ry.vx < 0 {
		si = -1
	}
	if ry.vy < 0 {
		sj = -1
	}
	next := func(k, s int, o, v float64, g0 float64) float64 {
		e := g0 + float64(k)*c.cs
		if s > 0 {
			e += c.cs
		}
		if math.Abs(v) < 1e-12 {
			return math.Inf(1)
		}
		return (e - o) / v
	}
	tmx := next(i, si, ry.ox, ry.vx, c.gx0)
	tmy := next(j, sj, ry.oy, ry.vy, c.gy0)
	dtx, dty := c.cs*math.Abs(ry.ivx), c.cs*math.Abs(ry.ivy)
	t := t0
	for steps := 0; steps < 2000 && t < t1; steps++ {
		tn := min(min(tmx, tmy), t1)
		k := j*c.gn + i
		tm := (t + tn) / 2
		oh := ry.oh + ry.kap*tm*tm
		if min(oh+ry.vh*t, oh+ry.vh*tn) < float64(c.cellH[k]) {
			best := tn + 1e-6
			found := false
			for _, bi := range c.cellB[k] {
				b := &c.bld[bi]
				bt, face, n, ring, edge, s, ok := b.hit(&ry, oh, t-1e-6, best)
				if !ok {
					continue
				}
				if any {
					h.occl = 1
					return true
				}
				best, found = bt, true
				h.t, h.kind, h.face, h.ln = bt, 4, face, n
				h.ob, h.oring, h.oedge, h.os = b, ring, edge, s
			}
			for _, ti := range c.cellT[k] {
				tr := &c.trees[ti]
				tt, ok := ry.sphere(oh, tr.x, tr.y, tr.z, tr.r)
				if !ok || tt >= best || tt < t-1e-6 {
					continue
				}
				if any {
					h.occl = max(h.occl, 0.8)
					return true
				}
				best, found = tt, true
				h.t, h.kind = tt, 2
				h.cx, h.cy = c.back(tr.x, tr.y)
				h.cz, h.rr = tr.z, tr.r
				h.seed = hash3(int(tr.x), int(tr.y), 5)
			}
			if found {
				return true
			}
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
		if i < 0 || j < 0 || i >= c.gn || j >= c.gn {
			break
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// shading

// surf: the ground at city coordinates.
func (c *osmCity) surf(x, y, fpm, night, t float64) (s gSurf) {
	// pick the map level by footprint
	lf := math.Log2(max(fpm, 1e-3) / c.res)
	if lf <= 0 {
		s.alb, s.emit = c.sample(0, x, y)
	} else {
		l := int(lf)
		if l >= len(c.mips)-1 {
			s.alb, s.emit = c.sample(len(c.mips)-1, x, y)
		} else {
			f := lf - float64(l)
			a0, e0 := c.sample(l, x, y)
			a1, e1 := c.sample(l+1, x, y)
			s.alb, s.emit = a0.Lerp(a1, f), e0.Lerp(e1, f)
		}
	}
	s.emit = s.emit.Mul(night)
	cl := c.classAt(x, y)
	if cl == gcWater && fpm < 30 {
		s.water = true
		s.spec = 0.6
		// wind ripples and current streaks
		n := Noise3(x*0.02, y*0.05, t*0.05)
		s.alb = s.alb.Mul(0.8 + 0.5*n)
		s.spec *= 0.75 + 0.35*Noise3(x*0.06, y*0.06, 2)
		return
	}
	if fpm > 3 {
		return
	}
	// close up: crisp streets, markings, kerbs and paving
	detail := smoothstep(3, 1, fpm)
	k := c.cell(x, y)
	if k < 0 {
		return
	}
	bestD := math.Inf(1)
	var bs *oSeg
	var bu, bv float64
	for _, si := range c.cellS[k] {
		sg := &c.segs[si]
		ex, ey := sg.bx-sg.ax, sg.by-sg.ay
		l := math.Hypot(ex, ey)
		u := clamp(((x-sg.ax)*ex+(y-sg.ay)*ey)/(l*l), 0, 1)
		v := ((x-sg.ax)*ey - (y-sg.ay)*ex) / l
		d := math.Hypot(x-sg.ax-ex*u, y-sg.ay-ey*u)
		// carriageways win over pavements of crossing streets
		pr := d - sg.hw
		if sg.class >= rFootway && sg.class != rPedestrian {
			pr += 1.5
		}
		if pr < bestD {
			bestD, bs, bu, bv = pr, sg, sg.along+u*l, v
		}
	}
	var a Col
	set := false
	if bs != nil {
		d := bestD + bs.hw
		switch {
		case bs.class == rRail || bs.class == rTram:
			if d < bs.hw+0.6 {
				a = RGB(0.2, 0.17, 0.14).Mul(0.8 + 0.3*Noise3(x*3, y*3, 1))
				if math.Abs(math.Abs(bv)-0.72) < 0.05 {
					a, s.spec = RGB(0.35, 0.33, 0.32), 0.6
				} else if bs.class == rRail && math.Mod(bu, 0.65) < 0.25 && math.Abs(bv) < 1.3 {
					a = RGB(0.24, 0.2, 0.16) // sleepers
				}
				set = true
			}
		case bs.class <= rService:
			switch {
			case d < bs.hw:
				a = RGB(0.065, 0.065, 0.07).Mul(0.85 + 0.3*Noise3(x*0.8, y*0.8, 2))
				wide := bs.hw >= 4
				if wide && math.Abs(bv) < 0.08 && math.Mod(bu, 9) < 4.5 {
					a = RGB(0.55, 0.55, 0.5)
				}
				if bs.hw >= 7 {
					if lane := math.Abs(math.Abs(bv) - bs.hw/2); lane < 0.07 && math.Mod(bu+3, 9) < 3 {
						a = RGB(0.45, 0.45, 0.42)
					}
				}
				if wide && math.Abs(bv) > bs.hw-0.35 && math.Abs(bv) < bs.hw-0.2 {
					a = RGB(0.5, 0.45, 0.2) // edge line
				}
				set = true
			case d < bs.hw+0.22 && bs.class <= rResidential:
				a = RGB(0.42, 0.41, 0.39) // kerb
				set = true
			case d < bs.hw+2.8 && bs.class <= rResidential:
				a = RGB(0.3, 0.29, 0.27)
				// paving slabs
				if math.Mod(bu, 0.9) < 0.04 || math.Mod(math.Abs(bv), 0.9) < 0.04 {
					a = a.Mul(0.8)
				}
				set = true
			}
		default:
			if d < bs.hw+0.3 {
				a = RGB(0.32, 0.3, 0.27)
				if math.Mod(bu, 0.6) < 0.04 || math.Mod(math.Abs(bv), 0.6) < 0.04 {
					a = a.Mul(0.82)
				}
				set = true
			}
		}
	}
	if !set {
		switch cl {
		case gcPark, gcGrass, gcPitch, gcCemetery, gcGarden:
			n := Noise3(x*1.3, y*1.3, 3)
			a = s.alb.Mul(0.85 + 0.3*n)
			set = true
		case gcPaved, gcBuild, gcPlaza:
			a = s.alb
			if math.Mod(x, 1.2) < 0.05 || math.Mod(y, 1.2) < 0.05 {
				a = a.Mul(0.85)
			}
			set = true
		}
	}
	if set {
		s.alb = s.alb.Lerp(a, detail)
	}
	// lamp heads seen from above
	if night > 0 {
		for _, li := range c.cellL[k] {
			l := c.lamps[li]
			d2 := (x-l.x)*(x-l.x) + (y-l.y)*(y-l.y)
			w := max(0.5, fpm)
			s.emit = s.emit.Add(c.st.lamp.Mul(night * 3 * 0.25 / (w * w) * math.Exp(-d2/(w*w))))
		}
	}
	return
}

// shade gives the material of a building hit.
func (c *osmCity) shade(gc *groundCtx, h *gHit, d Vec3, fpm, night float64) (alb, emit Col, spec float64, n Vec3, glass bool, ao float64) {
	b := h.ob
	ln := h.ln
	n = gc.E.Mul(ln.X).Add(gc.N.Mul(ln.Y)).Add(gc.U.Mul(ln.Z)).Norm()
	if d.Dot(n) > 0 {
		n = n.Neg()
	}
	ao = 1
	x, y := c.fwd(h.X, h.Y)
	H := h.H
	far := smoothstep(5, 20, fpm)
	lod := smoothstep(2.5, 0.8, fpm)
	seed := b.seed
	if b.lattice {
		// open steelwork, golden floodlights at night
		alb = b.wall.Mul(0.9 + 0.2*Noise3(x*2, y*2, H*2))
		spec = 0.15
		ao = 0.75
		if night > 0.03 {
			emit = RGB(1, 0.62, 0.25).Mul(night * 0.9 * (0.7 + 0.3*math.Sin(H*0.8)))
		}
		return
	}
	switch h.face {
	case 2, 3, 4:
		alb = b.roofC.Mul(0.88 + 0.24*Noise3(x*0.5, y*0.5, 1))
		if h.face == 4 {
			alb = b.wall.Mul(0.5)
			return
		}
		if b.roof == 0 && fpm < 2 {
			if e, _, _ := edgeDist(b.rings, x, y); e < 0.45 {
				alb = b.wall.Lerp(RGB(0.5, 0.48, 0.45), 0.5) // coping
			} else if e < 1.1 {
				ao = 0.7
			} else if hashf(hash3(int(x/4), int(y/4), int(seed&255))) < 0.05 {
				alb, spec = RGB(0.36, 0.37, 0.38), 0.4 // vents and skylights
			}
		}
		if b.roof != 0 && fpm < 0.6 {
			alb = alb.Mul(0.78 + 0.22*smoothstep(0, 0.25, math.Mod(H*3.3, 1)))
		}
		if b.roof == 4 || b.roof == 7 {
			spec = 0.3
		}
		if b.glass && b.roof == 0 {
			spec = 0.3
		}
		return
	}
	// walls: bays fitted to each facade, floors from the levels
	r := b.rings[h.oring]
	el := b.cum[h.oring][h.oedge+1] - b.cum[h.oring][h.oedge]
	if h.oedge == len(r)-1 {
		el = b.cum[h.oring][len(r)] - b.cum[h.oring][h.oedge]
	}
	cw := 3.0
	if b.glass {
		cw = 1.5
	} else if b.kind == bHouse {
		cw = 3.4
	} else if b.kind == bChurch {
		cw = 5
	}
	nb := max(1, math.Round(el/cw))
	pos := h.os * nb
	if h.oedge == len(r)-1 {
		// the closing edge runs from the last vertex to the first
		pos = (1 - h.os) * nb
	}
	col := math.Floor(pos)
	fu := pos - col
	hz := H - b.z0
	fl := math.Floor(hz / b.fh)
	fv := hz/b.fh - fl
	ao = 0.6 + 0.4*smoothstep(0, 5, H)
	alb = b.wall.Mul(0.92 + 0.16*Noise3(x*0.4, y*0.4, H*0.4))
	if b.kind == bIndustrial {
		alb = alb.Lerp(RGB(0.5, 0.5, 0.5), 0.5)
		if fpm < 1 && math.Mod(pos*cw, 1) < 0.08 {
			alb = alb.Mul(0.82)
		}
		return
	}
	if el < 1.2 {
		return
	}
	shop := b.z0 < 0.5 && H < 4.4 && (b.kind == bCommercial || b.kind == bApartments || b.kind == bGeneric) && !b.glass
	win := 0.0
	switch {
	case shop:
		fv = H / 4.4
		if fv > 0.82 && fv < 0.92 {
			aw := []Col{RGB(0.5, 0.08, 0.06), RGB(0.06, 0.25, 0.15), RGB(0.12, 0.15, 0.35), RGB(0.55, 0.45, 0.1), RGB(0.1, 0.1, 0.1)}
			alb = aw[hash3(int(col), int(seed&255), 3)%5]
		} else if fu > 0.08 && fu < 0.92 && fv > 0.04 && fv < 0.78 {
			win = 1
		}
	case b.glass:
		win = 1
		if fu < 0.05 || fv > 0.88 {
			win = 0.15
		}
	case b.kind == bChurch:
		// tall arched windows
		if fu > 0.35 && fu < 0.65 && hz > 3 && hz < b.eave-b.z0-3 {
			top := b.eave - b.z0 - 3
			k := (fu - 0.5) / 0.15
			if hz < top-1.5 || (hz-(top-1.5))/1.5 < math.Sqrt(max(0, 1-k*k)) {
				win = 1
			}
		}
	default:
		if hz > 1.2 && H < b.eave-0.6 {
			win = smoothstep(0.16, 0.22, fu) * smoothstep(0.84, 0.78, fu) * smoothstep(0.22, 0.3, fv) * smoothstep(0.9, 0.84, fv)
			if fv > 0.9 || (fv < 0.22 && fv > 0.17 && fu > 0.14 && fu < 0.86) {
				alb = alb.Mul(1.2) // sill and lintel
			}
			if math.Abs(fu-0.5) < 0.02 {
				win *= 0.3
			}
			if b.kind == bCivic || b.kind == bHistoric {
				// cornice band
				if H > b.eave-1 {
					alb = alb.Mul(1.15)
				}
			}
		}
	}
	win = win*lod + 0.35*(1-lod)
	if far > 0 {
		alb = alb.Lerp(b.wall.Mul(0.85), far*0.3)
	}
	wh := hash3(int(col)+int(h.oedge)*131+int(seed&1023), int(fl), int(seed>>10))
	gC := RGB(0.05, 0.065, 0.085)
	if b.glass {
		gC = []Col{RGB(0.06, 0.1, 0.13), RGB(0.08, 0.09, 0.08), RGB(0.1, 0.09, 0.07), RGB(0.05, 0.07, 0.1)}[seed%4]
	} else if v := hashf(wh >> 13); v < 0.25 {
		gC = gC.Lerp(RGB(0.4, 0.37, 0.32), 2*v)
	}
	alb = alb.Lerp(gC, win)
	spec = 0.12 + 0.6*win
	if b.glass {
		spec = 0.45 + 0.45*win
		glass = true
	}
	if night > 0.03 {
		if win > 0 {
			p := b.lit
			if shop {
				p = 0.8
			}
			lit := 0.0
			if hashf(wh) < p {
				lit = 0.3 + 0.7*hashf(wh>>5)
			}
			lit = lit*lod + p*0.4*(1-lod)
			wc := RGB(1, 0.78, 0.5)
			switch v := hashf(wh >> 7); {
			case v < 0.25:
				wc = RGB(0.78, 0.86, 1)
			case v < 0.3:
				wc = RGB(0.6, 0.7, 1).Mul(0.7)
			}
			if b.glass {
				wc = RGB(0.95, 0.9, 0.8)
			}
			if shop {
				wc = RGB(1, 0.85, 0.65).Mul(1.3)
			}
			emit = wc.Mul(lit * win * night * (0.3 + 0.7*lod))
		}
		if b.flood {
			// landmarks are floodlit from below
			f := math.Exp(-hz/(0.6*(b.z1-b.z0))) * 0.55
			emit = emit.Add(alb.MulC(RGB(1, 0.8, 0.55)).Mul(f * night * 2.2))
		}
	}
	return
}

// ---------------------------------------------------------------------------
// the ring map: coarse land use of the wider city (cmd/osmfetch -ring)

const ringRes = 10.0

func (c *osmCity) loadRing() {
	f, err := cityFS.Open("assets/cities/" + c.key + ".ring.png")
	if err != nil {
		return
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		return
	}
	g, ok := im.(*image.Gray)
	if !ok {
		return
	}
	n := g.Rect.Dx()
	c.ringHalf = float64(n) * ringRes / 2
	c.ringCls = make([]uint8, n*n)
	for j := 0; j < n; j++ {
		copy(c.ringCls[j*n:(j+1)*n], g.Pix[(n-1-j)*g.Stride:(n-1-j)*g.Stride+n])
	}
	st := c.st
	roof := st.flat[0].Lerp(st.tile, st.pitch).Lerp(st.walls[0], 0.2)
	lamp := st.lamp
	alb := make([]float32, n*n*3)
	emi := make([]float32, n*n*3)
	for k, v := range c.ringCls {
		cl := v & 15
		bf := float64(v>>4) / 15
		col := groundCols[cl]
		x := float64(k % n)
		y := float64(k / n)
		if cl == gcGarden {
			col = col.Lerp(groundCols[gcPaved], smoothstep(0.05, 0.45, Noise3(x*0.9, y*0.9, 2.2)))
		}
		col = col.Mul(0.9 + 0.2*Noise3(x*0.3, y*0.3, 7))
		col = col.Lerp(roof.Mul(0.85+0.3*hashf(uint32(k)*2654435761)), bf*0.95)
		var e Col
		if cl == gcRoad {
			e = lamp.Mul(0.09)
		}
		e = e.Add(RGB(1, 0.8, 0.55).Mul(0.03 * bf * st.litShare / 0.2))
		alb[k*3], alb[k*3+1], alb[k*3+2] = col.R, col.G, col.B
		emi[k*3], emi[k*3+1], emi[k*3+2] = e.R, e.G, e.B
	}
	c.ring = mipChain(alb, emi, n, ringRes)
}

// mipChain encodes a map and its box-filtered levels.
func mipChain(alb, emi []float32, n int, res float64) []gMip {
	var ms []gMip
	for {
		lv := gMip{n: n, res: res, alb: make([]uint8, n*n*3), emi: make([]uint8, n*n*3)}
		for k := range alb {
			lv.alb[k] = encA(float64(alb[k]))
			lv.emi[k] = encE(float64(emi[k]))
		}
		ms = append(ms, lv)
		if n <= 8 {
			return ms
		}
		m := n / 2
		a2 := make([]float32, m*m*3)
		e2 := make([]float32, m*m*3)
		for j := 0; j < m; j++ {
			for i := 0; i < m; i++ {
				for ch := 0; ch < 3; ch++ {
					var sa, se float32
					for dj := 0; dj < 2; dj++ {
						for di := 0; di < 2; di++ {
							k := ((2*j+dj)*n+2*i+di)*3 + ch
							sa += alb[k]
							se += emi[k]
						}
					}
					a2[(j*m+i)*3+ch] = sa / 4
					e2[(j*m+i)*3+ch] = se / 4
				}
			}
		}
		alb, emi, n, res = a2, e2, m, res*2
	}
}

// edgeFade: 1 inside the mapped area, falling to 0 over its last 1.5 km.
func (c *osmCity) edgeFade(x, y float64) float64 {
	h := max(c.half, c.ringHalf)
	return smoothstep(h, h-1500, max(math.Abs(x), math.Abs(y)))
}

// coversAny: inside the detailed centre or the ring map.
func (c *osmCity) coversAny(x, y float64) bool {
	h := max(c.half, c.ringHalf)
	return math.Abs(x) < h && math.Abs(y) < h
}

// surfAny: the ground anywhere in the mapped area.
func (c *osmCity) surfAny(x, y, fpm, night, t float64) gSurf {
	if c.covers(x, y) || c.ring == nil {
		return c.surf(x, y, fpm, night, t)
	}
	var s gSurf
	h := c.ringHalf
	lf := math.Log2(max(fpm, 1e-3) / ringRes)
	if lf <= 0 {
		s.alb, s.emit = sampleMip(&c.ring[0], -h, -h, x, y)
	} else {
		l := int(lf)
		if l >= len(c.ring)-1 {
			s.alb, s.emit = sampleMip(&c.ring[len(c.ring)-1], -h, -h, x, y)
		} else {
			f := lf - float64(l)
			a0, e0 := sampleMip(&c.ring[l], -h, -h, x, y)
			a1, e1 := sampleMip(&c.ring[l+1], -h, -h, x, y)
			s.alb, s.emit = a0.Lerp(a1, f), e0.Lerp(e1, f)
		}
	}
	s.emit = s.emit.Mul(night)
	n := c.ring[0].n
	i, j := int((x+h)/ringRes), int((y+h)/ringRes)
	if i >= 0 && j >= 0 && i < n && j < n && c.ringCls[j*n+i]&15 == gcWater && fpm < 60 {
		s.water = true
		s.spec = 0.6
	}
	return s
}
