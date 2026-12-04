package main

import (
	"fmt"
	"math"
	"os"
	"sync"
)

// Walking on the surface of a planet or moon. When the ship is landed the
// outer airlock door opens; stepping through it puts the player on the ground
// beside the ship. The feet are kept as a body-fixed position (km), so the
// player turns with the planet like the landed ship does; movement happens in
// the local east/north/up frame.

// enuAt returns the local east, north and up directions (body-fixed) at a
// body-fixed point.
func enuAt(l Vec3) (e, n, u Vec3) {
	u = l.Norm()
	e = V(0, 0, 1).Cross(u)
	if e.Len2() < 1e-12 {
		e = V(1, 0, 0) // at a pole
	}
	e = e.Norm()
	n = u.Cross(e)
	return
}

// rotAbout rotates v by angle a about the unit axis k.
func rotAbout(v, k Vec3, a float64) Vec3 {
	c, s := math.Cos(a), math.Sin(a)
	return v.Mul(c).Add(k.Cross(v).Mul(s)).Add(k.Mul(k.Dot(v) * (1 - c)))
}

// groundAt returns the distance from the body's centre to whatever the player
// would stand on at body-fixed point l (km): the terrain, or a roof near the
// camera on Earth, where buildings are traced in 3D.
func (g *Game) groundAt(b *Body, l Vec3) float64 {
	w := b.LocalToWorld(l)
	if gc := curGround; gc != nil && gc.on3D && gc.b == b {
		// the ground context was made at the last frame's time: find where the
		// point was then
		wt := rotAbout(w, b.AZ, -b.Omega*(g.SimT-gc.t))
		return b.SurfaceRadius(w) + gc.roofBelow(wt)/1000
	}
	return b.GroundRadius(w)
}

// ---------------------------------------------------------------------------
// The landed ship's hull as columns: for collision while walking around it

type hullMap struct {
	x0, y0, cell float64
	nx, ny       int
	lo, hi       []float32 // per column: lowest and highest hull point (m, ship frame)
}

var (
	hullMu   sync.Mutex
	hullMaps = map[*Mesh]*hullMap{}
)

func hullMapFor(m *Mesh) *hullMap {
	hullMu.Lock()
	defer hullMu.Unlock()
	if h, ok := hullMaps[m]; ok {
		return h
	}
	lo, hi := V(1e9, 1e9, 1e9), V(-1e9, -1e9, -1e9)
	for _, t := range m.Tris {
		for _, p := range [3]Vec3{t.A, t.B, t.C} {
			lo = V(min(lo.X, p.X), min(lo.Y, p.Y), min(lo.Z, p.Z))
			hi = V(max(hi.X, p.X), max(hi.Y, p.Y), max(hi.Z, p.Z))
		}
	}
	h := &hullMap{cell: 0.3}
	if len(m.Tris) == 0 {
		hullMaps[m] = h
		return h
	}
	h.x0, h.y0 = lo.X-h.cell, lo.Y-h.cell
	h.nx = int((hi.X-lo.X)/h.cell) + 3
	h.ny = int((hi.Y-lo.Y)/h.cell) + 3
	h.lo = make([]float32, h.nx*h.ny)
	h.hi = make([]float32, h.nx*h.ny)
	for i := range h.lo {
		h.lo[i], h.hi[i] = 1e9, -1e9
	}
	put := func(x, y, z float64) {
		i, j := int((x-h.x0)/h.cell), int((y-h.y0)/h.cell)
		if i < 0 || j < 0 || i >= h.nx || j >= h.ny {
			return
		}
		k := j*h.nx + i
		h.lo[k] = min(h.lo[k], float32(z))
		h.hi[k] = max(h.hi[k], float32(z))
	}
	for _, t := range m.Tris {
		// edges (catch walls seen edge-on from above)
		for _, e := range [3][2]Vec3{{t.A, t.B}, {t.B, t.C}, {t.C, t.A}} {
			d := e[1].Sub(e[0])
			n := int(math.Hypot(d.X, d.Y)/(h.cell*0.5)) + 1
			for s := 0; s <= n; s++ {
				p := e[0].Add(d.Mul(float64(s) / float64(n)))
				put(p.X, p.Y, p.Z)
			}
		}
		// the face over every column centre it covers
		x0, x1 := min(t.A.X, min(t.B.X, t.C.X)), max(t.A.X, max(t.B.X, t.C.X))
		y0, y1 := min(t.A.Y, min(t.B.Y, t.C.Y)), max(t.A.Y, max(t.B.Y, t.C.Y))
		den := (t.B.Y-t.C.Y)*(t.A.X-t.C.X) + (t.C.X-t.B.X)*(t.A.Y-t.C.Y)
		if math.Abs(den) < 1e-9 {
			continue
		}
		for j := int((y0 - h.y0) / h.cell); j <= int((y1-h.y0)/h.cell); j++ {
			cy := h.y0 + (float64(j)+0.5)*h.cell
			for i := int((x0 - h.x0) / h.cell); i <= int((x1-h.x0)/h.cell); i++ {
				cx := h.x0 + (float64(i)+0.5)*h.cell
				a := ((t.B.Y-t.C.Y)*(cx-t.C.X) + (t.C.X-t.B.X)*(cy-t.C.Y)) / den
				b := ((t.C.Y-t.A.Y)*(cx-t.C.X) + (t.A.X-t.C.X)*(cy-t.C.Y)) / den
				c := 1 - a - b
				if a < 0 || b < 0 || c < 0 {
					continue
				}
				put(cx, cy, a*t.A.Z+b*t.B.Z+c*t.C.Z)
			}
		}
	}
	hullMaps[m] = h
	return h
}

// spans calls fn with the hull span of every column under a footprint of
// radius r around (x, y).
func (h *hullMap) spans(x, y, r float64, fn func(lo, hi float64)) {
	if h.nx == 0 {
		return
	}
	i0, i1 := int(math.Floor((x-r-h.x0)/h.cell)), int(math.Floor((x+r-h.x0)/h.cell))
	j0, j1 := int(math.Floor((y-r-h.y0)/h.cell)), int(math.Floor((y+r-h.y0)/h.cell))
	for j := max(j0, 0); j <= min(j1, h.ny-1); j++ {
		for i := max(i0, 0); i <= min(i1, h.nx-1); i++ {
			k := j*h.nx + i
			if h.lo[k] <= h.hi[k] {
				fn(float64(h.lo[k]), float64(h.hi[k]))
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Stepping out and back in

// canGoOutside says whether the ship is resting on ground you can walk on.
func canGoOutside(s *Ship) bool {
	return s != nil && s.Landed && s.Docked == nil && s.Ref != nil && s.Ref.Solid() && s.Spec.Layout != nil && !onWater(s)
}

// onWater says whether a landed ship floats on Earth's open water.
func onWater(s *Ship) bool {
	if s.Ref.Surf != SEarth || earthLand == nil {
		return false
	}
	u, v := latLonUV(latLonOf(s.landLoc.Norm()))
	return earthLand.Sample(u, v) < 0.5
}

// syncAirlock opens the outer door when the ship touches down and seals it
// again for flight.
func (g *Game) syncAirlock(s *Ship) {
	if s == nil || s.ints == nil || s.Docked != nil {
		return
	}
	landed := canGoOutside(s)
	if landed == s.airLanded {
		return
	}
	s.airLanded = landed
	for _, d := range s.ints.Doors {
		if !d.Airlock {
			continue
		}
		d.Locked = !landed
		switch {
		case landed:
			d.Lock = ""
		case s.Landed && onWater(s):
			d.Lock = "Outer door sealed: open water outside"
		default:
			d.Lock = "Outer door sealed: the ship is not docked or landed"
		}
	}
}

// shipToLocal converts a point in the landed ship's frame (m) to body-fixed km.
func shipToLocal(s *Ship, p Vec3) Vec3 {
	return s.landLoc.Add(s.landQ.Rotate(p.Mul(0.001)))
}

// localToShip converts a body-fixed point (km) to the landed ship's frame (m).
func localToShip(s *Ship, l Vec3) Vec3 {
	return s.landQ.Conj().Rotate(l.Sub(s.landLoc)).Mul(1000)
}

// hatchSpot finds where the player stands on the ground outside the outer
// airlock door: straight out from the door until clear of the hull (or of its
// overhang, for very wide hulls).
func (g *Game) hatchSpot(s *Ship) Vec3 {
	in := s.Interior()
	hm := hullMapFor(s.Mesh)
	b := s.Ref
	p := in.Airlock
	var best Vec3
	for k := 0; k < 160; k++ {
		q := V(p.X-0.5-float64(k)*0.25, p.Y, 0)
		l := shipToLocal(s, q)
		gr := g.groundAt(b, l)
		feet := localToShip(s, l.Norm().Mul(gr)).Z
		// clear of the hull, so you see the ship when you turn round (and
		// failing that, at least with room to stand)
		clear := true
		hm.spans(q.X, q.Y, footR+0.6, func(lo, hi float64) {
			if k < 120 || hi > feet+stepHeight && lo < feet+footH+0.2 {
				clear = false
			}
		})
		best = V(q.X, q.Y, feet)
		if clear {
			break
		}
	}
	return best
}

// stepOutside moves the player from the airlock onto the ground.
func (g *Game) stepOutside(f *Foot) {
	s := f.Ship
	b := s.Ref
	sp := g.hatchSpot(s)
	l := shipToLocal(s, V(sp.X, sp.Y, 0))
	l = l.Norm().Mul(g.groundAt(b, l))
	f.Out = b
	f.oLoc = l
	f.hatch = sp
	f.Vel = Vec3{}
	f.Ground = true
	f.Seated = false
	f.look = -1
	// face away from the ship
	e, n, _ := enuAt(l)
	d := s.landQ.Rotate(V(-1, 0, 0))
	f.Yaw = math.Atan2(d.Dot(e), d.Dot(n))
	f.Pitch = 0
	f.lastZone = ""
	g.Ship = s
	gs := b.GM / (l.Len() * l.Len()) * 1000 / 9.80665
	switch {
	case b.Surf == SEarth:
		g.Msg(fmt.Sprintf("You climb down onto %s. Fresh air, at last. E at the hatch to board.", b.Name))
	case b.Atmo != nil:
		g.Msg(fmt.Sprintf("Helmet sealed. You step out onto %s, %.2f g. E at the hatch to board.", b.Name, gs))
	default:
		g.Msg(fmt.Sprintf("Suit sealed against the vacuum. You step out onto %s, %.2f g. E at the hatch to board.", b.Name, gs))
	}
	g.Sfx(sfxOpen, 0.6)
}

// boardShip takes the player from the ground back into the airlock.
func (g *Game) boardShip(f *Foot) {
	s := f.Ship
	in := s.Interior()
	f.Out = nil
	f.Host = in
	f.Pos = V(in.Airlock.X+0.25+1.0, in.Airlock.Y, in.AirFloor)
	if !g.footFree(f, f.Pos) {
		f.Pos = in.Spawn
	}
	f.Vel = Vec3{}
	f.Yaw = math.Pi / 2
	f.Pitch = 0
	g.Msg("Aboard the " + s.Spec.Name + ". Airlock cycling.")
	g.Sfx(sfxClick, 0.6)
}

// nearHatch says whether the player outside is close enough to climb aboard.
func (g *Game) nearHatch(f *Foot) bool {
	if f.Out == nil || f.Ship == nil || !f.Ship.Landed {
		return false
	}
	p := localToShip(f.Ship, f.oLoc)
	return math.Hypot(p.X-f.hatch.X, p.Y-f.hatch.Y) < 3.5 && math.Abs(p.Z-f.hatch.Z) < 4
}

// ---------------------------------------------------------------------------
// Moving outside

// outFloor looks at the ground and the hull under a footprint at body-fixed
// point l with the feet at radius feet (km). It returns the height of the
// highest surface the player stands on or can step onto, relative to the feet
// (m), the lowest overhead hull above the head (m, relative), and whether
// something too tall to step onto is in the way.
func (g *Game) outFloor(f *Foot, l Vec3, feet float64) (floor, ceil float64, blocked bool) {
	b := f.Out
	floor = (g.groundAt(b, l) - feet) * 1000
	if floor > stepHeight {
		blocked = true
	}
	ceil = math.Inf(1)
	s := f.Ship
	if s == nil || !s.Landed || s.Ref != b {
		return
	}
	p := localToShip(s, l.Norm().Mul(feet))
	if p.X*p.X+p.Y*p.Y > (s.Mesh.Radius+5)*(s.Mesh.Radius+5) {
		return
	}
	hgt := f.height()
	hullMapFor(s.Mesh).spans(p.X, p.Y, footR, func(lo, hi float64) {
		lo -= p.Z
		hi -= p.Z
		switch {
		case hi <= 0.02:
			floor = max(floor, hi)
		case lo >= hgt-0.02:
			ceil = min(ceil, lo)
		case hi <= stepHeight:
			floor = max(floor, hi)
		default:
			blocked = true
		}
	})
	return
}

// moveOutdoor moves the player by d (m, local east/north/up).
func (g *Game) moveOutdoor(f *Foot, d Vec3, dt float64) {
	wasGround := f.Ground
	f.Ground = false
	n := max(1, int(math.Ceil(math.Hypot(d.X, d.Y)/0.15)))
	for i := 0; i < n; i++ {
		e, nn, _ := enuAt(f.oLoc)
		feet := f.oLoc.Len()
		step := func(h Vec3) bool {
			l := f.oLoc.Add(e.Mul(h.X / 1000)).Add(nn.Mul(h.Y / 1000))
			l = l.Norm().Mul(feet)
			fl, _, bl := g.outFloor(f, l, feet)
			if bl {
				return false
			}
			if fl > 0 {
				l = l.Norm().Mul(feet + fl/1000)
			} else if wasGround && fl > -0.4 {
				// follow the ground down slopes and steps
				l = l.Norm().Mul(feet + fl/1000)
				f.Ground = true
			}
			f.oLoc = l
			return true
		}
		h := V(d.X/float64(n), d.Y/float64(n), 0)
		if !step(h) {
			// slide along whatever is in the way
			if !step(V(h.X, 0, 0)) {
				f.Vel.X = 0
			}
			if !step(V(0, h.Y, 0)) {
				f.Vel.Y = 0
			}
		}
	}
	// vertical
	feet := f.oLoc.Len() + d.Z/1000
	fl, cl, _ := g.outFloor(f, f.oLoc, feet)
	switch {
	case fl >= 0:
		feet += fl / 1000
		f.Ground = true
		if f.Vel.Z < 0 {
			f.Vel.Z = 0
		}
	case d.Z > 0 && cl < f.height():
		feet -= (f.height() - cl) / 1000
		f.Vel.Z = 0
	case f.Ground:
		// stood on the ground found by the horizontal step
	}
	f.oLoc = f.oLoc.Norm().Mul(feet)
}

// gravityAt is the surface gravity (m/s²) at a body-fixed point.
func gravityAt(b *Body, l Vec3) float64 {
	r := l.Len()
	if r <= 0 || b.GM <= 0 {
		return 9.81
	}
	return b.GM / (r * r) * 1000
}

// updateOutdoor runs walking on the surface, once the shared code in
// updateFoot has worked out the wished-for velocity.
func (g *Game) updateOutdoor(f *Foot, want Vec3, dt float64) {
	h := g.held_
	k := 12.0
	if !f.Ground {
		k = 2
	}
	gv := gravityAt(f.Out, f.oLoc)
	// low gravity: less grip to change direction
	k *= clamp(math.Sqrt(gv/9.81), 0.35, 1)
	a := min(1, k*dt)
	f.Vel.X += (want.X - f.Vel.X) * a
	f.Vel.Y += (want.Y - f.Vel.Y) * a
	f.Vel.Z -= gv * dt
	if h("space") && f.Ground {
		f.Vel.Z = 4.3
		f.Ground = false
	}
	g.moveOutdoor(f, f.Vel.Mul(dt), dt)
	hs := math.Hypot(f.Vel.X, f.Vel.Y)
	if f.Ground && hs > 0.5 {
		f.bob += dt * hs * 2.1 * clamp(math.Sqrt(gv/9.81), 0.5, 1)
		f.stepT += dt * hs
		if f.stepT > 1.6 {
			f.stepT = 0
			if f.Out.Atmo != nil {
				g.Sfx(sfxClick, 0.12)
			}
		}
	}
	// the ship took off without you (or something else went wrong): back aboard
	if f.Ship == nil || !f.Ship.Landed || f.Ship.Ref != f.Out {
		g.boardShip(f)
		return
	}
	// fell through the world: put the feet back on the ground
	if gr := g.groundAt(f.Out, f.oLoc); f.oLoc.Len() < gr-0.05 {
		f.oLoc = f.oLoc.Norm().Mul(gr)
		f.Vel = Vec3{}
	}
	f.look = -1
}

// outdoorPose returns the eye position (km, system local) and view rotation
// while walking outside.
func (g *Game) outdoorPose(f *Foot) (Vec3, Quat) {
	b := f.Out
	e, n, u := enuAt(f.oLoc)
	eh := f.eye().Sub(f.Pos).Z
	eye := f.oLoc.Add(u.Mul(eh / 1000))
	pos := b.Pos.Add(b.LocalToWorld(eye))
	eq := QFromBasis(b.LocalToWorld(e), b.LocalToWorld(n), b.LocalToWorld(u))
	return pos, eq.Mul(f.basis())
}

// renderOutdoor draws the world from the eyes of the player standing outside.
func (g *Game) renderOutdoor() {
	f := g.Foot
	r := g.R
	s := f.Ship
	pos, q := g.outdoorPose(f)
	r.Sys = s.Sys
	r.CamPos = pos
	r.CamQ = q
	r.T = g.SimT
	r.FOV = fovLevels[g.FOVIdx] * deg
	r.StarDim = daylightStarDim(f.Out, pos, s.Sys.Star)
	r.Meshes = r.Meshes[:0]
	r.Player = PlayerInfo{On: true, M: s.Mesh, Pos: s.Pos().Sub(pos), Q: s.Q}
	lightsOff := s.Subs.Cons[PLights].Ratio() < 0.5
	if !lightsOff && s.Ref.Surf == SEarth {
		r.Player.Lamp = 1
	}
	r.Meshes = append(r.Meshes, MeshInst{M: s.Mesh, Pos: s.Pos().Sub(pos), Q: s.Q, Scale: 0.001, Lit: r.sunVisibility(s.Pos()), NoLights: lightsOff})
	g.addNPCMeshes(pos)
	for _, fs := range g.Fleet {
		if fs == s || fs.Sys != s.Sys || fs.Ref == nil {
			continue
		}
		v := fs.Pos().Sub(pos)
		if v.Len() > 300 {
			continue
		}
		r.Meshes = append(r.Meshes, MeshInst{M: fs.Mesh, Pos: v, Q: fs.Q, Scale: 0.001, Lit: r.sunVisibility(fs.Pos())})
	}
	r.QTEffect, r.JumpTint = 0, 0
	r.Render()
}

// latLon gives the latitude and longitude (degrees) of a body-fixed point.
func latLon(b *Body, l Vec3) (float64, float64) {
	return latLonOf(l.Norm())
}

func fmtLatLon(lat, lon float64) string {
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	return fmt.Sprintf("%.4f°%s %.4f°%s", lat, ns, lon, ew)
}

// debugOutside lands the ship where it is and puts the player on the ground
// beside it (screenshots). at is "x,y": a spot in the ship's frame (m).
func (g *Game) debugOutside(at string) {
	s := g.Ship
	b := s.Ref
	if s.Spec.Layout == nil || b == nil || !b.Solid() || s.Docked != nil {
		return
	}
	if !s.Landed {
		surf := b.GroundRadius(s.Rel) + s.rideHeight()
		s.Rel = s.Rel.Norm().Mul(surf - 1e-6)
		s.RelVel = b.AZ.Mul(b.Omega).Cross(s.Rel)
		s.QS = QIdle
		s.checkGround(g)
	}
	s.settleLanded()
	s.Q = QFromBasis(b.AX, b.AY, b.AZ).Mul(s.landQ).Norm()
	f := &Foot{Host: s.Interior(), Ship: s, look: -1}
	g.Foot = f
	g.syncAirlock(s)
	g.stepOutside(f)
	if at != "" {
		var x, y float64
		fmt.Sscanf(at, "%f,%f", &x, &y)
		l := shipToLocal(s, V(x, y, 0))
		f.oLoc = l.Norm().Mul(g.groundAt(b, l))
		// face the ship
		e, n, _ := enuAt(f.oLoc)
		d := s.landLoc.Sub(f.oLoc)
		f.Yaw = math.Atan2(d.Dot(e), d.Dot(n))
	}
	if os.Getenv("CLISPACE_OUTDBG") != "" {
		w := b.LocalToWorld(f.oLoc)
		sun := s.Sys.Star.Pos.Sub(b.Pos.Add(w)).Norm()
		fmt.Fprintf(os.Stderr, "ship AGL %.1f m, feet %.1f m above terrain, terrain %.1f m, hatch %v, mesh R %.1f, sun elevation %.1f°\n",
			s.AGL()*1000, (f.oLoc.Len()-b.GroundRadius(w))*1000, b.terrainAt(w)*1000, f.hatch, s.Mesh.Radius, math.Asin(sun.Dot(w.Norm()))/deg)
	}
}
