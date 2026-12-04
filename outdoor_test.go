package main

import (
	"math"
	"testing"
)

// TestWalkOutside lands every walkable ship at Heathrow, walks from the helm
// out through the airlock onto the ground, strolls about, and climbs back in.
func TestWalkOutside(t *testing.T) {
	loadTextures()
	for i, sp := range ShipSpecs {
		if sp.Layout == nil {
			continue
		}
		u := NewUniverse()
		g := NewGame(u)
		g.U.Update(g.SimT)
		g.Spawn(i, 5)
		s := g.Ship
		g.Update(1.0 / 60)
		g.LeaveSeat()
		in := s.Interior()
		// big ships are long: start them by the inner airlock door
		// (TestWalkAboard covers the way from there to the helm)
		pts := []Vec3{V(0, in.Airlock.Y, in.AirFloor), in.Airlock.Add(V(4.2, 0, 0))}
		if math.Abs(in.Pilot.Eye.Y-in.Airlock.Y) > 20 {
			g.Foot.Pos = V(in.Airlock.X+4.2, in.Airlock.Y, in.AirFloor)
			pts = nil
		}
		pts = append(pts, in.Airlock.Add(V(1.2, 0, 0)), in.Airlock.Add(V(-1.5, 0, 0)))
		out := false
		for k, q := range pts {
			if !walkTo(g, func() Vec3 { return q }, 0.35, 30) && k < len(pts)-1 {
				t.Errorf("%s: stuck at %v on the way to waypoint %d %v", sp.Name, g.Foot.Pos, k, q)
				break
			}
			if g.Foot.Out != nil {
				out = true
				break
			}
		}
		// the fade finishes the step outside
		for n := 0; n < 60 && !out; n++ {
			g.Update(1.0 / 60)
			out = g.Foot.Out != nil
		}
		if !out {
			t.Errorf("%s: did not get outside (at %v, airlock %v)", sp.Name, g.Foot.Pos, in.Airlock)
			continue
		}
		f := g.Foot
		b := f.Out
		onGround := func() bool {
			return math.Abs(f.oLoc.Len()-g.groundAt(b, f.oLoc))*1000 < 0.05
		}
		for n := 0; n < 60; n++ {
			g.Update(1.0 / 60)
		}
		if !onGround() {
			t.Errorf("%s: not standing on the ground outside (%.2f m above)", sp.Name, (f.oLoc.Len()-g.groundAt(b, f.oLoc))*1000)
		}
		if g.nearHatch(f) == false {
			t.Errorf("%s: stepped out away from the hatch", sp.Name)
		}
		// walk away for five seconds
		start := f.oLoc
		g.held = map[string]float64{"w": math.Inf(1)}
		for n := 0; n < 300; n++ {
			g.Update(1.0 / 60)
		}
		g.held = map[string]float64{}
		for n := 0; n < 30; n++ {
			g.Update(1.0 / 60)
		}
		if d := f.oLoc.Sub(start).Len() * 1000; d < 15 || d > 25 {
			t.Errorf("%s: walked %.1f m in 5 s", sp.Name, d)
		}
		if !onGround() {
			t.Errorf("%s: not on the ground after walking", sp.Name)
		}
		// jump: up and back down
		top := 0.0
		for n := 0; n < 120; n++ {
			if n == 0 {
				g.held = map[string]float64{"space": math.Inf(1)}
			} else {
				g.held = map[string]float64{}
			}
			g.Update(1.0 / 60)
			top = max(top, (f.oLoc.Len()-g.groundAt(b, f.oLoc))*1000)
		}
		if top < 0.7 || top > 1.3 || !onGround() {
			t.Errorf("%s: jump reached %.2f m (on ground after: %v)", sp.Name, top, onGround())
		}
		// back to the hatch and aboard
		hatch := shipToLocal(s, f.hatch)
		g.held = map[string]float64{"w": math.Inf(1)}
		for n := 0; n < 600 && !g.nearHatch(f); n++ {
			e, nn, _ := enuAt(f.oLoc)
			d := hatch.Sub(f.oLoc)
			f.Yaw = math.Atan2(d.Dot(e), d.Dot(nn))
			g.Update(1.0 / 60)
		}
		g.held = map[string]float64{}
		if !g.nearHatch(f) {
			t.Errorf("%s: could not walk back to the hatch", sp.Name)
			continue
		}
		g.interact()
		for n := 0; n < 60; n++ {
			g.Update(1.0 / 60)
		}
		if f.Out != nil || f.Host != s.ints || !g.footFree(f, f.Pos) {
			t.Errorf("%s: not back aboard (out %v, pos %v)", sp.Name, f.Out != nil, f.Pos)
		}
	}
}
