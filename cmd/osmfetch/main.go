// osmfetch downloads real city geometry from OpenStreetMap (via the Overpass
// API) and writes the compact city files the renderer embeds:
//
//	go run ./cmd/osmfetch -out assets/cities london paris
//
// Map data © OpenStreetMap contributors, available under the Open Database
// License (ODbL) 1.0. See assets/cities/README.md.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type place struct {
	name     string
	lat, lon float64
	r        float64 // half size of the square, km
}

var places = map[string]place{
	"london":       {"London", 51.5060, -0.1150, 3.5},
	"paris":        {"Paris", 48.8590, 2.3220, 3.5},
	"newyork":      {"New York", 40.7360, -73.9900, 3.5},
	"prague":       {"Prague", 50.0850, 14.4200, 3.5},
	"sanfrancisco": {"San Francisco", 37.7850, -122.4100, 3.0},
}

const earthR = 6371000.0

type elem struct {
	Type     string            `json:"type"`
	ID       int64             `json:"id"`
	Lat      float64           `json:"lat"`
	Lon      float64           `json:"lon"`
	Tags     map[string]string `json:"tags"`
	Geometry []ll              `json:"geometry"`
	Members  []member          `json:"members"`
}

type member struct {
	Type     string `json:"type"`
	Role     string `json:"role"`
	Geometry []ll   `json:"geometry"`
}

type pt struct{ x, y float64 }

func main() {
	out := flag.String("out", "assets/cities", "output directory")
	server := flag.String("server", "https://overpass-api.de/api/interpreter", "Overpass endpoint")
	cache := flag.String("cache", os.TempDir(), "where raw downloads are kept")
	ringKm := flag.Float64("ring", 10, "with -pbf: half size (km) of the coarse land-use map around the centre (0 = none)")
	pbf := flag.String("pbf", "", "read this OSM PBF extract (e.g. from download.bbbike.org) instead of querying Overpass")
	flag.Parse()
	names := flag.Args()
	if len(names) == 0 {
		for k := range places {
			names = append(names, k)
		}
		sort.Strings(names)
	}
	for _, n := range names {
		p, ok := places[n]
		if !ok {
			fmt.Fprintln(os.Stderr, "unknown place", n)
			os.Exit(1)
		}
		if *pbf != "" {
			els, err := loadPBF(*pbf, p)
			if err == nil {
				err = convert(p, els, filepath.Join(*out, n+".osm.gz"))
			}
			if err == nil && *ringKm > 0 {
				err = ringMap(p, *pbf, filepath.Join(*out, n+".ring.png"), *ringKm)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, n, err)
				os.Exit(1)
			}
			continue
		}
		raw := filepath.Join(*cache, "osm-"+n+".json")
		if _, err := os.Stat(raw); err != nil {
			if err := fetch(*server, p, raw); err != nil {
				fmt.Fprintln(os.Stderr, n, err)
				os.Exit(1)
			}
		}
		els, err := readJSON(raw)
		if err == nil {
			err = convert(p, els, filepath.Join(*out, n+".osm.gz"))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, n, err)
			os.Exit(1)
		}
	}
}

func bbox(p place) (s, w, n, e float64) {
	dl := p.r * 1000 / earthR / (math.Pi / 180)
	dn := dl / math.Cos(p.lat*math.Pi/180)
	return p.lat - dl, p.lon - dn, p.lat + dl, p.lon + dn
}

func fetch(server string, p place, dst string) error {
	s, w, n, e := bbox(p)
	bb := fmt.Sprintf("%.6f,%.6f,%.6f,%.6f", s, w, n, e)
	q := `[out:json][timeout:600][maxsize:2000000000][bbox:` + bb + `];
(
  way["building"];
  relation["building"]["type"="multipolygon"];
  way["building:part"];
  relation["building:part"]["type"="multipolygon"];
  way["highway"];
  way["railway"~"^(rail|light_rail|tram|subway|narrow_gauge)$"];
  way["natural"~"^(water|wood|scrub|grassland|bare_rock|sand|beach)$"];
  relation["natural"~"^(water|wood)$"];
  way["waterway"~"^(riverbank|dock|canal)$"];
  way["water"];
  relation["water"];
  way["leisure"~"^(park|garden|pitch|playground|golf_course|common|nature_reserve|stadium|track)$"];
  relation["leisure"~"^(park|garden|nature_reserve)$"];
  way["landuse"~"^(grass|forest|meadow|cemetery|recreation_ground|railway|village_green|flowerbed|allotments|construction|brownfield|residential)$"];
  relation["landuse"~"^(grass|forest|cemetery|recreation_ground)$"];
  way["amenity"="parking"];
  way["man_made"~"^(bridge|pier)$"];
  node["natural"="tree"];
);
out geom qt;`
	fmt.Printf("%s: downloading %s ...\n", p.name, bb)
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(20*try) * time.Second)
		}
		err = func() error {
			cl := &http.Client{Timeout: 15 * time.Minute}
			resp, err := cl.PostForm(server, url.Values{"data": {q}})
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
				return fmt.Errorf("HTTP %d: %s", resp.StatusCode, b)
			}
			f, err := os.Create(dst + ".part")
			if err != nil {
				return err
			}
			nb, err := io.Copy(f, resp.Body)
			f.Close()
			if err != nil {
				return err
			}
			fmt.Printf("%s: %.1f MB\n", p.name, float64(nb)/1e6)
			return os.Rename(dst+".part", dst)
		}()
		if err == nil {
			return nil
		}
		fmt.Println("  retry:", err)
	}
	return err
}

// ---------------------------------------------------------------------------
// conversion

// classes (keep in sync with osmcity.go)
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
	aWater = iota + 1
	aPark
	aGrass
	aWood
	aPitch
	aCemetery
	aRailway
	aParking
	aPlaza
	aSand
	aConstruction
	aBridge
	aGarden
)

type building struct {
	rings          [][]pt
	h, minH, roofH float64
	levels         int
	kind, roof     uint8
	col, roofCol   [3]uint8
	hasCol, hasRC  bool
	part           bool
	mat            uint8
	wallNo         bool
	lattice        bool
	roofDir        float64
}

type road struct {
	pts   []pt
	class uint8
	width float64
	layer int
	lit   bool
}

type area struct {
	rings [][]pt
	class uint8
}

func readJSON(raw string) ([]elem, error) {
	f, err := os.Open(raw)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var doc struct {
		Elements []elem `json:"elements"`
	}
	err = json.NewDecoder(bufio.NewReaderSize(f, 1<<20)).Decode(&doc)
	return doc.Elements, err
}

func convert(p place, els []elem, dst string) error {
	doc := struct{ Elements []elem }{els}
	cl := math.Cos(p.lat * math.Pi / 180)
	proj := func(lat, lon float64) pt {
		return pt{(lon - p.lon) * math.Pi / 180 * earthR * cl, (lat - p.lat) * math.Pi / 180 * earthR}
	}
	var bs []building
	var rs []road
	var as []area
	var trees []pt
	ringsOf := func(e *elem) [][]pt {
		if e.Type == "way" {
			r := make([]pt, 0, len(e.Geometry))
			for _, g := range e.Geometry {
				r = append(r, proj(g.Lat, g.Lon))
			}
			if len(r) > 3 && r[0] == r[len(r)-1] {
				return [][]pt{r[:len(r)-1]}
			}
			return nil
		}
		var segs [][]pt
		for _, m := range e.Members {
			if m.Type != "way" || (m.Role != "outer" && m.Role != "inner" && m.Role != "") {
				continue
			}
			s := make([]pt, 0, len(m.Geometry))
			for _, g := range m.Geometry {
				s = append(s, proj(g.Lat, g.Lon))
			}
			if len(s) > 1 {
				segs = append(segs, s)
			}
		}
		return assemble(segs)
	}
	for i := range doc.Elements {
		e := &doc.Elements[i]
		t := e.Tags
		if e.Type == "node" {
			trees = append(trees, proj(e.Lat, e.Lon))
			continue
		}
		if t == nil {
			continue
		}
		_, isB := t["building"]
		_, isP := t["building:part"]
		if isB || isP {
			if t["building"] == "no" || t["building:part"] == "no" {
				continue
			}
			if t["location"] == "underground" || t["layer"] != "" && strings.HasPrefix(t["layer"], "-") {
				continue
			}
			rings := ringsOf(e)
			if len(rings) == 0 {
				continue
			}
			b := building{rings: rings, part: isP && !isB}
			b.kind, b.mat = bkind(t)
			b.levels = atoiF(t["building:levels"])
			b.h = meters(t["height"])
			b.minH = meters(t["min_height"])
			if b.minH == 0 {
				if ml := atoiF(t["building:min_level"]); ml > 0 {
					b.minH = float64(ml) * 3.2
				}
			}
			b.roofH = meters(t["roof:height"])
			if b.roofH == 0 {
				if rl := atoiF(t["roof:levels"]); rl > 0 {
					b.roofH = float64(rl) * 2.8
				}
			}
			if b.h == 0 && b.levels > 0 {
				b.h = float64(b.levels)*3.3 + 1 + b.roofH
			}
			b.roof = roofShape(t["roof:shape"])
			b.wallNo = t["wall"] == "no"
			if d, err := strconv.ParseFloat(t["roof:direction"], 64); err == nil {
				b.roofDir = math.Mod(d+360, 360)
			} else if d, ok := compass[t["roof:direction"]]; ok {
				b.roofDir = d
			}
			if b.mat == 5 && b.part && (b.h > 30 || b.wallNo) || t["tower:construction"] == "lattice" {
				b.lattice = true
			}
			b.col, b.hasCol = colour(t["building:colour"])
			b.roofCol, b.hasRC = colour(t["roof:colour"])
			if b.part && t["building:part"] == "roof" && b.minH == 0 && b.h > 0 {
				// a canopy: keep only a thin slab at the top
				b.minH = math.Max(0, b.h-1.5)
			}
			bs = append(bs, b)
			continue
		}
		if hw, ok := t["highway"]; ok && e.Type == "way" {
			if t["area"] == "yes" {
				if rings := ringsOf(e); rings != nil {
					as = append(as, area{rings, aPlaza})
				}
				continue
			}
			if t["tunnel"] == "yes" || t["tunnel"] == "building_passage" || t["layer"] != "" && strings.HasPrefix(t["layer"], "-") {
				continue
			}
			c, w := roadClass(hw)
			if c == 0 {
				continue
			}
			if ln := atoiF(t["lanes"]); ln > 0 && c <= rResidential {
				w = math.Max(w, float64(ln)*3.3+1)
			}
			if wv := meters(t["width"]); wv > 0 && wv < 60 {
				w = wv
			}
			rd := road{class: c, width: w, layer: atoiF(t["layer"]), lit: t["lit"] != "no"}
			for _, g := range e.Geometry {
				rd.pts = append(rd.pts, proj(g.Lat, g.Lon))
			}
			if len(rd.pts) > 1 {
				rs = append(rs, rd)
			}
			continue
		}
		if rw, ok := t["railway"]; ok && e.Type == "way" {
			if t["tunnel"] == "yes" || rw == "subway" && t["tunnel"] != "no" && t["bridge"] == "" {
				continue
			}
			rd := road{class: rRail, width: 3, layer: atoiF(t["layer"])}
			if rw == "tram" {
				rd.class, rd.width = rTram, 2.5
			}
			for _, g := range e.Geometry {
				rd.pts = append(rd.pts, proj(g.Lat, g.Lon))
			}
			if len(rd.pts) > 1 {
				rs = append(rs, rd)
			}
			continue
		}
		if c := areaClass(t); c != 0 {
			if rings := ringsOf(e); rings != nil {
				as = append(as, area{rings, c})
			}
		}
	}
	// a building with parts is drawn by its parts
	bs = dropOutlinesWithParts(bs)
	// big areas first so small ones paint over them
	sort.SliceStable(as, func(i, j int) bool { return ringArea(as[i].rings) > ringArea(as[j].rings) })

	var buf bytes.Buffer
	w := &buf
	w.WriteString("OSMC2\n")
	wf := func(v float64) { binary.Write(w, binary.LittleEndian, v) }
	var tmp [binary.MaxVarintLen64]byte
	wu := func(v uint64) { w.Write(tmp[:binary.PutUvarint(tmp[:], v)]) }
	wi := func(v int64) { w.Write(tmp[:binary.PutVarint(tmp[:], v)]) }
	wb := func(b ...uint8) { w.Write(b) }
	wpts := func(ps []pt) {
		wu(uint64(len(ps)))
		var px, py int64
		for _, q := range ps {
			x, y := int64(math.Round(q.x*10)), int64(math.Round(q.y*10))
			wi(x - px)
			wi(y - py)
			px, py = x, y
		}
	}
	wf(p.lat)
	wf(p.lon)
	wf(p.r * 1000)
	wu(uint64(len(bs)))
	for _, b := range bs {
		wb(b.kind, b.roof, b.mat)
		flags := uint8(0)
		if b.hasCol {
			flags |= 1
		}
		if b.hasRC {
			flags |= 2
		}
		if b.part {
			flags |= 4
		}
		if b.wallNo {
			flags |= 8
		}
		if b.lattice {
			flags |= 16
		}
		wb(flags)
		wu(uint64(math.Round(b.h * 10)))
		wu(uint64(math.Round(b.minH * 10)))
		wu(uint64(math.Round(b.roofH * 10)))
		wu(uint64(b.levels))
		wu(uint64(math.Round(b.roofDir)))
		if b.hasCol {
			wb(b.col[:]...)
		}
		if b.hasRC {
			wb(b.roofCol[:]...)
		}
		wu(uint64(len(b.rings)))
		for _, r := range b.rings {
			wpts(r)
		}
	}
	wu(uint64(len(rs)))
	for _, r := range rs {
		lit := uint8(0)
		if r.lit {
			lit = 1
		}
		wb(r.class, uint8(math.Round(r.width*4)), uint8(int8(r.layer)), lit)
		wpts(r.pts)
	}
	wu(uint64(len(as)))
	for _, a := range as {
		wb(a.class)
		wu(uint64(len(a.rings)))
		for _, r := range a.rings {
			wpts(r)
		}
	}
	wpts(trees)

	os.MkdirAll(filepath.Dir(dst), 0o755)
	of, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw, _ := gzip.NewWriterLevel(of, gzip.BestCompression)
	zw.Write(buf.Bytes())
	zw.Close()
	of.Close()
	st, _ := os.Stat(dst)
	fmt.Printf("%s: %d buildings, %d roads, %d areas, %d trees -> %s (%.0f kB)\n",
		p.name, len(bs), len(rs), len(as), len(trees), dst, float64(st.Size())/1024)
	return nil
}

// assemble joins multipolygon member ways into closed rings.
func assemble(segs [][]pt) [][]pt {
	var rings [][]pt
	used := make([]bool, len(segs))
	near := func(a, b pt) bool { return math.Abs(a.x-b.x) < 0.05 && math.Abs(a.y-b.y) < 0.05 }
	for i := range segs {
		if used[i] {
			continue
		}
		used[i] = true
		r := append([]pt{}, segs[i]...)
		for !near(r[0], r[len(r)-1]) {
			ext := false
			for j := range segs {
				if used[j] {
					continue
				}
				s := segs[j]
				switch {
				case near(r[len(r)-1], s[0]):
					r = append(r, s[1:]...)
				case near(r[len(r)-1], s[len(s)-1]):
					for k := len(s) - 2; k >= 0; k-- {
						r = append(r, s[k])
					}
				default:
					continue
				}
				used[j], ext = true, true
				break
			}
			if !ext {
				break
			}
		}
		if near(r[0], r[len(r)-1]) && len(r) > 3 {
			rings = append(rings, r[:len(r)-1])
		} else if len(r) > 3 {
			// clipped by the bounding box: close it straight
			rings = append(rings, r)
		}
	}
	return rings
}

func ringArea(rs [][]pt) float64 {
	a := 0.0
	for _, r := range rs {
		s := 0.0
		for i := range r {
			j := (i + 1) % len(r)
			s += r[i].x*r[j].y - r[j].x*r[i].y
		}
		a += math.Abs(s) / 2
	}
	return a
}

func inside(r []pt, q pt) bool {
	in := false
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		a, b := r[i], r[j]
		if (a.y > q.y) != (b.y > q.y) && q.x < (b.x-a.x)*(q.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

func centroid(r []pt) pt {
	var c pt
	for _, q := range r {
		c.x += q.x
		c.y += q.y
	}
	c.x /= float64(len(r))
	c.y /= float64(len(r))
	return c
}

func dropOutlinesWithParts(bs []building) []building {
	// grid of part centroids
	const cell = 50.0
	grid := map[[2]int][]pt{}
	for _, b := range bs {
		if b.part {
			c := centroid(b.rings[0])
			k := [2]int{int(math.Floor(c.x / cell)), int(math.Floor(c.y / cell))}
			grid[k] = append(grid[k], c)
		}
	}
	out := bs[:0]
	for _, b := range bs {
		if !b.part {
			r := b.rings[0]
			x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
			for _, q := range r {
				x0, y0 = math.Min(x0, q.x), math.Min(y0, q.y)
				x1, y1 = math.Max(x1, q.x), math.Max(y1, q.y)
			}
			has := false
			for gx := int(math.Floor(x0 / cell)); gx <= int(math.Floor(x1/cell)) && !has; gx++ {
				for gy := int(math.Floor(y0 / cell)); gy <= int(math.Floor(y1/cell)) && !has; gy++ {
					for _, c := range grid[[2]int{gx, gy}] {
						if inside(r, c) {
							has = true
							break
						}
					}
				}
			}
			if has {
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func atoiF(s string) int {
	s = strings.TrimSpace(strings.SplitN(s, ";", 2)[0])
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int(math.Round(f))
}

func meters(s string) float64 {
	s = strings.TrimSpace(strings.SplitN(s, ";", 2)[0])
	s = strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(s, "m")), " ")
	ft := false
	if strings.HasSuffix(s, "ft") || strings.HasSuffix(s, "'") {
		ft = true
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "ft"), "'"))
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 || f > 900 {
		return 0
	}
	if ft {
		f *= 0.3048
	}
	return f
}

// building kinds (keep in sync with osmcity.go)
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

func bkind(t map[string]string) (uint8, uint8) {
	v := t["building"]
	if v == "" || v == "yes" {
		v = t["building:part"]
	}
	mat := uint8(0)
	switch t["building:material"] {
	case "glass":
		mat = 1
	case "brick":
		mat = 2
	case "stone", "sandstone", "limestone", "marble":
		mat = 3
	case "concrete":
		mat = 4
	case "metal", "steel", "iron":
		mat = 5
	case "plaster", "stucco":
		mat = 6
	case "wood", "timber_framing":
		mat = 7
	}
	switch t["building:facade:material"] {
	case "glass":
		mat = 1
	}
	if t["historic"] != "" || t["heritage"] != "" {
		if v == "yes" || v == "" {
			return bHistoric, mat
		}
	}
	switch v {
	case "house", "detached", "semidetached_house", "terrace", "bungalow", "residential_house":
		return bHouse, mat
	case "apartments", "residential", "dormitory", "hotel":
		return bApartments, mat
	case "commercial", "office", "retail", "supermarket", "kiosk", "bank":
		return bCommercial, mat
	case "industrial", "warehouse", "garage", "garages", "hangar", "shed", "service", "train_station", "transportation", "parking":
		return bIndustrial, mat
	case "church", "cathedral", "chapel", "mosque", "temple", "synagogue", "religious", "shrine":
		return bChurch, mat
	case "public", "government", "civic", "university", "college", "school", "museum", "hospital", "palace", "castle":
		return bCivic, mat
	case "roof", "canopy", "carport":
		return bRoof, mat
	}
	return bGeneric, mat
}

func roofShape(s string) uint8 {
	switch s {
	case "gabled", "gambrel", "saltbox":
		return 1
	case "hipped", "half-hipped", "side_hipped", "mansard":
		return 2
	case "pyramidal":
		return 3
	case "dome", "onion":
		return 4
	case "skillion", "lean_to":
		return 5
	case "cone", "spire":
		return 6
	}
	return 0
}

var compass = map[string]float64{"N": 0, "NNE": 22.5, "NE": 45, "ENE": 67.5, "E": 90, "ESE": 112.5, "SE": 135, "SSE": 157.5,
	"S": 180, "SSW": 202.5, "SW": 225, "WSW": 247.5, "W": 270, "WNW": 292.5, "NW": 315, "NNW": 337.5}

var named = map[string][3]uint8{
	"white": {235, 235, 230}, "black": {30, 30, 30}, "grey": {128, 128, 128}, "gray": {128, 128, 128},
	"red": {150, 45, 35}, "brown": {110, 75, 50}, "beige": {215, 200, 165}, "yellow": {220, 190, 90},
	"orange": {200, 120, 60}, "green": {80, 120, 80}, "blue": {70, 100, 150}, "silver": {190, 190, 195},
	"tan": {200, 170, 130}, "darkgray": {80, 80, 80}, "darkgrey": {80, 80, 80}, "lightgrey": {200, 200, 200},
	"lightgray": {200, 200, 200}, "maroon": {110, 30, 30}, "cream": {235, 225, 195}, "ivory": {235, 230, 210},
	"sandybrown": {220, 160, 100}, "darkred": {120, 30, 25}, "copper": {120, 160, 140},
}

func colour(s string) ([3]uint8, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return [3]uint8{}, false
	}
	if c, ok := named[strings.ReplaceAll(s, " ", "")]; ok {
		return c, true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if v, err := strconv.ParseUint(h, 16, 32); err == nil && len(h) == 6 {
			return [3]uint8{uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
		}
	}
	return [3]uint8{}, false
}

func roadClass(hw string) (uint8, float64) {
	switch hw {
	case "motorway", "trunk":
		return rMotorway, 22
	case "motorway_link", "trunk_link", "primary":
		return rPrimary, 15
	case "primary_link", "secondary":
		return rSecondary, 12
	case "secondary_link", "tertiary", "tertiary_link":
		return rTertiary, 10
	case "residential", "unclassified", "living_street", "road", "busway":
		return rResidential, 8
	case "service":
		return rService, 4.5
	case "pedestrian":
		return rPedestrian, 7
	case "footway", "path", "bridleway", "track", "corridor":
		return rFootway, 2.5
	case "cycleway":
		return rCycleway, 2.5
	case "steps":
		return rSteps, 3
	}
	return 0, 0
}

func areaClass(t map[string]string) uint8 {
	switch {
	case t["natural"] == "water" || t["water"] != "" || t["waterway"] == "riverbank" || t["waterway"] == "dock" || t["waterway"] == "canal":
		return aWater
	case t["man_made"] == "bridge" || t["man_made"] == "pier":
		return aBridge
	case t["leisure"] == "pitch" || t["leisure"] == "track" || t["leisure"] == "stadium":
		return aPitch
	case t["leisure"] == "golf_course":
		return aGrass
	case t["leisure"] != "":
		return aPark
	case t["landuse"] == "forest" || t["natural"] == "wood" || t["natural"] == "scrub":
		return aWood
	case t["landuse"] == "cemetery":
		return aCemetery
	case t["landuse"] == "railway":
		return aRailway
	case t["landuse"] == "construction" || t["landuse"] == "brownfield":
		return aConstruction
	case t["landuse"] == "residential":
		return aGarden
	case t["landuse"] == "grass" || t["landuse"] == "meadow" || t["landuse"] == "village_green" || t["landuse"] == "recreation_ground" ||
		t["landuse"] == "allotments" || t["landuse"] == "flowerbed" || t["landuse"] == "greenfield" || t["natural"] == "grassland":
		return aGrass
	case t["amenity"] == "parking":
		return aParking
	case t["natural"] == "sand" || t["natural"] == "beach" || t["natural"] == "bare_rock":
		return aSand
	}
	return 0
}
