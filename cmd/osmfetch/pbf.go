package main

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/paulmach/osm"
	"github.com/paulmach/osm/osmpbf"
)

type ll struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// wanted reports whether a feature's tags are used by the converter.
func wanted(t map[string]string) bool {
	if t == nil {
		return false
	}
	if _, ok := t["building"]; ok {
		return true
	}
	if _, ok := t["building:part"]; ok {
		return true
	}
	if _, ok := t["highway"]; ok {
		return true
	}
	switch t["railway"] {
	case "rail", "light_rail", "tram", "subway", "narrow_gauge":
		return true
	}
	return areaClass(t) != 0
}

func tagMap(ts osm.Tags) map[string]string {
	if len(ts) == 0 {
		return nil
	}
	m := make(map[string]string, len(ts))
	for _, t := range ts {
		m[t.Key] = t.Value
	}
	return m
}

func scan(path string, nodes, ways, rels bool, f func(osm.Object)) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	sc := osmpbf.New(context.Background(), fh, runtime.GOMAXPROCS(0))
	defer sc.Close()
	sc.SkipNodes = !nodes
	sc.SkipWays = !ways
	sc.SkipRelations = !rels
	for sc.Scan() {
		f(sc.Object())
	}
	return sc.Err()
}

// loadPBF reads the features of a place from an OSM PBF extract, in the same
// shape as Overpass "out geom" elements.
func loadPBF(path string, p place) ([]elem, error) {
	s, w, n, e := bbox(p)
	// a margin so features crossing the edge keep their shape
	ms := (n - s) * 0.12
	me := (e - w) * 0.12
	s, w, n, e = s-ms, w-me, n+ms, e+me
	inBox := func(lat, lon float64) bool { return lat >= s && lat <= n && lon >= w && lon <= e }

	// relations first: which member ways they need
	type relInfo struct {
		tags    map[string]string
		members []osm.Member
	}
	var rels []relInfo
	needWay := map[osm.WayID]bool{}
	err := scan(path, false, false, true, func(o osm.Object) {
		r := o.(*osm.Relation)
		t := tagMap(r.Tags)
		if t["type"] != "multipolygon" || !wanted(t) {
			return
		}
		rels = append(rels, relInfo{t, r.Members})
		for _, m := range r.Members {
			if m.Type == osm.TypeWay {
				needWay[osm.WayID(m.Ref)] = true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	fmt.Printf("%s: %d multipolygons\n", p.name, len(rels))

	// nodes in the box
	coords := map[osm.NodeID]ll{}
	var out []elem
	err = scan(path, true, false, false, func(o osm.Object) {
		nd := o.(*osm.Node)
		if !inBox(nd.Lat, nd.Lon) {
			return
		}
		coords[nd.ID] = ll{nd.Lat, nd.Lon}
		if nd.Tags.Find("natural") == "tree" {
			out = append(out, elem{Type: "node", Lat: nd.Lat, Lon: nd.Lon})
		}
	})
	if err != nil {
		return nil, err
	}
	fmt.Printf("%s: %d nodes in the box\n", p.name, len(coords))

	// ways
	wayGeom := map[osm.WayID][]ll{}
	err = scan(path, false, true, false, func(o osm.Object) {
		wy := o.(*osm.Way)
		t := tagMap(wy.Tags)
		need := needWay[wy.ID]
		if !need && !wanted(t) {
			return
		}
		g := make([]ll, 0, len(wy.Nodes))
		missing := 0
		for _, wn := range wy.Nodes {
			if c, ok := coords[wn.ID]; ok {
				g = append(g, c)
			} else {
				missing++
			}
		}
		if len(g) < 2 || missing > len(wy.Nodes)/2 {
			return
		}
		if need {
			wayGeom[wy.ID] = g
		}
		if wanted(t) {
			el := elem{Type: "way", Tags: t}
			el.Geometry = g
			out = append(out, el)
		}
	})
	if err != nil {
		return nil, err
	}
	for _, r := range rels {
		el := elem{Type: "relation", Tags: r.tags}
		for _, m := range r.members {
			if m.Type != osm.TypeWay {
				continue
			}
			g, ok := wayGeom[osm.WayID(m.Ref)]
			if !ok {
				continue
			}
			el.Members = append(el.Members, member{Type: "way", Role: m.Role, Geometry: g})
		}
		if len(el.Members) > 0 {
			out = append(out, el)
		}
	}
	fmt.Printf("%s: %d features\n", p.name, len(out))
	return out, nil
}
