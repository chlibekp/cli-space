package main

import (
	"math"
	"testing"
)

// flyLanding runs the landing computer for a ship until it lands or gives up
// (at most maxSim simulated seconds) and reports how it went.
func flyLanding(t *testing.T, g *Game, b *Body, site Vec3, name string, maxSim float64) {
	t.Helper()
	s := g.Ship
	g.startLander(b, site, name)
	if !s.AutoLand.On() {
		t.Fatalf("%s: landing computer did not engage (%v)", name, lastMsg(g))
	}
	const dt = 1.0 / 30
	t0 := g.SimT
	frames := 0
	maxHeat, minAGL := 0.0, math.Inf(1)
	for s.AutoLand.On() && g.SimT-t0 < maxSim && frames < 400000 {
		g.now += dt
		g.Update(dt)
		frames++
		maxHeat = max(maxHeat, s.Heat)
		if !s.Landed && s.Ref == b && s.AutoLand.Phase == lpFly && s.AutoLand.S > 0.5 && g.SimT-t0 > 20 {
			minAGL = min(minAGL, s.AGL())
		}
	}
	d := math.Acos(clamp(s.Rel.Norm().Dot(b.LocalToWorld(s.AutoLand.Site)), -1, 1)) * b.Radius * 1000
	t.Logf("%s on %s: landed=%v ref=%s dist=%.1f m impact=%.2f m/s hull=%.0f%% heat=%.2f sim=%.0f s frames=%d (%.0f s real) Δv left %.1f km/s, msg %q",
		s.Spec.Name, name, s.Landed, s.Ref.Name, d, s.LastImpact, s.Hull, maxHeat, g.SimT-t0, frames, float64(frames)*dt, s.DeltaV(), lastMsg(g))
	if s.AutoLand.On() {
		t.Errorf("%s: still flying after %.0f s (phase %d, %s, range %.1f km, alt %.1f km)", name, g.SimT-t0, s.AutoLand.Phase, s.AutoLand.Status, s.AutoLand.S, s.Altitude())
		return
	}
	if !s.Landed || s.Ref != b {
		t.Errorf("%s: not landed on %s (%s)", name, b.Name, lastMsg(g))
		return
	}
	if d > 60 {
		t.Errorf("%s: landed %.0f m from the site", name, d)
	}
	if s.LastImpact > 4 {
		t.Errorf("%s: touchdown at %.1f m/s", name, s.LastImpact)
	}
	if s.Hull < 100 {
		t.Errorf("%s: hull damaged (%.0f%%)", name, s.Hull)
	}
	if maxHeat > 0.8 {
		t.Errorf("%s: re-entry heating reached %.0f%%", name, maxHeat*100)
	}
	if minAGL < 0.02 {
		t.Errorf("%s: came within %.0f m of the ground on the way", name, minAGL*1000)
	}
}

func lastMsg(g *Game) string {
	if len(g.Msgs) == 0 {
		return ""
	}
	return g.Msgs[len(g.Msgs)-1].text
}

func landGame(t *testing.T, spec, loc int) *Game {
	t.Helper()
	loadTextures()
	u := NewUniverse()
	g := NewGame(u)
	g.T = &Term{Cols: 160, Rows: 50}
	g.Title = false
	g.Spawn(spec, loc)
	g.Foot = nil
	if g.Ship.Docked != nil {
		g.undock(g.Ship, true)
	}
	g.U.Update(g.SimT)
	g.Ship.updateRef(g)
	return g
}

func TestLanderOrbitToCity(t *testing.T) {
	g := landGame(t, 0, 1) // Kestrel near Meridian Station
	london := g.U.Find("London")
	b := london.Parent
	flyLanding(t, g, b, latLonVec(london.Lat, london.Lon), "London", 4*3600)
}

func TestLanderOrbitFarSide(t *testing.T) {
	g := landGame(t, 1, 1) // Wayfarer, site on the other side of Earth
	b := g.U.Find("Earth")
	u := b.WorldToLocal(g.Ship.Rel.Norm())
	flyLanding(t, g, b, u.Neg(), "antipode", 6*3600)
}

func TestLanderHop(t *testing.T) {
	g := landGame(t, 0, 5) // Kestrel landed at Heathrow
	paris := g.U.Find("Paris")
	flyLanding(t, g, paris.Parent, latLonVec(paris.Lat, paris.Lon), "Paris", 3*3600)
}

func TestLanderMoonFromEarth(t *testing.T) {
	g := landGame(t, 0, 1)
	moon := g.U.Find("Moon")
	flyLanding(t, g, moon, latLonVec(10, 60), "Moon", 3*3600)
}

func TestLanderHauler(t *testing.T) {
	g := landGame(t, 2, 1) // Atlas Hauler, weak on Earth
	tokyo := g.U.Find("Tokyo")
	flyLanding(t, g, tokyo.Parent, latLonVec(tokyo.Lat, tokyo.Lon), "Tokyo", 6*3600)
}

func TestLanderMars(t *testing.T) {
	g := landGame(t, 4, 3) // Bastion at Ares Gate
	mars := g.U.Find("Mars")
	flyLanding(t, g, mars, latLonVec(-5, 137), "Gale", 4*3600)
}

func TestLanderTooHeavy(t *testing.T) {
	g := landGame(t, 5, 1) // Leviathan cannot hover on Earth
	b := g.U.Find("Earth")
	g.startLander(b, latLonVec(0, 0), "test")
	if g.Ship.AutoLand.On() {
		t.Fatal("landing computer engaged for a ship that cannot hover")
	}
}
