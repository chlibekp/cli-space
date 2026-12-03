package main

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
)

// Lightmaps bake on one background goroutine, one interior at a time, the one
// the player is in first.
var (
	bakeMu      sync.Mutex
	bakePending []*Interior
	bakeRunning bool
	bakePrio    atomic.Pointer[Interior]
)

func queueBake(in *Interior) {
	bakeMu.Lock()
	defer bakeMu.Unlock()
	bakePending = append(bakePending, in)
	if !bakeRunning {
		bakeRunning = true
		go bakeWorker()
	}
}

func bakeWorker() {
	for {
		bakeMu.Lock()
		if len(bakePending) == 0 {
			bakeRunning = false
			bakeMu.Unlock()
			return
		}
		k := 0
		if p := bakePrio.Load(); p != nil {
			for i, in := range bakePending {
				if in == p {
					k = i
				}
			}
		}
		in := bakePending[k]
		bakePending = append(bakePending[:k], bakePending[k+1:]...)
		bakeMu.Unlock()
		in.Bake()
	}
}

// Docking: stations have berths (Port) at the end of collar corridors. A ship
// docks with its port-side airlock against the collar door; then the two
// interiors are joined and you can walk from one into the other.

// Interior returns (building on first use) the ship's walkable deck.
func (s *Ship) Interior() *Interior {
	if s.ints == nil && s.Spec.Layout != nil {
		s.ints = BuildShipInterior(s.Spec)
		queueBake(s.ints)
	}
	return s.ints
}

// Station returns the station's interior and berths.
func (g *Game) Station(b *Body) *StationInfo {
	if g.Stations == nil {
		g.Stations = map[*Body]*StationInfo{}
	}
	si := g.Stations[b]
	if si == nil {
		si = BuildStation(b)
		g.Stations[b] = si
		queueBake(si.Int)
	}
	return si
}

// dockXform maps ship-local metres to station-local metres for a ship docked at port.
func dockXform(s *Ship, p *Port) Xform {
	q := QIdent()
	if p.Out.X < 0 {
		q = QAxisAngle(V(0, 0, 1), math.Pi)
	}
	ref := s.Interior().Airlock
	return Xform{q, p.Pos.Sub(q.Rotate(ref))}
}

// shipBox is the ship's bounding box in its own metres.
func shipBox(s *Ship) (Vec3, Vec3) {
	lo := V(math.Inf(1), math.Inf(1), math.Inf(1))
	hi := lo.Neg()
	tris := s.Mesh.Tris
	if c := s.Mesh.Core; c > 0 && c <= len(tris) {
		tris = tris[:c] // the hull without antennas and other greebles
	}
	for _, t := range tris {
		for _, v := range []Vec3{t.A, t.B, t.C} {
			lo, hi = vmin(lo, v), vmax(hi, v)
		}
	}
	return lo, hi
}

func xformBox(x Xform, lo, hi Vec3) (Vec3, Vec3) {
	a := V(math.Inf(1), math.Inf(1), math.Inf(1))
	b := a.Neg()
	for i := 0; i < 8; i++ {
		p := V(lo.X, lo.Y, lo.Z)
		if i&1 != 0 {
			p.X = hi.X
		}
		if i&2 != 0 {
			p.Y = hi.Y
		}
		if i&4 != 0 {
			p.Z = hi.Z
		}
		q := x.Point(p)
		a, b = vmin(a, q), vmax(b, q)
	}
	return a, b
}

func boxesOverlap(a0, a1, b0, b1 Vec3) bool {
	return a0.X < b1.X && a1.X > b0.X && a0.Y < b1.Y && a1.Y > b0.Y && a0.Z < b1.Z && a1.Z > b0.Z
}

// fits reports whether ship s can dock at port i without hitting the station
// or other docked ships.
func (g *Game) fits(si *StationInfo, s *Ship, i int) bool {
	p := si.Ports[i]
	if p.Ship != nil && p.Ship != s || s.Spec.Length > p.MaxLen || s.Spec.Layout == nil {
		return false
	}
	lo, hi := shipBox(s)
	a0, a1 := xformBox(dockXform(s, p), lo, hi)
	a0, a1 = a0.Add(V(1, 1, 1)), a1.Sub(V(1, 1, 1))
	for _, k := range si.KeepOut {
		if boxesOverlap(a0, a1, k[0], k[1]) {
			return false
		}
	}
	// the hub itself: ships must stay outside the hull line
	for j, q := range si.Ports {
		if j == i || q.Ship == nil || q.Ship == s {
			continue
		}
		l2, h2 := shipBox(q.Ship)
		b0, b1 := xformBox(dockXform(q.Ship, q), l2, h2)
		if boxesOverlap(a0, a1, b0, b1) {
			return false
		}
	}
	return true
}

func (g *Game) freePort(si *StationInfo, s *Ship) int {
	// prefer the smallest berth that fits
	best, bl := -1, math.Inf(1)
	for i, p := range si.Ports {
		if g.fits(si, s, i) && p.MaxLen < bl {
			best, bl = i, p.MaxLen
		}
	}
	return best
}

// dockAt clamps ship s to berth i, joining the interiors.
func (g *Game) dockAt(s *Ship, si *StationInfo, i int) {
	if s.Docked != nil {
		g.undock(s, false)
	}
	p := si.Ports[i]
	in := s.Interior()
	x := dockXform(s, p)
	s.Docked, s.DockPort, s.DockX = si, i, x
	s.DockReq = nil
	s.AutoDock = false
	p.Ship = s
	si.Int.Links[p.Link] = Link{To: in, X: x.Inv(), On: true}
	in.Links[0] = Link{To: si.Int, X: x, On: true}
	p.Door.Locked = false
	for _, d := range in.Doors {
		if d.Airlock {
			d.Locked = false
		}
	}
	s.QS = QIdle
	s.Landed = false
	s.Throttle = 0
	s.AutoAlign = false
	g.updateDocked(s)
}

func (g *Game) undock(s *Ship, push bool) {
	si := s.Docked
	if si == nil {
		return
	}
	p := si.Ports[s.DockPort]
	p.Ship = nil
	p.Door.Locked = true
	si.Int.Links[p.Link].On = false
	in := s.Interior()
	in.Links[0].On = false
	for _, d := range in.Doors {
		if d.Airlock {
			d.Locked = true
		}
	}
	b := si.Body
	s.Docked = nil
	if push {
		out := b.Q.Rotate(p.Out)
		s.RelVel = s.RelVel.Add(out.Mul(0.004))
		s.Frame = s.RelVel
	}
}

// updateDocked keeps a docked ship clamped to its berth as the station moves.
func (g *Game) updateDocked(s *Ship) {
	b := s.Docked.Body
	x := s.DockX
	pos := b.Pos.Add(b.Q.Rotate(x.T.Mul(0.001)))
	s.Sys = b.Sys
	s.Ref = b.Parent
	s.Rel = pos.Sub(s.Ref.Pos)
	s.RelVel = b.Vel.Sub(s.Ref.Vel)
	s.Frame = s.RelVel
	s.Q = b.Q.Mul(x.Q)
	s.AngVel = Vec3{}
	s.Thrust = Vec3{}
	s.Heat = 0
}

// ---------------------------------------------------------------------------
// Requesting a berth and the docking autopilot

// nearestStation returns the closest station within maxKm of the ship.
func (g *Game) nearestStation(s *Ship, maxKm float64) *Body {
	var best *Body
	bd := maxKm
	for _, b := range s.Sys.Bodies {
		if b.Kind != KStation {
			continue
		}
		if d := b.Pos.Sub(s.Pos()).Len(); d < bd {
			best, bd = b, d
		}
	}
	return best
}

// RequestDock handles G in flight: undock, request a berth, or start/stop the
// docking autopilot.
func (g *Game) RequestDock() {
	s := g.Ship
	if s.Docked != nil {
		name := s.Docked.Ports[s.DockPort].Name
		g.undock(s, true)
		g.Msg("Clamps released from gate " + name + ". Clear to manoeuvre.")
		g.Sfx(sfxBoom, 0.3)
		return
	}
	if s.DockReq != nil {
		if !s.AutoDock {
			s.AutoDock = true
			s.AutoAlign = false
			s.autoInit = false
			g.Msg(fmt.Sprintf("Docking computer engaged: approaching gate %s", s.DockReq.Name))
		} else {
			s.AutoDock = false
			s.DockReq = nil
			g.Msg("Docking request cancelled")
		}
		return
	}
	if s.QS != QIdle {
		g.Msg("Cannot request docking during quantum travel")
		return
	}
	if s.Spec.Layout == nil {
		g.Msg("This ship cannot dock")
		return
	}
	b := g.nearestStation(s, 12)
	if b == nil {
		g.Msg("No station within 12 km. Quantum to a station first (N, then B).")
		return
	}
	si := g.Station(b)
	i := g.freePort(si, s)
	if i < 0 {
		g.Msg(b.Name + ": no free berth fits a " + s.Spec.Class)
		return
	}
	s.DockReq = si.Ports[i]
	s.dockSt = si
	s.dockIdx = i
	g.Target = b
	g.Msg(fmt.Sprintf("%s: cleared to dock at gate %s. Press G for the docking computer or fly in by hand.", b.Name, s.DockReq.Name))
	g.Sfx(sfxOpen, 0.6)
}

// dockLocal returns the ship's position (m) and orientation in the station frame.
func dockLocal(s *Ship, b *Body) (Vec3, Quat) {
	qi := b.Q.Conj()
	return qi.Rotate(s.Pos().Sub(b.Pos).Mul(1000)), qi.Mul(s.Q)
}

// dockGuidance: distance (m) from the docking point, alignment error (rad),
// closing speed (m/s, + approaching) and the approach point.
func (g *Game) dockGuidance(s *Ship) (dist, align, closing float64, ok bool) {
	if s.DockReq == nil || s.dockSt == nil {
		return 0, 0, 0, false
	}
	b := s.dockSt.Body
	x := dockXform(s, s.DockReq)
	pl, ql := dockLocal(s, b)
	dist = pl.Sub(x.T).Len()
	dq := x.Q.Mul(ql.Conj())
	align = 2 * math.Acos(clamp(math.Abs(dq.W), 0, 1))
	// station frame velocity of the ship
	rel := s.Vel().Sub(b.Vel).Mul(1000)
	toT := b.Q.Rotate(x.T.Sub(pl)).Norm()
	closing = rel.Dot(toT)
	return dist, align, closing, true
}

// updateDocking runs the docking computer and the manual capture check.
func (g *Game) updateDocking(s *Ship, in Input, dt float64) {
	if s.DockReq == nil {
		return
	}
	si := s.dockSt
	b := si.Body
	if s.DockReq.Ship != nil && s.DockReq.Ship != s {
		s.DockReq, s.AutoDock = nil, false
		return
	}
	if b.Pos.Sub(s.Pos()).Len() > 20 {
		s.DockReq, s.AutoDock = nil, false
		g.Msg("Docking clearance expired: too far from the station")
		return
	}
	x := dockXform(s, s.DockReq)
	pl, ql := dockLocal(s, b)
	if s.AutoDock {
		if s.autoInit {
			pl, ql = s.autoPL, s.autoQL
		}
		if in.Pitch != 0 || in.Yaw != 0 || in.Roll != 0 || in.ThrUp || in.ThrDown || in.StrafeX != 0 || in.StrafeZ != 0 {
			s.AutoDock = false
			g.Msg("Docking computer disengaged: manual control")
			return
		}
		lo, hi := shipBox(s)
		clear := math.Max(hi.X-lo.X, 20)*0.6 + 40
		appr := x.T.Add(s.DockReq.Out.Mul(clear))
		var tgt Vec3
		if s.dockPhase == 0 {
			tgt = appr
		} else {
			tgt = x.T
		}
		d := tgt.Sub(pl)
		dl := d.Len()
		vmax := math.Min(250, 2+dl*0.35)
		if s.dockPhase == 1 {
			vmax = math.Min(6, 0.6+dl*0.25)
		}
		step := math.Min(dl, vmax*dt)
		var np Vec3
		if dl > 1e-6 {
			np = pl.Add(d.Mul(step / dl))
		} else {
			np = pl
		}
		k := math.Min(1, dt*0.6)
		if s.dockPhase == 1 {
			k = math.Min(1, dt*2)
		}
		nq := QSlerp(ql, x.Q, k)
		s.autoPL, s.autoQL, s.autoInit = np, nq, true
		s.Rel = b.Pos.Add(b.Q.Rotate(np.Mul(0.001))).Sub(s.Ref.Pos)
		s.RelVel = b.Vel.Sub(s.Ref.Vel).Add(b.Q.Rotate(d.Mul(vmax / math.Max(dl, 1) * 0.001)))
		s.Frame = b.Vel.Sub(s.Ref.Vel)
		s.Q = b.Q.Mul(nq)
		s.AngVel = Vec3{}
		ang := 2 * math.Acos(clamp(math.Abs(x.Q.Mul(nq.Conj()).W), 0, 1))
		if s.dockPhase == 0 && dl < 1.5 && ang < 2*deg {
			s.dockPhase = 1
			g.Msg("Final approach")
		}
		if s.dockPhase == 1 && dl < 0.05 {
			g.dockAt(s, si, s.dockIdx)
			g.Msg(fmt.Sprintf("Docked at %s, gate %s. Y to leave the seat and walk.", b.Name, si.Ports[s.dockIdx].Name))
			g.Sfx(sfxBoom, 0.5)
			s.dockPhase = 0
		}
		return
	}
	s.dockPhase = 0
	dist, align, _, _ := g.dockGuidance(s)
	rel := s.Vel().Sub(b.Vel).Mul(1000).Len()
	if dist < 4 && align < 12*deg && rel < 3 {
		g.dockAt(s, si, s.dockIdx)
		g.Msg("Docking clamps engaged at gate " + si.Ports[s.dockIdx].Name)
		g.Sfx(sfxBoom, 0.5)
	}
}

// ---------------------------------------------------------------------------
// Fleet

// setupFleet creates the player's ships. The chosen ship is active; the rest
// wait at Meridian Station.
func (g *Game) setupFleet(active *Ship) {
	g.Fleet = []*Ship{}
	for _, sp := range ShipSpecs {
		if sp == active.Spec {
			g.Fleet = append(g.Fleet, active)
			continue
		}
		g.Fleet = append(g.Fleet, NewShip(sp))
	}
	home := g.U.Find("Meridian Station")
	if home == nil {
		return
	}
	si := g.Station(home)
	// big ships first so they get the berths that fit them
	order := make([]*Ship, 0, len(g.Fleet))
	for i := len(g.Fleet) - 1; i >= 0; i-- {
		order = append(order, g.Fleet[i])
	}
	for _, s := range order {
		if s == active && !g.startDocked {
			continue
		}
		if p := g.freePort(si, s); p >= 0 {
			g.dockAt(s, si, p)
		}
	}
}

// updateFleet moves docked ships with their stations and lets idle ships coast.
func (g *Game) updateFleet(dt, simDt float64) {
	for _, s := range g.Fleet {
		if s == g.Ship && g.Foot == nil {
			continue
		}
		if s.Docked != nil {
			g.updateDocked(s)
			continue
		}
		if s == g.Ship {
			continue // updated in Game.Update
		}
		if !s.Landed && s.Ref != nil {
			s.coast(simDt)
		}
	}
}

// bakeAllSync bakes every interior built so far (for screenshots).
func (g *Game) bakeAllSync() {
	for _, s := range g.Fleet {
		if s.ints != nil {
			for s.ints.baking.Load() && !s.ints.baked.Load() {
				s.ints.bakeMu.Lock()
				s.ints.bakeMu.Unlock()
			}
			s.ints.Bake()
		}
	}
	for _, si := range g.Stations {
		for si.Int.baking.Load() && !si.Int.baked.Load() {
			si.Int.bakeMu.Lock()
			si.Int.bakeMu.Unlock()
		}
		si.Int.Bake()
	}
}

// debugBoard puts the player on foot aboard a fleet ship (screenshots).
func (g *Game) debugBoard(name string) {
	for _, s := range g.Fleet {
		if s.Spec.Name == name || (len(name) > 2 && len(s.Spec.Name) >= len(name) && s.Spec.Name[:len(name)] == name) {
			g.Ship = s
			in := s.Interior()
			g.Foot = &Foot{Host: in, Ship: s, Pos: in.Spawn, look: -1}
			return
		}
	}
}
