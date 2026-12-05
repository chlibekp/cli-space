package main

import (
	"math/rand"
	"testing"
)

// BenchmarkInteriorTrace times primary rays through the station and ship
// interiors from the places people stand.
func BenchmarkInteriorTrace(b *testing.B) {
	loadTextures()
	u := NewUniverse()
	g := NewGame(u)
	g.sunlitStations()
	g.U.Update(g.SimT)
	g.Spawn(0, 0)
	var ins []*Interior
	ins = append(ins, g.Foot.Host)
	for _, s := range g.Fleet {
		ins = append(ins, s.Interior())
	}
	type ray struct {
		in   *Interior
		o, d Vec3
	}
	rng := rand.New(rand.NewSource(1))
	var rays []ray
	for _, in := range ins {
		var origins []Vec3
		origins = append(origins, in.Spawn.Add(V(0, 0, 1.7)), in.Pilot.Eye)
		for _, it := range in.Items {
			origins = append(origins, it.Pos.Add(V(0, 0, 0.6)))
		}
		for _, o := range origins {
			for k := 0; k < 2000; k++ {
				d := V(rng.NormFloat64(), rng.NormFloat64(), rng.NormFloat64()*0.4).Norm()
				rays = append(rays, ray{in, o, d})
			}
		}
	}
	b.Logf("%d interiors, %d rays, station %d boxes", len(ins), len(rays), len(ins[0].Boxes))
	b.ResetTimer()
	n := 0
	for i := 0; i < b.N; i++ {
		r := &rays[i%len(rays)]
		if _, ok := r.in.trace(r.o, r.d, 1e-4, 5000, -1, false); ok {
			n++
		}
	}
	_ = n
}
