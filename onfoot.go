package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
)

// Walking around: the player's body inside a ship or station interior.

type Foot struct {
	Host     *Interior
	Ship     *Ship        // host is this ship's interior
	St       *StationInfo // host is this station
	Pos      Vec3         // feet, host local metres
	Vel      Vec3
	Yaw      float64 // 0 faces +Y, positive turns right
	Pitch    float64
	Crouch   bool
	crouch   float64
	Ground   bool
	bob      float64
	Seated   bool
	seatAt   Vec3
	look     int // item under the crosshair, -1 none
	Fade     float64
	fadeTo   func()
	Menu     int // 0 none, 1 fleet terminal
	lastZone string
	stepT    float64

	// outside on a planet or moon (nil: inside Host)
	Out   *Body
	oLoc  Vec3 // feet, body-fixed (km)
	hatch Vec3 // where the player stepped out, ship frame (m)
}

const (
	footR      = 0.3
	footH      = 1.8
	footHC     = 1.2
	stepHeight = 0.5
)

func (f *Foot) height() float64 { return footH - (footH-footHC)*f.crouch }

func (f *Foot) eye() Vec3 {
	h := 1.65 - (footH-footHC)*f.crouch
	if f.Seated {
		h = 1.15
	}
	return f.Pos.Add(V(0, 0, h+0.035*math.Sin(f.bob)))
}

func (f *Foot) basis() Quat {
	fw := V(math.Sin(f.Yaw)*math.Cos(f.Pitch), math.Cos(f.Yaw)*math.Cos(f.Pitch), math.Sin(f.Pitch))
	r := V(math.Cos(f.Yaw), -math.Sin(f.Yaw), 0)
	return QFromBasis(r, fw, r.Cross(fw))
}

// hostPose returns where the host interior is in the world (km, system local).
func (g *Game) hostPose(f *Foot) (Vec3, Quat) {
	if f.Ship != nil {
		return f.Ship.Pos(), f.Ship.Q
	}
	return f.St.Body.Pos, f.St.Body.Q
}

// ---------------------------------------------------------------------------
// Getting up and sitting down

// LeaveSeat puts the pilot on their feet next to the pilot seat.
func (g *Game) LeaveSeat() {
	s := g.Ship
	if s == nil || s.Spec.Layout == nil {
		g.Msg("This ship has no walkable deck")
		return
	}
	in := s.Interior()
	p := in.Pilot.Eye
	f := &Foot{Host: in, Ship: s, Pos: V(p.X, p.Y-0.9, in.AirFloor), Yaw: in.Pilot.Yaw + math.Pi, look: -1}
	if !g.footFree(f, f.Pos) {
		f.Pos = in.Spawn
	}
	g.Foot = f
	s.AutoAlign = false
	g.MouseFlight = false
	g.Msg("You leave the pilot seat. WASD walk, mouse look, E use, Shift run")
	g.Sfx(sfxClick, 1)
}

func (g *Game) takeSeat(s *Ship) {
	g.Ship = s
	g.Foot = nil
	g.Cam = CamCockpit
	g.camQ = s.Q
	msg := "You have the controls of the " + s.Spec.Name + "."
	if s.Docked != nil {
		msg += " G to undock."
	}
	g.Msg(msg)
	g.Sfx(sfxClick, 1)
}

// ---------------------------------------------------------------------------
// Movement

func (g *Game) footFree(f *Foot, p Vec3) bool {
	free := true
	lo := V(p.X-footR, p.Y-footR, p.Z+0.02)
	hi := V(p.X+footR, p.Y+footR, p.Z+f.height())
	f.Host.overlaps(lo, hi, func(int, Vec3, Vec3) { free = false })
	return free
}

func (g *Game) updateFoot(dt float64) {
	f := g.Foot
	in := f.Host
	h := g.held_
	bakePrio.Store(in)
	if f.Ship != nil {
		g.syncAirlock(f.Ship)
	}
	if f.Out != nil {
		// nobody inside: the doors close behind you
		g.doorsFor(in, V(1e5, 1e5, 1e5), dt)
	} else {
		g.updateDoors(f)
	}
	if f.Fade > 0 || f.fadeTo != nil {
		if f.fadeTo != nil {
			f.Fade += dt * 3
			if f.Fade >= 1 {
				f.Fade = 1
				fn := f.fadeTo
				f.fadeTo = nil
				fn()
			}
		} else {
			f.Fade = max(0, f.Fade-dt*2)
		}
	}
	// look with the keyboard (mouse look arrives as events)
	turn := 0.0
	if h("left") || h("j") {
		turn -= 1
	}
	if h("right") || h("l") {
		turn += 1
	}
	f.Yaw += turn * 2.2 * dt
	if h("up") || h("i") {
		f.Pitch += 1.6 * dt
	}
	if h("down") || h("k") {
		f.Pitch -= 1.6 * dt
	}
	f.Pitch = clamp(f.Pitch, -1.45, 1.45)
	if f.Menu != 0 {
		return
	}
	var mv Vec3
	if h("w") {
		mv.Y++
	}
	if h("s") {
		mv.Y--
	}
	if h("a") {
		mv.X--
	}
	if h("d") {
		mv.X++
	}
	if f.Seated {
		if mv.Len2() > 0 || h("space") {
			f.Seated = false
			f.Pos = f.seatAt
		} else {
			return
		}
	}
	speed := 4.2
	if h("shift") || g.runToggle {
		speed = 7.5
	}
	ct := 0.0
	if f.Crouch {
		ct = 1
		speed = 2.0
	} else if f.crouch > 0 && f.Out == nil {
		// stand up only if there is room
		lo := V(f.Pos.X-footR, f.Pos.Y-footR, f.Pos.Z+0.02)
		hi := V(f.Pos.X+footR, f.Pos.Y+footR, f.Pos.Z+footH)
		blocked := false
		in.overlaps(lo, hi, func(int, Vec3, Vec3) { blocked = true })
		if blocked {
			ct = 1
		}
	}
	f.crouch += (ct - f.crouch) * min(1, dt*10)
	fw := V(math.Sin(f.Yaw), math.Cos(f.Yaw), 0)
	rt := V(math.Cos(f.Yaw), -math.Sin(f.Yaw), 0)
	want := fw.Mul(mv.Y).Add(rt.Mul(mv.X))
	if want.Len2() > 0 {
		want = want.Norm().Mul(speed)
	}
	if f.Out != nil {
		g.updateOutdoor(f, want, dt)
		return
	}
	k := 12.0
	if !f.Ground {
		k = 2
	}
	a := min(1, k*dt)
	f.Vel.X += (want.X - f.Vel.X) * a
	f.Vel.Y += (want.Y - f.Vel.Y) * a
	f.Vel.Z -= 9.81 * dt
	if h("space") && f.Ground {
		f.Vel.Z = 4.3
		f.Ground = false
	}
	// conveyors (station walkways)
	var conv Vec3
	if f.St != nil && f.Ground {
		for _, c := range f.St.Conv {
			p := f.Pos
			if p.X >= c.Lo.X && p.X <= c.Hi.X && p.Y >= c.Lo.Y && p.Y <= c.Hi.Y && p.Z >= c.Lo.Z && p.Z <= c.Hi.Z {
				conv = c.Vel
			}
		}
	}
	d := f.Vel.Add(conv).Mul(dt)
	// substeps so fast movement can't pass through thin walls
	n := max(1, int(math.Ceil(d.Len()/0.15)))
	f.Ground = false
	for i := 0; i < n; i++ {
		g.moveAxis(f, 0, d.X/float64(n))
		g.moveAxis(f, 1, d.Y/float64(n))
		g.moveAxis(f, 2, d.Z/float64(n))
	}
	hs := math.Hypot(f.Vel.X, f.Vel.Y)
	if f.Ground && hs > 0.5 {
		f.bob += dt * hs * 2.1
		f.stepT += dt * hs
		if f.stepT > 1.6 {
			f.stepT = 0
			g.Sfx(sfxClick, 0.15)
		}
	}
	// fell out of the world
	if f.Pos.Z < in.lo.Z-20 {
		f.Pos, f.Vel = in.Spawn, Vec3{}
	}
	g.crossPortals(f)
	// what are we looking at?
	f.look = g.lookItem(f)
	if z := f.Host.ZoneAt(f.Pos.Add(V(0, 0, 1))); z != f.lastZone {
		f.lastZone = z
	}
}

func (g *Game) moveAxis(f *Foot, ax int, d float64) {
	if d == 0 {
		return
	}
	p := f.Pos
	setAxis(&p, ax, axisOf(p, ax)+d)
	hgt := f.height()
	lo := V(p.X-footR, p.Y-footR, p.Z)
	hi := V(p.X+footR, p.Y+footR, p.Z+hgt)
	if ax == 2 {
		f.Host.overlaps(lo, hi, func(i int, blo, bhi Vec3) {
			if d < 0 {
				p.Z = max(p.Z, bhi.Z)
				f.Ground = true
			} else {
				p.Z = min(p.Z, blo.Z-hgt)
			}
		})
		if p.Z != f.Pos.Z+d {
			f.Vel.Z = 0
		}
		f.Pos = p
		return
	}
	blocked := false
	stepTo := p.Z
	f.Host.overlaps(lo, hi, func(i int, blo, bhi Vec3) {
		if bhi.Z-f.Pos.Z <= stepHeight && bhi.Z > f.Pos.Z {
			stepTo = max(stepTo, bhi.Z)
			return
		}
		blocked = true
	})
	if !blocked && stepTo > p.Z {
		q := p
		q.Z = stepTo + 0.001
		if g.footFree(f, q) {
			f.Pos = q
			return
		}
		blocked = true
	}
	if !blocked {
		f.Pos = p
		return
	}
	if ax == 0 {
		f.Vel.X = 0
	} else {
		f.Vel.Y = 0
	}
}

// crossPortals moves the player into the docked ship or station when they
// step through an open airlock.
func (g *Game) crossPortals(f *Foot) {
	in := f.Host
	c := f.Pos.Add(V(0, 0, 0.9))
	for i := range in.Boxes {
		b := &in.Boxes[i]
		if b.Mat != MatPortal || b.Link < 0 {
			continue
		}
		l := in.Links[b.Link]
		outside := (!l.On || l.To == nil) && f.Ship != nil && f.Ship.ints == in && canGoOutside(f.Ship)
		if (!l.On || l.To == nil) && !outside {
			continue
		}
		if c.X < b.Min.X || c.X > b.Max.X || c.Y < b.Min.Y || c.Y > b.Max.Y || c.Z < b.Min.Z-0.5 || c.Z > b.Max.Z {
			continue
		}
		if outside {
			if f.fadeTo == nil {
				f.fadeTo = func() { g.stepOutside(f) }
			}
			return
		}
		fw := l.X.Dir(V(math.Sin(f.Yaw), math.Cos(f.Yaw), 0))
		f.Pos = l.X.Point(f.Pos)
		f.Vel = l.X.Dir(f.Vel)
		f.Yaw = math.Atan2(fw.X, fw.Y)
		f.Host = l.To
		// whose interior is it?
		f.Ship, f.St = nil, nil
		for _, s := range g.Fleet {
			if s.ints == l.To {
				f.Ship = s
			}
		}
		if f.Ship == nil {
			for _, si := range g.Stations {
				if si.Int == l.To {
					f.St = si
				}
			}
		} else {
			g.Ship = f.Ship
			g.Msg("Aboard the " + f.Ship.Spec.Name)
		}
		if f.St != nil {
			g.Msg("Welcome to " + f.St.Body.Name)
		}
		g.Sfx(sfxClick, 0.6)
		return
	}
}

// updateDoors opens doors near the player and keeps airlocks sealed when
// nothing is docked.
func (g *Game) updateDoors(f *Foot) {
	g.doorsFor(f.Host, f.Pos, 0.016)
	for _, l := range f.Host.Links {
		if l.On && l.To != nil {
			g.doorsFor(l.To, l.X.Point(f.Pos), 0.016)
		}
	}
}

func (g *Game) doorsFor(in *Interior, p Vec3, dt float64) {
	for _, d := range in.Doors {
		b := &in.Boxes[d.Box]
		c := d.Closed[0].Add(d.Closed[1]).Mul(0.5)
		dx := p.X - c.X
		dy := p.Y - c.Y
		near := dx*dx+dy*dy < 2.4*2.4 && math.Abs(p.Z+0.9-c.Z) < 2.5
		d.Want = near && !d.Locked
		target := 0.0
		if d.Want {
			target = 1
		}
		if d.Open != target {
			if d.Open == 0 && target == 1 {
				g.Sfx(sfxOpen, 0.35)
			}
			step := g.frameDt * 2.2
			if target > d.Open {
				d.Open = min(1, d.Open+step)
			} else {
				d.Open = max(0, d.Open-step)
			}
		}
		_ = b
	}
}

// lookItem finds the usable thing the player is facing.
func (g *Game) lookItem(f *Foot) int {
	eye := f.eye()
	fw := f.basis().Fwd()
	best, bd := -1, 1e9
	for i, it := range f.Host.Items {
		v := it.Pos.Sub(eye)
		d := v.Len()
		if it.Kind == ItemButton {
			// small targets: pick by aim, within arm's reach
			c := v.Mul(1 / max(d, 1e-6)).Dot(fw)
			if d < 1.9 && c > 0.9985 {
				if s := (1 - c) * 100; s < bd {
					best, bd = i, s
				}
			}
			continue
		}
		if d > it.Rad+0.6 {
			continue
		}
		c := v.Mul(1 / max(d, 1e-6)).Dot(fw)
		if d > 0.9 && c < 0.75 {
			continue
		}
		score := d * (2 - c)
		if score < bd {
			best, bd = i, score
		}
	}
	return best
}

func (g *Game) itemLabel(f *Foot, i int) string {
	it := f.Host.Items[i]
	if it.Kind == ItemButton {
		return g.buttonLabel(f.Host, f.Host.Buttons[it.Arg])
	}
	if it.Kind == ItemTram && f.St != nil && len(f.St.Trams) > 1 {
		n := (it.Arg + 1) % len(f.St.Trams)
		if n == 0 {
			return "Take the tram back to the concourse"
		}
		return "Take the tram to berth " + f.St.Ports[len(f.St.Ports)-len(f.St.Trams)+n].Name
	}
	return it.Label
}

// interact uses the thing under the crosshair.
func (g *Game) interact() {
	f := g.Foot
	if f.Out != nil {
		if g.nearHatch(f) && f.fadeTo == nil {
			f.fadeTo = func() { g.boardShip(f) }
		} else if f.fadeTo == nil {
			g.Msg("Walk back to the hatch of the " + f.Ship.Spec.Name + " to climb aboard")
		}
		return
	}
	if f.look < 0 {
		return
	}
	it := f.Host.Items[f.look]
	switch it.Kind {
	case ItemSeat:
		if f.Ship != nil {
			g.takeSeat(f.Ship)
		}
	case ItemButton:
		g.pressButton(f, f.Host.Buttons[it.Arg])
	case ItemConsole:
		if f.Ship != nil {
			g.Ship = f.Ship
			g.Con.Open = true
			g.Sfx(sfxOpen, 1)
		}
	case ItemCrewSeat:
		f.seatAt = f.Pos
		f.Seated = true
		f.Pos = V(it.Pos.X, it.Pos.Y, it.Pos.Z-0.9)
		f.Vel = Vec3{}
		g.Msg("You sit down. Move to stand up.")
	case ItemBed:
		f.fadeTo = func() {
			g.SimT += 3600
			g.Msg("You rest for an hour.")
		}
	case ItemVend:
		lines := []string{"Hot and strong. Just what you needed.", "The noodles are better than they have any right to be.", "Recycled water never tasted so good.", "The bartender slides it over without a word."}
		g.Msg(lines[int(g.now*7)%len(lines)])
		g.Sfx(sfxClick, 0.8)
	case ItemFleet:
		f.Menu = 1
		g.Sfx(sfxOpen, 0.8)
	case ItemService:
		n := 0
		for _, s := range g.Fleet {
			if s.Docked == f.St {
				s.Fuel, s.Hull = 100, 100
				s.Subs.H2 = s.Subs.Spec.H2Cap
				n++
			}
		}
		g.Msg(fmt.Sprintf("Refuelled and repaired %d docked ship(s).", n))
	case ItemInfo:
		if f.St != nil {
			g.Msg(f.St.Body.Name + ": " + f.St.Body.Desc + fmt.Sprintf(". %d berths.", len(f.St.Ports)))
		}
	case ItemMap:
		g.openNav()
	case ItemTram:
		if f.St == nil || len(f.St.Trams) < 2 {
			return
		}
		nxt := (it.Arg + 1) % len(f.St.Trams)
		dst := f.St.Trams[nxt]
		f.fadeTo = func() {
			f.Pos = dst.Add(V(0, -math.Copysign(1.5, dst.Y), 0))
			if nxt == 0 {
				f.Pos = dst.Add(V(1.5, 0, 0))
			}
			f.Vel = Vec3{}
			g.Msg("The tram glides along the pier.")
		}
	}
}

// ---------------------------------------------------------------------------
// Fleet terminal

func (g *Game) fleetKey(k string) bool {
	f := g.Foot
	if f == nil || f.Menu != 1 {
		return false
	}
	switch k {
	case "esc", "e", "E", "backspace":
		f.Menu = 0
		return true
	}
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		i := int(k[0] - '1')
		if i < len(g.Fleet) && f.St != nil {
			s := g.Fleet[i]
			switch {
			case s.Docked == f.St:
				g.Msg(fmt.Sprintf("The %s is already at gate %s.", s.Spec.Name, f.St.Ports[s.DockPort].Name))
			case g.Foot.Ship == s:
				g.Msg("You are aboard that ship.")
			default:
				if p := g.freePort(f.St, s); p >= 0 {
					g.dockAt(s, f.St, p)
					g.Msg(fmt.Sprintf("The %s has been brought to gate %s.", s.Spec.Name, f.St.Ports[p].Name))
					f.Menu = 0
				} else {
					g.Msg("No free berth here fits the " + s.Spec.Name)
				}
			}
		}
		return true
	}
	return true
}

// ---------------------------------------------------------------------------
// Keys

func (g *Game) footKeyDown(ev Event) bool {
	f := g.Foot
	k := ev.Key
	if f.Menu != 0 {
		return g.fleetKey(k)
	}
	switch strings.ToLower(k) {
	case "e", "f":
		g.interact()
		return true
	case "c":
		f.Crouch = !f.Crouch
		return true
	case "v":
		g.runToggle = !g.runToggle
		if g.runToggle {
			g.Msg("Run ON")
		} else {
			g.Msg("Run OFF")
		}
		return true
	case "m":
		return true
	case "y":
		return true
	case "u", "b", "o", "t", "x", "q", "r", "g":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Rendering

func (g *Game) renderFoot(dt float64) {
	f := g.Foot
	if f.Out != nil {
		g.renderOutdoor()
	} else {
		hp, hq := g.hostPose(f)
		var skip *Mesh
		if f.Ship != nil {
			skip = f.Ship.Mesh
		} else {
			skip = f.St.Body.Mesh
		}
		g.renderIndoor(f.Host, hp, hq, f.eye(), f.basis(), skip, f.Ship)
	}
	if f.Fade > 0 && g.R.gpuOn {
		g.R.G.fade = f.Fade
	} else if f.Fade > 0 {
		k := float32(1 - f.Fade)
		for i := range g.R.FB {
			c := &g.R.FB[i]
			c.R *= k
			c.G *= k
			c.B *= k
		}
	}
}

// renderIndoor draws space, then the interior over it, then the craft parked
// inside, then glare and bloom.
func (g *Game) renderIndoor(in *Interior, hp Vec3, hq Quat, eye Vec3, lq Quat, skip *Mesh, hostShip *Ship) {
	r := g.R
	s := g.Ship
	cq := hq.Mul(lq)
	pos := hp.Add(hq.Rotate(eye.Mul(0.001)))
	r.Sys = s.Sys
	r.CamPos = pos
	r.CamQ = cq
	r.T = g.SimT
	r.FOV = fovLevels[g.FOVIdx] * deg
	r.StarDim = daylightStarDim(s.Ref, pos, s.Sys.Star)
	r.Meshes = r.Meshes[:0]
	r.Player = PlayerInfo{}
	for _, fs := range g.Fleet {
		if fs == hostShip || fs.Sys != s.Sys {
			continue
		}
		v := fs.Pos().Sub(pos)
		if v.Len() > 300 {
			continue
		}
		glow := 0.0
		if fs == s && fs.Docked == nil && !fs.Landed {
			glow = max(0, fs.Thrust.Y) * 0.7
		}
		r.Meshes = append(r.Meshes, MeshInst{M: fs.Mesh, Pos: v, Q: fs.Q, Scale: 0.001, Glow: glow, Lit: r.sunVisibility(fs.Pos())})
	}
	g.addNPCMeshes(pos)
	r.QTEffect, r.JumpTint = 0, 0
	if hostShip != nil && hostShip.QS == QTravel {
		f := clamp(hostShip.QV/hostShip.QVmax, 0, 1)
		r.QTEffect = 0.25 + 0.55*f
	}
	r.Indoor = true
	r.NoPost = true
	r.Skip = skip
	// the interior first: the space picture is then traced only where it
	// shows through windows and open doors
	v := &IView{In: in, Eye: eye, R: lq.Right(), F: lq.Fwd(), U: lq.Up(), T: g.now, Reflect: !r.Adaptive}
	r.setupCamera()
	r.traceInterior(v)
	r.Render()
	r.beginOverlay()
	r.drawInterior()
	// craft parked in hangars
	for _, hs := range in.Hangar {
		zmin := meshMinZ(hs.Mesh)
		lp := hs.Pos.Add(V(0, 0, -zmin+0.4))
		q := hq.Mul(QAxisAngle(V(0, 0, 1), hs.Yaw))
		mp := hp.Add(hq.Rotate(lp.Mul(0.001))).Sub(pos)
		r.drawMesh(MeshInst{M: hs.Mesh, Pos: mp, Q: q, Scale: 0.001, Lit: 1, Indoor: true, KeyDir: hq.Up().Add(hq.Right().Mul(0.3)).Norm(), NoLights: false})
	}
	r.endOverlay()
	r.finishPost()
	r.Indoor = false
	r.NoPost = false
	r.Skip = nil
}

var (
	meshZMu    sync.Mutex
	meshZCache = map[*Mesh]float64{}
)

// meshMinZ is the lowest point of a mesh (its own units).
func meshMinZ(m *Mesh) float64 {
	meshZMu.Lock()
	defer meshZMu.Unlock()
	if z, ok := meshZCache[m]; ok {
		return z
	}
	z := 0.0
	for _, t := range m.Tris {
		z = min(z, min(t.A.Z, min(t.B.Z, t.C.Z)))
	}
	meshZCache[m] = z
	return z
}

func (g *Game) addNPCMeshes(pos Vec3) {
	r := g.R
	for _, n := range g.NPCs {
		if n.Anchor.Sys != g.Ship.Sys {
			continue
		}
		p, nq := n.state(g.SimT)
		v := p.Sub(pos)
		if v.Len() > 200 {
			continue
		}
		r.Meshes = append(r.Meshes, MeshInst{M: n.Mesh, Pos: v, Q: nq, Scale: 0.001, Glow: 0.5, Lit: 1})
	}
}
