package main

import (
	"math"
	"testing"
)

// walkTo steers the player toward target (host local) until within r metres
// or until the host changes; it reports whether it arrived.
func walkTo(g *Game, target func() Vec3, r float64, maxT float64) bool {
	host := g.Foot.Host
	g.held = map[string]float64{"w": math.Inf(1)}
	defer func() { g.held = map[string]float64{} }()
	for t := 0.0; t < maxT; t += 1.0 / 60 {
		f := g.Foot
		if f.Host != host {
			return true
		}
		d := target().Sub(f.Pos)
		d.Z = 0
		if d.Len() < r {
			return true
		}
		f.Yaw = math.Atan2(d.X, d.Y)
		g.Update(1.0 / 60)
	}
	return false
}

// TestWalkAboard walks from the concourse in front of each gate, through the
// collar and the airlock, into every docked ship and up to its pilot seat.
func TestWalkAboard(t *testing.T) {
	loadTextures()
	u := NewUniverse()
	g := NewGame(u)
	g.sunlitStations()
	g.U.Update(g.SimT)
	g.Spawn(0, 0)
	for _, s := range g.Fleet {
		if s.Docked == nil {
			t.Errorf("%s not docked", s.Spec.Name)
			continue
		}
		si := s.Docked
		p := si.Ports[s.DockPort]
		f := &Foot{Host: si.Int, St: si, look: -1}
		f.Pos = V(p.Base-p.Out.X*3.5, p.Pos.Y, p.Pos.Z-1.1)
		g.Foot = f
		// through the collar into the ship
		if !walkTo(g, func() Vec3 { return p.Pos.Add(p.Out.Mul(3)) }, 0.3, 60) || g.Foot.Host != s.ints {
			t.Errorf("%s: stuck at %v in the collar of gate %s (door open %.2f)", s.Spec.Name, g.Foot.Pos, p.Name, p.Door.Open)
			continue
		}
		in := s.ints
		// through the airlock chamber and the inner door, then to the helm
		pts := []Vec3{in.Airlock.Add(V(1.2, 0, 0)), in.Airlock.Add(V(4.2, 0, 0)), V(0, in.Airlock.Y, in.AirFloor)}
		for k, q := range pts {
			if !walkTo(g, func() Vec3 { return q }, 0.35, 60) {
				t.Errorf("%s: stuck at %v on the way to waypoint %d %v (zone %q)", s.Spec.Name, g.Foot.Pos, k, q, in.ZoneAt(g.Foot.Pos.Add(V(0, 0, 1))))
				break
			}
		}
	}
}

// TestDoorways checks that nothing solid stands in front of or behind any
// door: the floor must be clear for a person to pass.
func TestDoorways(t *testing.T) {
	loadTextures()
	u := NewUniverse()
	var ins []*Interior
	for _, sp := range ShipSpecs {
		if sp.Layout != nil {
			ins = append(ins, BuildShipInterior(sp))
		}
	}
	for _, n := range []string{"Meridian Station", "Selene Relay", "Ares Gate", "Cassini Deep"} {
		if b := u.Find(n); b != nil {
			ins = append(ins, BuildStation(b).Int)
		}
	}
	for _, in := range ins {
		for _, d := range in.Doors {
			lo, hi := d.Closed[0], d.Closed[1]
			c := lo.Add(hi).Mul(0.5)
			ax := 1 - d.Axis // across the wall
			half := (axisOf(hi, d.Axis) - axisOf(lo, d.Axis)) / 2
			for _, side := range []float64{-1, 1} {
				var a, b Vec3
				setAxis(&a, d.Axis, axisOf(c, d.Axis)-half+0.15)
				setAxis(&b, d.Axis, axisOf(c, d.Axis)+half-0.15)
				t0 := axisOf(c, ax) + side*0.2
				t1 := axisOf(c, ax) + side*1.1
				setAxis(&a, ax, math.Min(t0, t1))
				setAxis(&b, ax, math.Max(t0, t1))
				a.Z, b.Z = lo.Z+0.05, lo.Z+1.9
				in.overlaps(a, b, func(i int, blo, bhi Vec3) {
					t.Errorf("%s: door %q blocked by box %d (mat %d) %v..%v", in.Name, d.Name, i, in.Boxes[i].Mat, blo, bhi)
				})
			}
		}
	}
}

// reach floods the floor at height z from start on a 0.2 m grid, treating
// unlocked doors as open, and returns a test for "a standing player can get
// within r of p".
func reach(g *Game, in *Interior, start Vec3) func(p Vec3, r float64) bool {
	saved := make([]float64, len(in.Doors))
	for i, d := range in.Doors {
		saved[i] = d.Open
		if !d.Locked || d.Airlock {
			d.Open = 1
		}
	}
	defer func() {
		for i, d := range in.Doors {
			d.Open = saved[i]
		}
	}()
	const cs = 0.2
	lo, hi := in.lo, in.hi
	nx, ny := int((hi.X-lo.X)/cs)+1, int((hi.Y-lo.Y)/cs)+1
	seen := make([]bool, nx*ny)
	f := &Foot{Host: in}
	z := start.Z
	cell := func(x, y int) Vec3 { return V(lo.X+float64(x)*cs, lo.Y+float64(y)*cs, z) }
	sx, sy := int((start.X-lo.X)/cs+0.5), int((start.Y-lo.Y)/cs+0.5)
	q := [][2]int{{sx, sy}}
	seen[sy*nx+sx] = true
	var pts []Vec3
	for len(q) > 0 {
		c := q[0]
		q = q[1:]
		pts = append(pts, cell(c[0], c[1]))
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			x, y := c[0]+d[0], c[1]+d[1]
			if x < 0 || y < 0 || x >= nx || y >= ny || seen[y*nx+x] {
				continue
			}
			seen[y*nx+x] = true
			if g.footFree(f, cell(x, y)) {
				q = append(q, [2]int{x, y})
			}
		}
	}
	return func(p Vec3, r float64) bool {
		for _, c := range pts {
			if math.Hypot(c.X-p.X, c.Y-p.Y) < r && math.Abs(c.Z+1.0-p.Z) < 1.8 {
				return true
			}
		}
		return false
	}
}

// TestShipReach checks that every seat, console and door of every ship can
// be reached on foot from the airlock.
func TestShipReach(t *testing.T) {
	loadTextures()
	g := NewGame(NewUniverse())
	for _, sp := range ShipSpecs {
		if sp.Layout == nil {
			continue
		}
		in := BuildShipInterior(sp)
		ok := reach(g, in, V(in.Airlock.X+1.0, in.Airlock.Y, in.AirFloor))
		for _, it := range in.Items {
			if it.Kind == ItemButton {
				continue
			}
			if !ok(it.Pos, it.Rad+0.5) {
				t.Errorf("%s: cannot reach %q at %v", sp.Name, it.Label, it.Pos)
			}
		}
		for _, d := range in.Doors {
			c := d.Closed[0].Add(d.Closed[1]).Mul(0.5)
			if !ok(c, 0.5) {
				t.Errorf("%s: cannot reach door %q", sp.Name, d.Name)
			}
		}
	}
}

// TestStationReach checks every gate, kiosk and seat of each station can be
// reached from the concourse.
func TestStationReach(t *testing.T) {
	loadTextures()
	u := NewUniverse()
	g := NewGame(u)
	for _, n := range []string{"Meridian Station", "Selene Relay", "Ares Gate", "Cassini Deep"} {
		b := u.Find(n)
		if b == nil {
			continue
		}
		si := BuildStation(b)
		in := si.Int
		ok := reach(g, in, in.Spawn)
		for _, it := range in.Items {
			if it.Kind == ItemButton {
				continue
			}
			if !ok(it.Pos, it.Rad+0.5) {
				t.Errorf("%s: cannot reach %q at %v", n, it.Label, it.Pos)
			}
		}
		for _, p := range si.Ports {
			if !ok(p.Pos.Sub(p.Out.Mul(0.5)), 0.5) {
				t.Errorf("%s: cannot reach gate %s", n, p.Name)
			}
		}
	}
}
