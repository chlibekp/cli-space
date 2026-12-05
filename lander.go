package main

import (
	"fmt"
	"math"
	"strings"
)

// ---------------------------------------------------------------------------
// Landing computer: flies the ship from wherever it is to a chosen spot on a
// planet or moon and sets it down there by itself.
//
// It picks the site (the targeted city, the ground under the crosshair, or a
// sunlit spot on the targeted world), quantum travels to a parking orbit on
// the great circle through the site, far enough back to brake, then follows
// one guidance law in the planet's rotating frame: cruise along the orbit,
// brake on a profile that keeps re-entry heating moderate, glide down while
// clearing the terrain ahead, come to a hover over the site and descend
// vertically to touchdown. Starting from a station it undocks first; landed
// or deep in an atmosphere it climbs out before spooling the quantum drive.

type landPhase int

const (
	lpOff      landPhase = iota
	lpDepart             // backing out of a station berth
	lpClimb              // climbing out of the atmosphere before quantum travel
	lpQuantum            // quantum travel to the parking orbit
	lpFly                // guided flight: orbit, braking, entry and approach
	lpTerminal           // vertical descent onto the site
)

// landHeat is the re-entry heating the profile allows (the HUD shows heat
// as a percentage; 1 is a full plasma glow).
const landHeat = 0.45

// landHover is the height above the site where the approach ends and the
// vertical descent starts (km).
const landHover = 0.06

// Lander is the landing computer's state.
type Lander struct {
	Phase  landPhase
	Body   *Body
	Site   Vec3 // body-fixed unit vector to the landing site
	Name   string
	arrive Vec3  // body-fixed quantum arrival point (km)
	from   *Body // station left at the start
	climbR float64
	// the site was checked for clear ground (cities: not on a roof)
	refined    bool
	manualWarp bool // the player set the time warp during the landing
	autoWarp   bool // the landing computer raised the time warp
	longWay    bool // follow the orbit the long way round (cheaper than reversing)

	// per-frame guidance data (see prepare)
	siteW   Vec3    // site direction (world) at the start of the frame
	tsub    float64 // simulated time since the start of the frame
	rSite   float64 // radius of the ship's centre resting at the site (km)
	ride    float64 // height of the ship's centre above its landing gear (km)
	rPark   float64 // parking orbit radius (km)
	floor   float64 // highest ground radius ahead (km)
	gnd     float64 // ground radius under the ship (km)
	aBrk    float64 // braking deceleration of the profile (km/s²)
	aVert   float64 // vertical deceleration margin (km/s²)
	capF    float64 // thrust capabilities (km/s²)
	capB    float64
	capS    float64
	capU    float64
	cmd     Vec3    // last commanded thrust acceleration (world, km/s²)
	heading Vec3    // horizontal direction the nose points along
	pitch   float64 // current nose-up angle of the flight attitude
	coast   float64 // simulated seconds of unpowered cruise ahead

	// readouts
	S, V, Alt, VS, ETA float64
	Status             string
}

// flying reports whether the guidance is steering the ship this frame.
func (l *Lander) flying() bool {
	return l.Phase == lpDepart || l.Phase == lpClimb || l.Phase == lpFly || l.Phase == lpTerminal
}

func (l *Lander) On() bool { return l.Phase != lpOff }

// landParkAlt is the parking orbit altitude above a body's surface (km).
func landParkAlt(b *Body) float64 {
	if b.Atmo != nil {
		return b.Atmo.H * 1.4
	}
	return clamp(b.Radius*0.02, 15, 60)
}

// thrustCaps is the ship's acceleration along each body axis now (km/s²),
// without boost: forward, back, strafe, up.
func (s *Ship) thrustCaps() (f, b, st, u float64) {
	sp := s.Spec
	pm, pr := s.perf()
	f, b = sp.AccFwd/1000*pm, sp.AccBack/1000*pm
	st, u = sp.AccStrafe/1000*pr, sp.AccUp/1000*pr
	if glim := s.Subs.GLimit * g0 / 1000; glim > 0 {
		f, b, st, u = min(f, glim), min(b, glim), min(st, glim), min(u, glim)
	}
	return
}

// Pitch range of the landing attitude: nose down to nose high, as a lander
// leans back to brake with its main engine and up thrusters together.
const (
	landPitchMin = -30 * deg
	landPitchMax = 75 * deg
)

// liftCap is the most upward acceleration the ship can make with its nose
// pitched within the landing attitude range (km/s²).
func liftCap(f, u float64) float64 {
	best := 0.0
	for th := landPitchMin; th <= landPitchMax+1e-9; th += 0.5 * deg {
		best = max(best, f*math.Sin(th)+u*math.Cos(th))
	}
	return best
}

// ---------------------------------------------------------------------------
// Engaging

// ToggleLander starts the landing computer or switches it off.
func (g *Game) ToggleLander() {
	s := g.Ship
	l := &s.AutoLand
	if l.On() {
		if l.Phase == lpQuantum {
			switch s.QS {
			case QSpool:
				s.QS = QIdle
				g.Effects.Spool = 0
			case QTravel:
				l.Phase = lpOff // exitTravel must not hand over to the guidance
				s.exitTravel(g, false)
			}
		}
		g.stopLander("Landing computer off")
		return
	}
	if g.Foot != nil {
		return
	}
	if s.QS != QIdle {
		g.Msg("Landing computer: wait until quantum travel has finished")
		return
	}
	b, site, name, ok := g.pickLandingSite()
	if !ok {
		return
	}
	g.startLander(b, site, name)
}

// startLander engages the landing computer for a site (body-fixed unit
// vector) on body b.
func (g *Game) startLander(b *Body, site Vec3, name string) {
	s := g.Ship
	l := &s.AutoLand
	if !b.Solid() || b.Kind == KStar {
		g.Msg(fmt.Sprintf("Landing computer: %s has no solid surface to land on", b.Name))
		return
	}
	if s.Subs.H2 <= 0 {
		g.Msg("Landing computer: no propellant")
		return
	}
	cf, _, _, cu := s.thrustCaps()
	rs := b.SurfaceRadius(b.LocalToWorld(site))
	gs := b.GM / (rs * rs)
	if lift := liftCap(cf, cu); lift < gs*1.1 {
		g.Msg(fmt.Sprintf("Landing computer: the %s cannot hover on %s (lift %.2f g, surface gravity %.2f g)",
			s.Spec.Name, b.Name, lift*1000/g0, gs*1000/g0))
		return
	}
	if s.Landed && s.Ref == b && s.Rel.Norm().Dot(b.LocalToWorld(site)) > math.Cos(0.15/b.Radius) {
		g.Msg("Landing computer: already down at " + name)
		return
	}
	*l = Lander{Body: b, Site: site, Name: name}
	s.AutoDock, s.DockReq, s.AutoAlign = false, nil, false
	s.Subs.Hold = HoldOff
	where := name
	if !strings.Contains(name, b.Name) {
		where += " on " + b.Name
	}
	if dv := g.landDeltaV(); dv > s.DeltaV() {
		g.Msg(fmt.Sprintf("Landing computer: Δv may run short (about %s needed, %s left)", fmtSpeed(dv), fmtSpeed(s.DeltaV())))
	}
	g.Msg("Landing computer engaged: " + where)
	g.Sfx(sfxOpen, 0.6)
	if s.Docked != nil {
		l.from = s.Docked.Body
		g.undock(s, true)
		l.Phase = lpDepart
		return
	}
	g.landerPlan()
}

func (g *Game) stopLander(msg string) {
	s := g.Ship
	l := &s.AutoLand
	if l.autoWarp && !l.manualWarp {
		g.WarpIdx = 0
	}
	l.Phase = lpOff
	s.Frame = s.RelVel
	s.Throttle = 0
	s.AngVel = Vec3{}
	if msg != "" {
		g.Msg(msg)
	}
}

// landerPlan picks the next phase from where the ship is: guided flight when
// it is near the body already, otherwise quantum travel to the parking orbit
// (after climbing out of an atmosphere or off the ground).
func (g *Game) landerPlan() {
	s := g.Ship
	l := &s.AutoLand
	b := l.Body
	alt := g.targetPos(b, s).Sub(s.Pos()).Len() - b.Radius
	near := s.Ref == b && alt < max(6*landParkAlt(b), 0.5*b.Radius)
	if near {
		// fly there under power when the site is close, or when the ship
		// is already in an orbit that passes over it; anything else (a
		// change of orbital plane, a long hop) is far cheaper by quantum
		// travel to a parking orbit through the site
		S := math.Acos(clamp(s.Rel.Norm().Dot(b.LocalToWorld(l.Site)), -1, 1)) * b.Radius
		if S < max(0.12*b.Radius, 300) || !s.Landed && l.orbitOver(s) {
			if s.Landed {
				s.liftOff(g)
			}
			l.Phase = lpFly
			l.longWay = false
			l.decideWay(s)
			return
		}
	}
	ref := s.Ref
	inAir := ref.Atmo != nil && ref.Kind != KStar && s.Altitude() < ref.Atmo.H*0.65
	if s.Landed || inAir {
		if s.Landed {
			s.liftOff(g)
		}
		climb := 3.0
		if ref.Atmo != nil {
			climb = ref.Atmo.H * 0.7
		}
		l.climbR = ref.SurfaceRadius(s.Rel) + climb
		l.Phase = lpClimb
		g.Msg(fmt.Sprintf("Landing computer: climbing to %s for quantum travel", fmtDist(climb)))
		return
	}
	g.landerQuantum()
}

// landerQuantum spools the quantum drive for a point of the parking orbit
// upstream of the site, on the side of the body facing the ship.
func (g *Game) landerQuantum() {
	s := g.Ship
	l := &s.AutoLand
	b := l.Body
	if !s.Subs.Cons[PQuantum].On {
		g.stopLander("Landing computer: the quantum drive breaker is open (Z)")
		return
	}
	hp := landParkAlt(b)
	rA := b.Radius + hp
	tp := g.targetPos(b, s)
	toShip := s.Pos().Sub(tp).Norm()
	siteW := b.LocalToWorld(l.Site)
	axis := siteW.Cross(toShip)
	if axis.Len2() < 1e-12 {
		axis = siteW.Cross(V(0, 0, 1))
		if axis.Len2() < 1e-12 {
			axis = siteW.Cross(V(1, 0, 0))
		}
	}
	axis = axis.Norm()
	phi := math.Acos(clamp(siteW.Dot(toShip), -1, 1))
	// far enough back to brake from orbital speed
	cf, cb, _, cu := s.thrustCaps()
	vo := math.Sqrt(b.GM / rA)
	sb := vo * vo / (2 * landBrake(cb, cf, cu, b.GM/(rA*rA)))
	lead := clamp(1.3*sb/b.Radius, 4*deg, 150*deg)
	clearR := b.Radius + hp*0.5
	th := lead
	for ; th < phi; th += 4 * deg {
		d := QAxisAngle(axis, th).Rotate(siteW)
		if segDist(s.Pos(), tp.Add(d.Mul(rA)), tp) > clearR {
			break
		}
	}
	th = min(th, max(phi, lead))
	if th > phi && segDist(s.Pos(), tp.Add(QAxisAngle(axis, th).Rotate(siteW).Mul(rA)), tp) <= clearR {
		th = phi
	}
	dA := QAxisAngle(axis, th).Rotate(siteW)
	l.arrive = b.WorldToLocal(dA.Mul(rA))
	jump := b.Sys != s.Sys
	dist := tp.Add(dA.Mul(rA)).Sub(s.Pos()).Len()
	if cost := fuelCost(s, dist, jump); cost > s.Fuel {
		g.stopLander(fmt.Sprintf("Landing computer: not enough quantum fuel (need %.1f%%)", cost))
		return
	}
	s.QTarget = b
	s.QJump = jump
	s.QOffset = rA
	s.QArrDir = Vec3{}
	s.QS = QSpool
	s.QTimer = s.Spec.QSpool
	if jump {
		s.QTimer *= 1.5
	}
	l.Phase = lpQuantum
	g.Msg(fmt.Sprintf("Landing computer: quantum to a %s orbit of %s, %s", fmtDist(hp), b.Name, fmtDist(dist)))
}

// landBrake is the braking deceleration the profile plans with (km/s²): a
// share of what the ship can do while also holding itself up against g.
func landBrake(cb, cf, cu, gl float64) float64 {
	best := cb
	for th := 0.0; th <= landPitchMax+1e-9; th += 1 * deg {
		// nose up by th: the up thrusters push back as well as up, and
		// whatever lift is left over after g goes into braking
		lift := cu*math.Cos(th) - cb*math.Sin(th)
		if lift >= gl {
			best = max(best, cu*math.Sin(th)+cb*math.Cos(th))
		}
		lift = cf*math.Sin(th) + cu*math.Cos(th)
		if lift >= gl {
			best = max(best, cu*math.Sin(th)-cf*math.Cos(th))
		}
	}
	return max(best*0.45, 0.4/1000)
}

// landDeltaV is a rough estimate of the Δv the landing needs (km/s).
func (g *Game) landDeltaV() float64 {
	s := g.Ship
	l := &s.AutoLand
	b := l.Body
	rA := b.Radius + landParkAlt(b)
	vo := math.Sqrt(b.GM / rA)
	gs := b.GM / (b.Radius * b.Radius)
	dv := vo + gs*120 // braking plus hovering losses
	if s.Ref == b {
		v := s.RelVel.Sub(b.AZ.Mul(b.Omega).Cross(s.Rel)).Len()
		dv = v + gs*120
		if s.Landed || s.Altitude() < landParkAlt(b) {
			dv += vo
		}
	}
	return dv
}

// pickLandingSite chooses where to land: the targeted city, the ground under
// the crosshair, or a sunlit spot on the targeted world.
func (g *Game) pickLandingSite() (*Body, Vec3, string, bool) {
	s := g.Ship
	t := g.Target
	if t != nil && t.Kind == KCity && t.Parent != nil {
		b := t.Parent
		return b, b.WorldToLocal(t.Pos.Sub(b.Pos)).Norm(), t.Name, true
	}
	hb, hp, hit := g.crosshairGround()
	if hit && (t == nil || hb == t || !t.Solid() || t.Kind == KStation || t.Kind == KStar) {
		site := hb.WorldToLocal(hp).Norm()
		return hb, site, siteName(hb, site), true
	}
	if t != nil && t.Solid() && t.Kind != KStation && t.Kind != KCity && t.Sys == s.Sys {
		// the point facing the ship, swung towards the day side
		dir := s.Pos().Sub(t.Pos).Norm()
		sun := s.Sys.Star.Pos.Sub(t.Pos).Norm()
		if ax := dir.Cross(sun); ax.Len2() > 1e-12 {
			a := math.Acos(clamp(dir.Dot(sun), -1, 1))
			dir = QAxisAngle(ax.Norm(), min(a, 60*deg)).Rotate(dir)
		}
		site := t.WorldToLocal(dir).Norm()
		return t, site, siteName(t, site), true
	}
	if t != nil && t.Solid() && t.Kind != KStation && t.Kind != KCity {
		// another system: the point at 0°, 0°... any sunlit point will do
		site := latLonVec(0, 0)
		return t, site, siteName(t, site), true
	}
	if t != nil && !t.Solid() {
		g.Msg(fmt.Sprintf("Landing computer: %s has no solid surface", t.Name))
		return nil, Vec3{}, "", false
	}
	g.Msg("Landing computer: aim the crosshair at the ground, or target a city or a world (N, T)")
	return nil, Vec3{}, "", false
}

// crosshairGround finds the solid surface under the screen centre: the body
// and the hit point relative to its centre (world axes, km).
func (g *Game) crosshairGround() (*Body, Vec3, bool) {
	r := g.R
	s := g.Ship
	if r == nil || r.Sys != s.Sys || r.F.Len2() < 0.5 {
		return nil, Vec3{}, false
	}
	var best *Body
	bt := math.Inf(1)
	var bp Vec3
	for _, b := range s.Sys.Bodies {
		if !b.Solid() || b.Kind == KStar || b.Kind == KStation || b.Kind == KCity {
			continue
		}
		o := r.CamPos.Sub(b.Pos)
		t0, _, ok := sphereHit(o, r.F, b.Radius)
		if !ok || t0 <= 0 || t0 >= bt {
			continue
		}
		bt, best, bp = t0, b, o.Add(r.F.Mul(t0))
	}
	return best, bp, best != nil
}

// siteName names a landing site: the nearest city when it is close, else
// its latitude and longitude.
func siteName(b *Body, site Vec3) string {
	best, bd := "", 40.0
	for _, c := range b.Children {
		if c.Kind != KCity {
			continue
		}
		d := math.Acos(clamp(latLonVec(c.Lat, c.Lon).Dot(site), -1, 1)) * b.Radius
		if d < bd {
			best, bd = c.Name, d
		}
	}
	if best != "" {
		if bd < 3 {
			return best
		}
		return fmt.Sprintf("%s, %.0f km from %s", b.Name, bd, best)
	}
	la, lo := latLonOf(site)
	return fmt.Sprintf("%s %.2f°%s %.2f°%s", b.Name, math.Abs(la), map[bool]string{true: "N", false: "S"}[la >= 0],
		math.Abs(lo), map[bool]string{true: "E", false: "W"}[lo >= 0])
}

// liftOff raises a landed ship off the ground.
func (s *Ship) liftOff(g *Game) {
	s.Landed = false
	up := s.Rel.Norm()
	s.Rel = s.Rel.Add(up.Mul(0.003))
	s.RelVel = s.RelVel.Add(up.Mul(0.005))
	s.Frame = s.airVel()
	g.Msg("Lift-off")
}

// ---------------------------------------------------------------------------
// Per frame

// landerWarp sets the time warp before the frame is simulated: fast while
// the ship coasts along its orbit, slow when the engines work and real time
// close to the ground. A warp the player chose is kept as long as it is safe.
func (g *Game) landerWarp() {
	s := g.Ship
	l := &s.AutoLand
	if !l.flying() {
		return
	}
	allowed := 1.0
	if l.Phase == lpFly {
		switch {
		case l.coast > 0:
			for _, w := range []float64{1000, 100, 10} {
				if l.coast/w >= 15 {
					allowed = w
					break
				}
			}
			if allowed < 10 && l.Alt > 15 {
				allowed = 10
			}
		case l.Alt > 15 && l.S > 30:
			allowed = 10
		}
	}
	idx := 0
	for i, w := range warpLevels {
		if w <= allowed {
			idx = i
		}
	}
	if l.manualWarp {
		g.WarpIdx = min(g.WarpIdx, idx)
		return
	}
	if g.WarpIdx != idx {
		g.WarpIdx = idx
		l.autoWarp = idx > 0
	}
}

// updateLander runs the landing computer's phase logic for a frame (before
// the ship is simulated) and prepares the guidance.
func (g *Game) updateLander(in Input, simDt float64) {
	s := g.Ship
	l := &s.AutoLand
	if !l.On() {
		return
	}
	b := l.Body
	if s.Hull <= 0 {
		g.stopLander("Landing computer off: hull breached")
		return
	}
	if l.flying() {
		man := in.ThrUp || in.ThrDown || in.StrafeX != 0 || in.StrafeZ != 0 || in.Roll != 0 || in.Brake
		if !g.MouseFlight {
			man = man || in.Pitch != 0 || in.Yaw != 0
		}
		if man {
			g.stopLander("Landing computer disengaged: manual control")
			return
		}
		if s.Subs.H2 <= 0 {
			g.stopLander("Landing computer off: out of propellant")
			return
		}
	}
	switch l.Phase {
	case lpQuantum:
		if s.QS == QIdle {
			g.stopLander("Landing computer off: quantum travel aborted")
		}
		return
	case lpDepart:
		if l.from == nil || s.Pos().Sub(l.from.Pos).Len() > 1.5 {
			g.landerPlan()
		}
	case lpClimb:
		if s.Rel.Len() >= l.climbR-0.2 {
			g.landerQuantum()
			return
		}
	case lpFly, lpTerminal:
		if s.Landed {
			d := math.Acos(clamp(s.Rel.Norm().Dot(b.LocalToWorld(l.Site)), -1, 1)) * b.Radius * 1000
			msg := fmt.Sprintf("Landing computer: down at %s", l.Name)
			if d >= 1 {
				msg += fmt.Sprintf(", %s from the mark", fmtAlt(d))
			}
			g.stopLander(msg)
			return
		}
		if s.Ref != b {
			g.landerPlan()
			if !l.flying() {
				return
			}
		}
	}
	if l.flying() {
		l.prepare(g, s, simDt)
	}
}

// orbitOver reports whether the ship is in a roughly circular orbit whose
// plane passes close to the site.
func (l *Lander) orbitOver(s *Ship) bool {
	b := l.Body
	r := s.Rel.Len()
	u := s.Rel.Mul(1 / r)
	vc := math.Sqrt(b.GM / r)
	vr := s.RelVel.Dot(u)
	vh := s.RelVel.Sub(u.Mul(vr))
	if vh.Len() < 0.8*vc || math.Abs(vr) > 0.1*vc || s.Altitude() < landParkAlt(b)*0.5 {
		return false
	}
	n := u.Cross(vh).Norm() // orbit normal
	return math.Abs(b.LocalToWorld(l.Site).Dot(n)) < math.Sin(3*deg)
}

// decideWay chooses to fly the long way round the great circle when the
// ship is in orbit heading away from the site: turning round would cost
// twice the orbital speed, coasting on costs nothing.
func (l *Lander) decideWay(s *Ship) {
	b := l.Body
	u := s.Rel.Norm()
	siteW := b.LocalToWorld(l.Site)
	et := siteW.Sub(u.Mul(siteW.Dot(u)))
	if et.Len2() < 1e-12 {
		return
	}
	vg := s.RelVel.Sub(b.AZ.Mul(b.Omega).Cross(s.Rel))
	vh := vg.Sub(u.Mul(vg.Dot(u)))
	vc := math.Sqrt(b.GM / s.Rel.Len())
	l.longWay = vh.Dot(et.Norm()) < -0.3*vh.Len() && vh.Len() > 0.5*vc
}

// prepare computes what the guidance needs for this frame.
func (l *Lander) prepare(g *Game, s *Ship, simDt float64) {
	b := s.Ref
	l.tsub = 0
	l.capF, l.capB, l.capS, l.capU = s.thrustCaps()
	r := s.Rel.Len()
	u := s.Rel.Mul(1 / r)
	gl := b.GM / (r * r)
	lift := liftCap(l.capF, l.capU)
	l.ride = s.rideHeight()
	l.gnd = b.GroundRadius(s.Rel) + l.ride
	l.Alt = r - b.SurfaceRadius(s.Rel)
	if l.Phase == lpDepart || l.Phase == lpClimb {
		l.aVert = max(0.5*(lift-gl), 0.3/1000)
		l.siteW = u
		l.S, l.V, l.VS = 0, 0, s.RelVel.Sub(b.AZ.Mul(b.Omega).Cross(s.Rel)).Dot(u)
		l.coast = 0
		l.Status = map[landPhase]string{lpDepart: "UNDOCKING", lpClimb: "CLIMB OUT"}[l.Phase]
		l.ETA = 0
		return
	}
	// the body's axes are already at the end of the frame; the flight
	// substeps start simDt earlier, where the ship is now
	back := QAxisAngle(b.AZ, -b.Omega*simDt)
	l.siteW = back.Rotate(b.LocalToWorld(l.Site))
	l.rSite = b.GroundRadius(l.siteW) + l.ride
	l.rPark = max(b.SurfaceRadius(l.siteW)+landParkAlt(b), l.rSite+landHover*2)
	gs := b.GM / (l.rSite * l.rSite)
	l.aBrk = landBrake(l.capB, l.capF, l.capU, gs)
	l.aVert = max(0.5*(lift-gl), 0.3/1000)
	if l.longWay {
		// the short way has come round to the front: follow it
		et := l.siteW.Sub(u.Mul(l.siteW.Dot(u)))
		vg := s.RelVel.Sub(b.AZ.Mul(b.Omega).Cross(s.Rel))
		if et.Dot(vg) > 0 {
			l.longWay = false
		}
	}
	S, et := l.rangeTo(u, l.siteW)
	l.S = S
	// city sites: move off roofs and trees onto clear ground once the 3D
	// city around the site is loaded
	if !l.refined && S < 2.5 {
		if site, moved, ok := clearSpot(b, l.Site, s.Spec.Length/2000+0.004); ok {
			l.refined = true
			if moved > 0.002 {
				l.Site = site
				l.siteW = back.Rotate(b.LocalToWorld(site))
				l.rSite = b.GroundRadius(l.siteW) + l.ride
				S, et = l.rangeTo(u, l.siteW)
				l.S = S
				g.Msg(fmt.Sprintf("Landing computer: site moved %s to clear ground", fmtAlt(moved*1000)))
			}
		}
	}
	// terrain (and roofs) ahead along the path
	w := b.AZ.Mul(b.Omega)
	vg := s.RelVel.Sub(w.Cross(s.Rel))
	vr := vg.Dot(u)
	vgh := vg.Sub(u.Mul(vr))
	l.V, l.VS = vgh.Len(), vr
	floor := l.gnd - l.ride
	if et.Len2() > 0 && S > 0 {
		ax := u.Cross(et)
		for _, tk := range []float64{4, 10, 20, 40, 80} {
			d := min(S, max(l.V, 0.05)*tk)
			p := QAxisAngle(ax, d/b.Radius).Rotate(u)
			floor = max(floor, groundTop(b, p))
		}
	}
	floor = max(floor, groundTop(b, u))
	l.floor = floor + l.ride
	// terminal descent once hovering over the site
	if l.Phase == lpFly && S < 0.025 && l.V < 0.004 && r-l.rSite < landHover+0.04 {
		l.Phase = lpTerminal
	}
	// readouts and the time warp hint
	vorb := math.Sqrt(b.GM/r) - w.Cross(s.Rel).Dot(et)
	sb := vorb * vorb / (2 * l.aBrk)
	l.coast = 0
	inAir := b.Atmo != nil && l.Alt < b.Atmo.H*1.1
	if S > sb*1.15 && !inAir && math.Abs(l.V-vorb) < 0.03 && math.Abs(vr) < 0.02 && math.Abs(r-l.rPark) < 3 {
		l.coast = (S - sb*1.15) / max(l.V, 0.1)
	}
	switch {
	case l.Phase == lpTerminal:
		l.Status = "TOUCHDOWN"
	case S < 3:
		l.Status = "APPROACH"
	case l.coast > 0:
		l.Status = "ORBIT · COAST"
	case l.V < vorb*0.95 && r < l.rPark-5 && vr > 0.01:
		l.Status = "ASCENT"
	case inAir && s.Heat > 0.15:
		l.Status = "ENTRY"
	case l.V > 0.3 && S < sb*1.05:
		l.Status = "BRAKING"
	default:
		l.Status = "DESCENT"
	}
	// a rough time to touchdown
	v := max(l.V, 0.05)
	eta := 0.0
	if S > sb {
		eta = (S-sb)/v + v/l.aBrk
	} else {
		eta = math.Sqrt(2 * S / l.aBrk)
	}
	l.ETA = eta + (r-l.rSite)/0.15 + 20
	_ = gl
}

// rangeTo returns the distance along the ground to the site (km) and the
// horizontal direction to fly (taking the long way round if so decided).
func (l *Lander) rangeTo(u, siteW Vec3) (float64, Vec3) {
	cosT := clamp(u.Dot(siteW), -1, 1)
	ang := math.Acos(cosT)
	et := siteW.Sub(u.Mul(cosT))
	if et.Len2() < 1e-18 {
		return 0, Vec3{}
	}
	et = et.Norm()
	if l.longWay {
		return (2*math.Pi - ang) * l.rSite, et.Neg()
	}
	return ang * l.rSite, et
}

// groundTop is the radius of the ground under a direction from the body's
// centre, with the roofs and trees of a loaded 3D city (km).
func groundTop(b *Body, dir Vec3) float64 {
	r := b.GroundRadius(dir)
	if gc := curGround; gc != nil && gc.b == b && gc.on3D {
		_, top := gc.groundAndTop(dir.Norm().Mul(r))
		return max(r, b.SurfaceRadius(dir)+top/1000)
	}
	return r
}

// clearSpot looks for open ground (no building or tree) big enough for the
// ship within a few hundred metres of a site, while the 3D city there is
// loaded. It returns the new site, how far it moved (km) and whether the
// check could be made.
func clearSpot(b *Body, site Vec3, rad float64) (Vec3, float64, bool) {
	gc := curGround
	if gc == nil || gc.b != b || !gc.on3D {
		return site, 0, false
	}
	sw := b.LocalToWorld(site)
	e := b.AZ.Cross(sw)
	if e.Len2() < 1e-12 {
		e = V(1, 0, 0).Cross(sw)
	}
	e = e.Norm()
	n := sw.Cross(e)
	R := b.GroundRadius(sw)
	at := func(x, y float64) Vec3 { return sw.Add(e.Mul(x / R)).Add(n.Mul(y / R)).Norm() }
	clear := func(x, y float64) bool {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, o := range [][2]float64{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}, {0.7, 0.7}, {-0.7, 0.7}, {0.7, -0.7}, {-0.7, -0.7}} {
			p := at(x+o[0]*rad, y+o[1]*rad)
			gnd, top := gc.groundAndTop(p.Mul(b.GroundRadius(p)))
			if top-gnd > 0.8 {
				return false
			}
			lo, hi = min(lo, gnd), max(hi, gnd)
		}
		return hi-lo < max(2.5, rad*1000*0.15) // not on a steep slope
	}
	for ring := 0; ring <= 40; ring++ {
		d := float64(ring) * 0.015 // km
		k := max(1, ring*6)
		for i := 0; i < k; i++ {
			a := 2 * math.Pi * float64(i) / float64(k)
			x, y := d*math.Cos(a), d*math.Sin(a)
			if clear(x, y) {
				return b.WorldToLocal(at(x, y)).Norm(), d, true
			}
		}
	}
	return site, 0, true
}

// ---------------------------------------------------------------------------
// Guidance (every flight substep)

// landAccel returns the thrust acceleration the landing computer commands
// (body axes, km/s², before the per-axis limits), given gravity and drag.
func (s *Ship) landAccel(grav, drag Vec3, h float64) Vec3 {
	l := &s.AutoLand
	b := s.Ref
	r := s.Rel.Len()
	u := s.Rel.Mul(1 / r)
	w := b.AZ.Mul(b.Omega)
	wr := w.Cross(s.Rel)
	vg := s.RelVel.Sub(wr)
	vr := vg.Dot(u)
	var vdesG Vec3 // desired velocity over the ground
	switch l.Phase {
	case lpDepart:
		// straight out of the berth, then away from the station
		out := s.Q.Up()
		if l.from != nil {
			out = s.Pos().Sub(l.from.Pos)
			if out.Len2() < 1e-12 {
				out = s.Q.Up()
			}
			out = out.Norm()
		}
		vs := Vec3{}
		if l.from != nil {
			vs = l.from.Vel.Sub(b.Vel)
		}
		return s.landThrust(vs.Add(out.Mul(0.03)), u.Mul(-s.RelVel.Sub(u.Mul(s.RelVel.Dot(u))).Len2()/r), grav, drag, h)
	case lpClimb:
		dh := l.climbR - r
		vrd := min(math.Sqrt(2*l.aVert*max(dh, 0))*0.8, 0.3, max(dh, 0)/6+0.002)
		vdesG = u.Mul(vrd)
	default:
		l.tsub += h
		siteW := l.siteW
		if b.Omega != 0 {
			siteW = QAxisAngle(b.AZ, b.Omega*l.tsub).Rotate(siteW)
		}
		S, et := l.rangeTo(u, siteW)
		alt := r - b.Radius
		vorb := max(math.Sqrt(b.GM/r)-wr.Dot(et), 0.05)
		vb := math.Sqrt(2 * l.aBrk * S)
		V := min(vb, S/12, vorb)
		var hheat, vh float64
		if a := b.Atmo; a != nil {
			// cap the speed for the air here, and stay high enough for the
			// speed the profile plans to fly at this range
			vh = math.Cbrt(0.4 * landHeat / math.Exp(-max(alt, 0)/a.HR))
			V = min(V, vh)
			if vp := min(vb, vorb); vp*vp*vp > 0.4*landHeat {
				hheat = a.HR * math.Log(vp*vp*vp/(0.4*landHeat))
			}
		}
		var vrd float64
		agl := r - l.gnd
		if l.Phase == lpTerminal {
			vrd = -clamp(0.3*(agl-0.0015), 0.0011, 0.02)
			V = min(S/6, 0.004)
		} else {
			rt := l.rSite + min(landHover+0.12*S, l.rPark-l.rSite)
			if a := b.Atmo; a != nil && vb < vorb && atmoDensityScale(b) >= 0.5 {
				// braking in a thick atmosphere: get down into the air,
				// which does much of the braking, as low as the heating
				// allows (holding the ship up high below orbital speed
				// would burn propellant against gravity)
				rt = l.rSite + min(landHover+0.12*S, a.H*0.2)
			}
			if hheat > 0 {
				rt = max(rt, min(b.Radius+hheat, l.rPark))
			}
			clr := clamp(0.03+0.1*S, 0.03, 0.3)
			rt = max(rt, l.floor+clr)
			dh := rt - r
			vrd = math.Copysign(min(math.Abs(dh)/8, math.Sqrt(2*l.aVert*math.Abs(dh))*0.8, 1.5), dh)
			if dh < 0 {
				// high above the profile: slow down over the ground so the
				// descent is done before the site, not on top of it
				vd := min(math.Sqrt(2*l.aVert*-dh)*0.8, 1.5)
				if vh > 0 {
					vd = min(vd, vh)
				}
				V = min(V, S/(-dh/max(vd, 0.01)+8))
			}
		}
		if vrd < 0 {
			vrd = max(vrd, -math.Sqrt(2*l.aVert*max(agl-0.004, 0))*0.8-0.0011)
		}
		if vh > 0 {
			// the heating limit holds for climbs and dives too
			if v := math.Hypot(V, vrd); v > vh {
				V, vrd = V*vh/v, vrd*vh/v
			}
		}
		vdesG = et.Mul(V).Add(u.Mul(vrd))
		_ = vr
	}
	vdes := vdesG.Add(wr)
	vin := s.RelVel.Sub(u.Mul(s.RelVel.Dot(u)))
	ff := u.Mul(-vin.Len2() / r) // holding a horizontal path round the body
	return s.landThrust(vdes, ff, grav, drag, h)
}

// landThrust turns a desired (inertial) velocity into a thrust command in
// body axes: close the velocity error, add the feedforward acceleration and
// cancel gravity and drag.
func (s *Ship) landThrust(vdes, ff, grav, drag Vec3, h float64) Vec3 {
	l := &s.AutoLand
	u := s.Rel.Norm()
	err := vdes.Sub(s.RelVel)
	ev := u.Mul(err.Dot(u))
	eh := err.Sub(ev)
	a := eh.Mul(1 / max(2.0, 3*h)).Add(ev.Mul(1 / max(1.2, 3*h))).Add(ff).Sub(grav).Sub(drag)
	l.cmd = a
	return Vec3{a.Dot(s.Q.Right()), a.Dot(s.Q.Fwd()), a.Dot(s.Q.Up())}
}

// landAttitude turns the ship (real time) to its landing attitude: nose
// along the flight path or towards the site, wings level, pitched up as
// much as it takes to share the needed thrust between the main engine and
// the up thrusters.
func (s *Ship) landAttitude(dt float64) {
	l := &s.AutoLand
	b := s.Ref
	u := s.Rel.Norm()
	// heading: where the ship flies over the ground, or towards the site
	hd := Vec3{}
	vg := s.RelVel.Sub(b.AZ.Mul(b.Omega).Cross(s.Rel))
	vgh := vg.Sub(u.Mul(vg.Dot(u)))
	switch {
	case l.Phase == lpDepart || l.Phase == lpClimb:
	case vgh.Len() > 0.015:
		hd = vgh
	case l.S > 0.05:
		_, hd = l.rangeTo(u, l.siteW)
	}
	if hd.Len2() < 1e-12 {
		hd = l.heading
	}
	if hd.Len2() < 1e-12 {
		hd = s.Q.Fwd()
	}
	hd = hd.Sub(u.Mul(hd.Dot(u)))
	if hd.Len2() < 1e-12 {
		hd = s.Q.Up().Neg()
		hd = hd.Sub(u.Mul(hd.Dot(u)))
	}
	hd = hd.Norm()
	l.heading = hd
	// pitch: the least loaded way to make the commanded acceleration
	A := l.cmd
	ah, au := A.Dot(hd), A.Dot(u)
	best, bth := math.Inf(1), l.pitch
	for th := landPitchMin; th <= landPitchMax+1e-9; th += 2.5 * deg {
		c, sn := math.Cos(th), math.Sin(th)
		f := c*ah + sn*au
		up := -sn*ah + c*au
		cf := l.capF
		if f < 0 {
			cf = l.capB
		}
		load := max(math.Abs(f)/max(cf, 1e-9), math.Abs(up)/max(l.capU, 1e-9))
		load += 0.12*math.Abs(th)/(math.Pi/2) + 0.04*math.Abs(th-l.pitch)
		if load < best {
			best, bth = load, th
		}
	}
	l.pitch = bth
	c, sn := math.Cos(bth), math.Sin(bth)
	fwd := hd.Mul(c).Add(u.Mul(sn))
	up := hd.Mul(-sn).Add(u.Mul(c))
	want := QLookAt(fwd, up)
	ang := 2 * math.Acos(clamp(math.Abs(s.Q.Conj().Mul(want).W), 0, 1))
	rate := min(s.Spec.Pitch, s.Spec.Yaw) * deg * max(s.Subs.RCSFactor, 0.3)
	f := 1.0
	if ang > 1e-6 {
		f = min(1, rate*dt/ang)
	}
	s.Q = QSlerp(s.Q, want, f).Norm()
	s.AngVel = Vec3{}
}

// arrive is called when quantum travel ends during a landing: it puts the
// ship into the parking orbit heading for the site.
func (l *Lander) arrived(g *Game, s *Ship) {
	b := l.Body
	if s.Ref != b {
		g.stopLander("Landing computer off: arrived outside " + b.Name + "'s gravity")
		return
	}
	u := s.Rel.Norm()
	siteW := b.LocalToWorld(l.Site)
	et := siteW.Sub(u.Mul(siteW.Dot(u)))
	if et.Len2() < 1e-12 {
		et = b.AZ.Cross(u)
	}
	et = et.Norm()
	s.RelVel = et.Mul(math.Sqrt(b.GM / s.Rel.Len()))
	s.Frame = s.RelVel
	s.Q = QLookAt(et, u)
	s.AngVel = Vec3{}
	s.AutoAlign = false
	l.heading = et
	l.pitch = 0
	l.longWay = false
	l.Phase = lpFly
	g.Msg(fmt.Sprintf("Landing computer: in orbit of %s, %s to %s", b.Name, fmtDist(math.Acos(clamp(u.Dot(siteW), -1, 1))*b.Radius), l.Name))
}

// ---------------------------------------------------------------------------
// HUD

// drawLanderHUD shows the landing computer's phase, the range to the site
// and the site itself.
func (g *Game) drawLanderHUD() {
	s := g.Ship
	l := &s.AutoLand
	if !l.On() {
		return
	}
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	r := g.R
	b := l.Body
	// the site on screen
	if b.Sys == r.Sys && l.Phase != lpDepart {
		sw := b.LocalToWorld(l.Site)
		p := b.Pos.Add(sw.Mul(b.GroundRadius(sw)))
		v := p.Sub(r.CamPos)
		vis := v.Dot(sw) < 0 || v.Len() < 2 // not behind the horizon
		if x, y, z, ok := r.project(v); ok && vis && x >= 0 && y >= 0 && x < float64(r.W) && y < float64(r.H) {
			ix, iy := int(x), int(y)
			if r.Depth[iy*r.W+ix] >= z*0.97 || v.Len() > 50 {
				cx, cy := g.toCell(x, y)
				ov.Set(cx, cy, '⊕', cGood)
				ov.Set(cx-1, cy, '─', cGood)
				ov.Set(cx+1, cy, '─', cGood)
				lab := "LZ " + fmtDist(v.Len())
				ov.Text(cx-len([]rune(lab))/2, cy+1, lab, cGood)
			}
		}
	}
	phase := l.Status
	switch l.Phase {
	case lpQuantum:
		phase = "QUANTUM TO ORBIT"
		if s.QS == QSpool {
			phase = "QT SPOOLING"
		}
	}
	line1 := fmt.Sprintf(" LANDING COMPUTER · %s · %s ", phase, l.Name)
	var line2 string
	switch l.Phase {
	case lpFly, lpTerminal:
		line2 = fmt.Sprintf(" RANGE %s   ALT %s   GS %s   V/S %s   ETA ~%s ", fmtDist(l.S), fmtDist(max(s.Rel.Len()-l.rSite, 0)),
			fmtGS(l.V*1000), fmt.Sprintf("%+.0f m/s", l.VS*1000), fmtDur(l.ETA))
	case lpClimb:
		line2 = fmt.Sprintf(" ALT %s → %s ", fmtDist(l.Alt), fmtDist(l.climbR-s.Ref.SurfaceRadius(s.Rel)))
	default:
		line2 = " G to cancel "
	}
	y := H - 11
	if s.Docked != nil || g.Land.ok {
		y = H - 13
	}
	for i, t := range []string{line1, line2} {
		x := W/2 - len([]rune(t))/2
		ov.Fill(x, y+i, x+len([]rune(t)), y+i+1, cPanel)
		c := cGood
		if i == 1 {
			c = cHUD
		}
		ov.Text(x, y+i, t, c)
	}
}
