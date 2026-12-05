package main

import (
	"fmt"
	"math"
)

type ShipSpec struct {
	Name, Class, Maker, Desc string
	MakeMesh                 func() *Mesh
	Length, Mass             float64 // m, tonnes
	AccFwd, AccBack          float64 // m/s^2
	AccStrafe, AccUp         float64
	SCM, NAV                 float64 // m/s
	Boost                    float64
	Pitch, Yaw, Roll         float64 // deg/s
	QSpeed                   float64 // fraction of c
	QSpool                   float64 // seconds
	JumpRange                float64 // light years per full tank
	Layout                   *ShipLayout
}

var ShipSpecs = []*ShipSpec{
	{Name: "Kestrel F7", Class: "Light fighter", Maker: "Halvorsen Aerospace",
		Desc:     "Agile single-seat interceptor. Fast spool, short legs.",
		MakeMesh: KestrelMesh, Length: 22, Mass: 28,
		AccFwd: 70, AccBack: 40, AccStrafe: 45, AccUp: 45, SCM: 260, NAV: 1350, Boost: 1.6,
		Pitch: 85, Yaw: 70, Roll: 160, QSpeed: 0.20, QSpool: 4, JumpRange: 15},
	{Name: "Wayfarer X3", Class: "Long-range explorer", Maker: "Corvane Systems",
		Desc:     "Deep-space pathfinder with an experimental fold drive.",
		MakeMesh: WayfarerMesh, Length: 40, Mass: 140,
		AccFwd: 35, AccBack: 22, AccStrafe: 20, AccUp: 24, SCM: 210, NAV: 1200, Boost: 1.4,
		Pitch: 45, Yaw: 38, Roll: 80, QSpeed: 0.25, QSpool: 6, JumpRange: 1200},
	{Name: "Atlas Hauler", Class: "Heavy freighter", Maker: "Brann-Mercer Industries",
		Desc:     "Twenty-four containers and four big engines. Turns like a brick.",
		MakeMesh: AtlasMesh, Length: 90, Mass: 900,
		AccFwd: 14, AccBack: 9, AccStrafe: 7, AccUp: 11.5, SCM: 150, NAV: 900, Boost: 1.25,
		Pitch: 18, Yaw: 15, Roll: 25, QSpeed: 0.15, QSpool: 10, JumpRange: 30},
}

type QState int

const (
	QIdle QState = iota
	QSpool
	QTravel
)

type Ship struct {
	Spec   *ShipSpec
	Mesh   *Mesh
	Sys    *System
	Ref    *Body
	Rel    Vec3 // position relative to Ref (km)
	RelVel Vec3 // velocity relative to Ref (km/s, inertial)
	Q      Quat
	AngVel Vec3 // body rates: X pitch, Y roll, Z yaw (rad/s)

	Throttle  float64 // -0.35..1
	Coupled   bool
	NavMode   bool
	Boosting  bool
	Landed    bool
	landLoc   Vec3 // body-fixed landing position
	landQ     Quat // orientation relative to body frame
	airLanded bool // airlock state was last synced for a landed ship
	Fuel      float64
	Hull      float64

	QS         QState
	QTimer     float64
	QTarget    *Body
	QV         float64 // current quantum speed km/s
	QVmax      float64
	QDist0     float64
	QJump      bool
	QOffset    float64
	QArrDir    Vec3 // arrival direction from the target, chosen at the start of travel
	Thrust     Vec3 // last commanded thrust (body frame, fraction)
	AutoAlign  bool
	Gs         float64
	Frame      Vec3    // flight-assist rest frame velocity relative to Ref (km/s)
	Heat       float64 // re-entry heating 0..1
	Subs       *Systems
	refuelling bool
	LastImpact float64 // m/s at the last touchdown
	RotCmd     Vec3    // normalised rotation command (for the RCS readout)

	ints      *Interior    // walkable deck (built on demand)
	Docked    *StationInfo // clamped to a station berth
	DockPort  int
	DockX     Xform // ship metres -> station metres while docked
	DockReq   *Port // berth we are cleared for
	AutoDock  bool
	dockSt    *StationInfo
	dockIdx   int
	dockPhase int
	// docking computer state in the station frame (metres); the station
	// moves between frames, so the pose is carried here, not re-derived
	autoPL   Vec3
	autoQL   Quat
	autoInit bool

	AutoLand Lander // landing computer
}

// Pos returns the system-local position.
func (s *Ship) Pos() Vec3 { return s.Ref.Pos.Add(s.Rel) }

// Vel returns the system-frame velocity.
func (s *Ship) Vel() Vec3 { return s.Ref.Vel.Add(s.RelVel) }

func NewShip(spec *ShipSpec) *Ship {
	return &Ship{Spec: spec, Mesh: spec.MakeMesh(), Q: QIdent(), Coupled: true, Fuel: 100, Hull: 100, Subs: NewSystems(spec)}
}

// Input is the per-frame control state.
type Input struct {
	Pitch, Yaw, Roll float64 // -1..1
	StrafeX, StrafeZ float64
	ThrUp, ThrDown   bool
	Boost            bool
	Brake            bool
}

// frameVel is the velocity (relative to Ref) the flight computer treats as "at rest".
// In space this frame free-falls (so you stay in orbit next to a station); inside an
// atmosphere or close to an airless surface it relaxes to the rotating ground and hovers.
func (s *Ship) frameVel() Vec3 { return s.Frame }

func (s *Ship) airVel() Vec3 {
	b := s.Ref
	if b.Kind == KStar || b.Kind == KStation {
		return Vec3{}
	}
	return b.AZ.Mul(b.Omega).Cross(s.Rel)
}

// hoverBlend is 1 where the flight computer holds altitude against gravity.
func (s *Ship) hoverBlend() float64 {
	b := s.Ref
	if b.Kind == KStar || b.Kind == KStation {
		return 0
	}
	alt := s.Altitude()
	if b.Atmo != nil {
		return smoothstep(b.Atmo.H, b.Atmo.H*0.3, alt)
	}
	return smoothstep(40, 4, alt)
}

// circularVel is the velocity of a circular orbit at rel around b.
func circularVel(b *Body, rel Vec3) Vec3 {
	n := b.AZ
	if b.Kind == KStar || n.Len2() == 0 {
		n = V(0, 0, 1)
	}
	t := n.Cross(rel)
	if t.Len2() < 1e-6*rel.Len2() {
		t = V(1, 0, 0).Cross(rel)
	}
	return t.Norm().Mul(math.Sqrt(b.GM / rel.Len()))
}

// defaultFrame picks a sensible rest frame for the current position.
func (s *Ship) defaultFrame() Vec3 {
	if s.hoverBlend() > 0.5 {
		return s.airVel()
	}
	if s.Ref.Kind == KStation {
		return Vec3{}
	}
	return circularVel(s.Ref, s.Rel)
}

func atmoDensityScale(b *Body) float64 {
	switch b.Surf {
	case SVenus:
		return 60
	case SMars:
		return 0.012
	case STitan:
		return 4
	}
	return 1
}

func (s *Ship) Altitude() float64 {
	return s.Rel.Len() - s.Ref.SurfaceRadius(s.Rel)
}

// AGL is the height above the ground (terrain included), km.
func (s *Ship) AGL() float64 {
	return s.Rel.Len() - s.Ref.GroundRadius(s.Rel)
}

func (s *Ship) MaxSpeed() float64 {
	v := s.Spec.SCM
	if s.NavMode {
		v = s.Spec.NAV
	}
	if s.Boosting {
		v *= s.Spec.Boost
	}
	return v / 1000
}

func (s *Ship) Update(g *Game, in Input, dt, simDt float64) {
	sp := s.Spec
	s.Boosting = in.Boost
	// ---------------- rotation (real time)
	defer s.updateSystems(g, dt, simDt)
	tgt := Vec3{in.Pitch * sp.Pitch * deg, in.Roll * sp.Roll * deg, -in.Yaw * sp.Yaw * deg}
	if s.Boosting {
		tgt = tgt.Mul(1.15)
	}
	if in.Pitch == 0 && in.Roll == 0 && in.Yaw == 0 && s.QS == QIdle && !s.AutoAlign && !s.AutoLand.flying() {
		if w, ok := s.applyHold(g, dt); ok {
			tgt = w
		}
	}
	// without RCS the reaction wheels still turn the ship, slowly
	tgt = tgt.Mul(max(s.Subs.RCSFactor, 0.3))
	k := 1 - math.Exp(-dt/0.18)
	s.RotCmd = Vec3{
		clamp((tgt.X-s.AngVel.X)/(sp.Pitch*deg)*3, -1, 1),
		clamp((tgt.Y-s.AngVel.Y)/(sp.Roll*deg)*3, -1, 1),
		clamp((tgt.Z-s.AngVel.Z)/(sp.Yaw*deg)*3, -1, 1)}
	s.AngVel = s.AngVel.Add(tgt.Sub(s.AngVel).Mul(k))
	if s.QS != QIdle || s.AutoAlign {
		s.alignTo(g, dt)
	} else if s.AutoLand.flying() && !s.Landed {
		s.landAttitude(dt)
	} else if !s.Landed {
		w := s.AngVel
		if a := w.Len() * dt; a > 1e-9 {
			s.Q = s.Q.Mul(QAxisAngle(w, a)).Norm()
		}
	}

	if in.ThrUp {
		s.Throttle = min(1, s.Throttle+dt*0.7)
	}
	if in.ThrDown {
		s.Throttle = max(-0.35, s.Throttle-dt*0.7)
	}
	if in.Brake {
		s.Throttle = 0
	}

	// ---------------- quantum travel
	if s.QS == QSpool {
		s.QTimer -= dt * s.Subs.QDFactor
		g.Effects.Spool = 1 - s.QTimer/sp.QSpool
		if s.QTimer <= 0 && s.alignError(g) < 2*deg {
			s.beginTravel(g)
		}
		s.coast(simDt)
		return
	}
	if s.QS == QTravel {
		s.travel(g, simDt)
		return
	}

	// ---------------- landed
	if s.Landed {
		b := s.Ref
		s.settleLanded()
		s.Rel = b.LocalToWorld(s.landLoc)
		s.RelVel = b.AZ.Mul(b.Omega).Cross(s.Rel)
		s.Frame = s.RelVel
		bq := QFromBasis(b.AX, b.AY, b.AZ)
		s.Q = bq.Mul(s.landQ).Norm()
		if s.Throttle > 0.02 || in.StrafeZ > 0 {
			s.liftOff(g)
		} else {
			s.Thrust = Vec3{}
			return
		}
		// allow rotation after lift-off
	}

	// ---------------- translation (simulated time, substeps)
	n := int(math.Ceil(simDt / 0.05))
	if n < 1 {
		n = 1
	}
	if n > 400 {
		n = 400
	}
	h := simDt / float64(n)
	boost := 1.0
	if s.Boosting {
		boost = sp.Boost
	}
	accF, accB, accS, accU := sp.AccFwd*boost/1000, sp.AccBack*boost/1000, sp.AccStrafe*boost/1000, sp.AccUp*boost/1000
	nomF, nomS, nomU := sp.AccFwd/1000, sp.AccStrafe/1000, sp.AccUp/1000
	pm, pr := s.perf()
	accF, accB, accS, accU = accF*pm, accB*pm, accS*pr, accU*pr
	glim := s.Subs.GLimit * g0 / 1000
	vmax := s.MaxSpeed()
	var thr Vec3
	// station keeping: lock the frame to a nearby station
	var near *Body
	nearD := 0.0
	for _, b := range s.Sys.Bodies {
		if b.Kind == KStation {
			if d := s.Pos().Sub(b.Pos).Len(); d < 25 {
				near, nearD = b, d
			}
		}
	}
	ref := s.Ref
	dens := 0.0
	heat := 0.0
	for i := 0; i < n; i++ {
		r := s.Rel.Len()
		grav := s.Rel.Mul(-s.Ref.GM / (r * r * r))
		// aerodynamic drag
		var drag Vec3
		if ref.Atmo != nil && ref.Kind != KStar {
			alt := r - ref.Radius
			if alt < ref.Atmo.H*1.2 {
				dens = math.Exp(-max(alt, 0)/ref.Atmo.HR) * atmoDensityScale(ref)
				va := s.RelVel.Sub(s.airVel())
				sp := va.Len()
				drag = va.Mul(-0.109 * dens * sp)
				if l := drag.Len(); l*h > sp*0.9 && l > 0 {
					drag = drag.Mul(sp * 0.9 / (h * l))
				}
				heat = max(heat, dens/atmoDensityScale(ref)*sp*sp*sp/0.4)
			}
		}
		auto := s.AutoLand.flying()
		if s.Coupled && !auto {
			hb := s.hoverBlend()
			s.Frame = s.Frame.Add(grav.Mul(h * (1 - hb)))
			if hb > 0 {
				k := 1 - math.Exp(-h*hb/6)
				s.Frame = s.Frame.Add(s.airVel().Sub(s.Frame).Mul(k))
			}
			if near != nil {
				k := (1 - math.Exp(-h/2)) * smoothstep(25, 8, nearD)
				s.Frame = s.Frame.Add(near.Vel.Sub(ref.Vel).Sub(s.Frame).Mul(k))
			}
		}
		var aBody Vec3
		if auto {
			want := s.landAccel(grav, drag, h)
			aBody = Vec3{clamp(want.X, -accS, accS), clamp(want.Y, -accB, accF), clamp(want.Z, -accU, accU)}
		} else if s.Coupled {
			local := Vec3{in.StrafeX * vmax * 0.6, s.Throttle * vmax, in.StrafeZ * vmax * 0.6}
			target := s.frameVel().Add(s.Q.Rotate(local))
			err := target.Sub(s.RelVel)
			tau := max(0.4, h)
			// the rest frame itself free-falls in space, so only hover against gravity
			want := err.Mul(1 / tau).Sub(grav.Mul(s.hoverBlend()))
			wb := Vec3{want.Dot(s.Q.Right()), want.Dot(s.Q.Fwd()), want.Dot(s.Q.Up())}
			aBody = Vec3{clamp(wb.X, -accS, accS), clamp(wb.Y, -accB, accF), clamp(wb.Z, -accU, accU)}
		} else {
			f := 0.0
			if in.ThrUp {
				f = 1
			} else if in.ThrDown {
				f = -1
			}
			fa := accF
			if f < 0 {
				fa = accB
			}
			aBody = Vec3{in.StrafeX * accS, f * fa, in.StrafeZ * accU}
		}
		if glim > 0 {
			if l := aBody.Len(); l > glim {
				aBody = aBody.Mul(glim / l)
			}
		}
		s.burnFuel(aBody.Len(), h, s.Boosting)
		thr = Vec3{aBody.X / nomS, aBody.Y / nomF, aBody.Z / nomU}
		if aBody.Y < 0 {
			thr.Y = aBody.Y / (sp.AccBack / 1000)
		}
		a := s.Q.Rotate(aBody).Add(grav).Add(drag)
		s.Gs = s.Q.Rotate(aBody).Len() * 1000 / 9.80665
		s.RelVel = s.RelVel.Add(a.Mul(h))
		s.Rel = s.Rel.Add(s.RelVel.Mul(h))
		if !s.Coupled || auto {
			s.Frame = s.RelVel
		}
		if s.checkGround(g) {
			break
		}
	}
	s.Heat += (clamp(heat, 0, 1.5) - s.Heat) * (1 - math.Exp(-dt/0.4))
	s.Thrust = thr
	s.updateRef(g)
	// refuel near stations / stars
	for _, b := range s.Sys.Bodies {
		y := s.Subs
		if b.Kind == KStation && s.Pos().Sub(b.Pos).Len() < 5 && (s.Fuel < 100 || y.H2 < y.Spec.H2Cap) {
			if s.Fuel < 99 || y.H2 < y.Spec.H2Cap*0.99 {
				s.refuelling = true
			}
			s.Fuel = min(100, s.Fuel+dt*25)
			y.H2 = min(y.Spec.H2Cap, y.H2+y.Spec.H2Cap*0.25*dt)
			if s.Fuel >= 100 && y.H2 >= y.Spec.H2Cap && s.refuelling {
				s.refuelling = false
				g.Msg("Refuelled at " + b.Name)
				g.Sfx(sfxRefuel, 1)
			}
		}
	}
	st := s.Sys.Star
	if d := s.Pos().Sub(st.Pos).Len(); d < st.Radius*25 && s.Fuel < 100 {
		s.Fuel = min(100, s.Fuel+dt*2*(st.Radius*25/d))
	}
}

func (s *Ship) coast(simDt float64) {
	n := int(math.Ceil(simDt / 0.5))
	if n > 200 {
		n = 200
	}
	if n < 1 {
		n = 1
	}
	h := simDt / float64(n)
	for i := 0; i < n; i++ {
		r := s.Rel.Len()
		grav := s.Rel.Mul(-s.Ref.GM / (r * r * r))
		hb := s.hoverBlend()
		s.Frame = s.Frame.Add(grav.Mul(h * (1 - hb)))
		k := 1 - math.Exp(-h/1.5)
		s.RelVel = s.RelVel.Add(s.Frame.Sub(s.RelVel).Mul(k))
		s.Rel = s.Rel.Add(s.RelVel.Mul(h))
	}
	s.Thrust = Vec3{}
}

// rideHeight is how far above the ground the ship's origin rests when landed
// (km): the bottom of the hull clears the ground by a hover gap.
func (s *Ship) rideHeight() float64 {
	return (-meshMinZ(s.Mesh) + clamp(0.01*s.Spec.Length+1.2, 1.5, 6)) / 1000
}

// settleLanded keeps a landed ship resting on the ground (terrain detail may
// arrive after touchdown, and start locations give only the place).
func (s *Ship) settleLanded() {
	b := s.Ref
	if gr := b.GroundRadius(b.LocalToWorld(s.landLoc)) + s.rideHeight(); math.Abs(s.landLoc.Len()-gr) > 0.0002 {
		s.landLoc = s.landLoc.Norm().Mul(gr)
		s.Rel = b.LocalToWorld(s.landLoc)
	}
}

func (s *Ship) checkGround(g *Game) bool {
	b := s.Ref
	if b.Kind == KStar {
		if s.Rel.Len() < b.Radius*1.02 {
			s.Rel = s.Rel.Norm().Mul(b.Radius * 1.02)
			s.RelVel = Vec3{}
			s.Hull = 0
			g.Msg("WARNING: hull melting — you flew into a star")
			return true
		}
		return false
	}
	if b.Kind == KStation || b.Kind == KCity {
		return false
	}
	surf := b.GroundRadius(s.Rel) + s.rideHeight()
	r := s.Rel.Len()
	if r >= surf {
		return false
	}
	ground := b.AZ.Mul(b.Omega).Cross(s.Rel)
	impact := s.RelVel.Sub(ground).Len() * 1000
	s.Rel = s.Rel.Mul(surf / r)
	s.RelVel = ground
	s.Frame = ground
	if !b.Solid() {
		g.Msg(fmt.Sprintf("Crushing pressure in %s's atmosphere — cannot descend", b.Name))
		return true
	}
	s.Landed = true
	s.landLoc = b.WorldToLocal(s.Rel)
	// level the ship on the ground: keep heading, align up with local vertical
	up := s.Rel.Norm()
	f := s.Q.Fwd()
	f = f.Sub(up.Mul(f.Dot(up)))
	if f.Len2() < 1e-9 {
		f = s.Q.Up().Neg()
	}
	q := QLookAt(f, up)
	bq := QFromBasis(b.AX, b.AY, b.AZ)
	s.landQ = bq.Conj().Mul(q).Norm()
	s.AngVel = Vec3{}
	s.Throttle = 0
	s.LastImpact = impact
	if impact > 25 {
		dmg := min(100, (impact-25)*0.8)
		s.Hull = max(0, s.Hull-dmg)
		g.Msg(fmt.Sprintf("Hard landing on %s at %.0f m/s! Hull %.0f%%", b.Name, impact, s.Hull))
	} else {
		g.Msg(fmt.Sprintf("Touchdown on %s (%.1f m/s)", b.Name, impact))
	}
	return true
}

// updateRef picks the gravitational reference body (patched conics) and system.
func (s *Ship) updateRef(g *Game) {
	abs := s.Sys.Pos.Add(s.Pos())
	// nearest star system
	best := s.Sys
	bd := abs.Sub(s.Sys.Pos.Add(s.Sys.Star.Pos)).Len()
	for _, sys := range g.U.Systems {
		d := abs.Sub(sys.Pos.Add(sys.Star.Pos)).Len()
		if d < bd*0.98 {
			best, bd = sys, d
		}
	}
	if best != s.Sys {
		absVel := s.Vel()
		absFrame := s.Ref.Vel.Add(s.Frame)
		s.Sys = best
		s.Ref = best.Star
		s.Rel = abs.Sub(best.Pos).Sub(best.Star.Pos)
		s.RelVel = absVel.Sub(best.Star.Vel)
		s.Frame = absFrame.Sub(best.Star.Vel)
		g.Msg("Entered the " + best.Name + " system")
	}
	pos := s.Pos()
	var ref *Body = s.Sys.Star
	soi := math.Inf(1)
	for _, b := range s.Sys.Bodies {
		if b.SOI <= 0 || b.Kind == KStar && b.Parent == nil {
			continue
		}
		if d := pos.Sub(b.Pos).Len(); d < b.SOI && b.SOI < soi {
			ref, soi = b, b.SOI
		}
	}
	if ref != s.Ref {
		vel := s.Vel()
		fr := s.Ref.Vel.Add(s.Frame)
		s.Ref = ref
		s.Rel = pos.Sub(ref.Pos)
		s.RelVel = vel.Sub(ref.Vel)
		s.Frame = fr.Sub(ref.Vel)
	}
}

// ---------------------------------------------------------------------------
// Quantum drive

func (g *Game) targetPos(t *Body, s *Ship) Vec3 {
	// target position in the ship's system coordinates
	if t.Sys == s.Sys {
		return t.Pos
	}
	return t.Sys.Pos.Sub(s.Sys.Pos).Add(t.Pos)
}

func (s *Ship) arrivalOffset(t *Body) float64 {
	switch t.Kind {
	case KStation:
		return 3.0
	case KCity:
		return 0 // handled specially
	case KStar:
		return t.Radius * 8
	}
	R := t.Radius
	off := R + max(R*0.6, 300)
	if t.Ring != nil {
		off = max(off, t.Ring.Outer*1.6)
	}
	return off
}

func (s *Ship) destination(g *Game) Vec3 {
	t := s.QTarget
	tp := g.targetPos(t, s)
	if l := &s.AutoLand; l.Phase == lpQuantum && t == l.Body {
		return tp.Add(t.LocalToWorld(l.arrive))
	}
	if t.Kind == KCity {
		up := t.Pos.Sub(t.Parent.Pos).Norm()
		return tp.Add(up.Mul(60))
	}
	if s.QArrDir != (Vec3{}) {
		return tp.Add(s.QArrDir.Mul(s.QOffset))
	}
	p := s.Pos()
	dir := p.Sub(tp)
	if dir.Len2() == 0 {
		dir = V(1, 0, 0)
	}
	return tp.Add(dir.Norm().Mul(s.QOffset))
}

func (s *Ship) alignError(g *Game) float64 {
	t := s.QTarget
	if t == nil {
		t = g.Target
	}
	if t == nil {
		return 0
	}
	var dir Vec3
	if s.QS != QIdle {
		dir = s.destination(g).Sub(s.Pos())
	} else {
		dir = g.targetPos(t, s).Sub(s.Pos())
	}
	return math.Acos(clamp(dir.Norm().Dot(s.Q.Fwd()), -1, 1))
}

func (s *Ship) alignTo(g *Game, dt float64) {
	t := s.QTarget
	if t == nil {
		t = g.Target
	}
	if t == nil {
		s.AutoAlign = false
		return
	}
	var dir Vec3
	if s.QS != QIdle {
		dir = s.destination(g).Sub(s.Pos())
	} else {
		dir = g.targetPos(t, s).Sub(s.Pos())
	}
	if dir.Len2() == 0 {
		return
	}
	want := QLookAt(dir, s.Q.Up())
	ang := math.Acos(clamp(dir.Norm().Dot(s.Q.Fwd()), -1, 1))
	rate := max(s.Spec.Yaw, s.Spec.Pitch) * deg * 1.2
	if s.QS == QTravel {
		rate *= 4
	}
	f := 1.0
	if ang > 1e-6 {
		f = min(1, rate*dt/ang)
	}
	s.Q = QSlerp(s.Q, want, f).Norm()
	s.AngVel = Vec3{}
	if s.AutoAlign && ang < 0.5*deg {
		s.AutoAlign = false
		g.Msg("Aligned with " + t.Name)
	}
}

func fuelCost(s *Ship, dist float64, jump bool) float64 {
	if jump {
		return dist / LY / s.Spec.JumpRange * 100
	}
	// a slower quantum speed setting is more economical
	return dist / AU * 0.5 * (0.4 + 0.6*s.Subs.QSpeedSet)
}

func (g *Game) EngageQuantum() {
	s := g.Ship
	switch s.QS {
	case QSpool:
		s.QS = QIdle
		g.Effects.Spool = 0
		g.Msg("Quantum spool aborted")
		return
	case QTravel:
		s.exitTravel(g, false)
		g.Msg("Quantum travel interrupted")
		return
	}
	t := g.Target
	if t == nil {
		g.Msg("No target selected — press N for the nav computer or T to target")
		return
	}
	if s.Landed {
		g.Msg("Cannot spool while landed — lift off first")
		return
	}
	if !s.Subs.Cons[PQuantum].On {
		g.Msg("Quantum drive breaker is open — enable it in the systems console (Z)")
		return
	}
	jump := t.Sys != s.Sys
	s.QTarget = t
	s.QJump = jump
	s.QOffset = s.arrivalOffset(t)
	dest := s.destination(g)
	dist := dest.Sub(s.Pos()).Len()
	if dist < 5 && t.Kind != KStation || dist < 1 {
		g.Msg("Already at " + t.Name)
		s.QTarget = nil
		return
	}
	// gravity well check: must be above 0.3 R of nearest body surface (not while in atmosphere)
	if s.Ref.Atmo != nil && s.Ref.Kind != KStar && s.Altitude() < s.Ref.Atmo.H*0.6 && t.Kind != KCity {
		g.Msg("Quantum drive inhibited inside the atmosphere — climb higher")
		s.QTarget = nil
		return
	}
	cost := fuelCost(s, dist, jump)
	if cost > s.Fuel {
		if jump {
			g.Msg(fmt.Sprintf("Insufficient fuel: jump needs %.0f%% (range %.0f ly)", cost, s.Spec.JumpRange))
		} else {
			g.Msg(fmt.Sprintf("Insufficient quantum fuel (need %.1f%%)", cost))
		}
		s.QTarget = nil
		return
	}
	s.QS = QSpool
	s.QTimer = s.Spec.QSpool
	if jump {
		s.QTimer *= 1.5
		g.Msg(fmt.Sprintf("Fold drive charging — %s, %s", t.Name, fmtDist(dist)))
	} else {
		g.Msg(fmt.Sprintf("Quantum drive spooling — %s, %s", t.Name, fmtDist(dist)))
	}
}

func (s *Ship) beginTravel(g *Game) {
	s.QArrDir = s.sunlitArrival(g)
	dest := s.destination(g)
	dist := dest.Sub(s.Pos()).Len()
	s.QS = QTravel
	s.QDist0 = dist
	s.QV = 0
	if s.QJump {
		s.QVmax = max(dist/18, s.Spec.QSpeed*CLight)
	} else {
		s.QVmax = s.Spec.QSpeed * CLight * s.Subs.QSpeedSet
	}
	s.Fuel -= fuelCost(s, dist, s.QJump)
	g.Effects.Spool = 0
	if s.QJump {
		g.Msg("FOLD JUMP")
	} else {
		g.Msg("Quantum travel engaged")
	}
}

func (s *Ship) travel(g *Game, simDt float64) {
	dest := s.destination(g)
	p := s.Pos()
	d := dest.Sub(p)
	rem := d.Len()
	acc := s.QVmax / 3
	v := min(s.QV+acc*simDt, s.QVmax)
	v = min(v, math.Sqrt(2*acc*rem)+0.5)
	s.QV = v
	step := v * simDt
	if step >= rem || rem < 0.5 {
		s.Rel = dest.Sub(s.Ref.Pos)
		s.exitTravel(g, true)
		return
	}
	dir := d.Mul(1 / rem)
	s.Rel = s.Rel.Add(dir.Mul(step))
	s.RelVel = dir.Mul(v)
	s.Thrust = Vec3{}
	s.updateRef(g)
}

func (s *Ship) exitTravel(g *Game, arrived bool) {
	t := s.QTarget
	s.QS = QIdle
	s.QV = 0
	s.updateRef(g)
	// settle into a sensible rest frame: station velocity, hovering over a city,
	// or a circular orbit around the body we arrived at
	switch {
	case t != nil && arrived && t.Kind == KStation && t.Sys == s.Sys:
		s.Frame = t.Vel.Sub(s.Ref.Vel)
	case t != nil && arrived && t.Kind == KCity:
		s.Frame = s.airVel()
		s.Q = s.levelOff(t.Parent, 15) // nose down towards the city, horizon in view
	case t != nil && arrived && t.Sys == s.Sys && t != s.Ref && t.Kind != KStar:
		s.Frame = t.Vel.Sub(s.Ref.Vel)
	default:
		s.Frame = s.defaultFrame()
	}
	s.RelVel = s.Frame
	s.Throttle = 0
	s.AngVel = Vec3{}
	if arrived && t != nil {
		g.Msg("Arrived: " + t.Name)
	}
	if arrived && t != nil && t.Kind != KCity {
		s.AutoAlign = true // turn to face what we came to see
	}
	s.QTarget = nil
	s.QArrDir = Vec3{}
	if l := &s.AutoLand; l.Phase == lpQuantum {
		if arrived {
			l.arrived(g, s)
		} else {
			g.stopLander("Landing computer off: quantum travel interrupted")
		}
	}
}

// sunlitArrival picks the arrival direction for planets and moons: swung from the
// approach direction towards the day side (up to 55 degrees) so that the traveller
// does not drop out of quantum over a pitch-black night side, as long as the
// straight path stays clear of the body.
func (s *Ship) sunlitArrival(g *Game) Vec3 {
	t := s.QTarget
	if t == nil || t.Kind == KStation || t.Kind == KCity || t.Kind == KStar || t.Sys != s.Sys {
		return Vec3{}
	}
	tp := g.targetPos(t, s)
	p := s.Pos()
	dir := p.Sub(tp).Norm()
	sun := s.Sys.Star.Pos.Sub(tp).Norm()
	ang := math.Acos(clamp(dir.Dot(sun), -1, 1))
	axis := dir.Cross(sun)
	if axis.Len2() < 1e-12 {
		return dir
	}
	clearR := t.Radius * 1.05
	if t.Atmo != nil {
		clearR = t.Radius + t.Atmo.H
	}
	for _, a := range []float64{55, 40, 25, 10, 0} {
		r := min(ang, a*deg)
		d := QAxisAngle(axis, r).Rotate(dir)
		dest := tp.Add(d.Mul(s.QOffset))
		if segDist(p, dest, tp) > clearR {
			return d
		}
	}
	return dir
}

// segDist is the distance from point c to the segment a-b.
func segDist(a, b, c Vec3) float64 {
	ab := b.Sub(a)
	l2 := ab.Len2()
	if l2 == 0 {
		return c.Sub(a).Len()
	}
	u := clamp(c.Sub(a).Dot(ab)/l2, 0, 1)
	return a.Add(ab.Mul(u)).Sub(c).Len()
}

// levelOff returns an orientation level with body b's horizon, facing north and
// pitched down by pitch degrees.
// heading points the ship at a compass heading, pitch degrees nose down.
func (s *Ship) heading(b *Body, hdg, pitch float64) Quat {
	up := s.Pos().Sub(b.Pos).Norm()
	north := b.AZ.Sub(up.Mul(b.AZ.Dot(up))).Norm()
	east := north.Cross(up)
	dir := north.Mul(math.Cos(hdg * deg)).Add(east.Mul(math.Sin(hdg * deg)))
	return QLookAt(dir.Mul(math.Cos(pitch*deg)).Sub(up.Mul(math.Sin(pitch*deg))), up)
}

func (s *Ship) levelOff(b *Body, pitch float64) Quat {
	up := s.Pos().Sub(b.Pos).Norm()
	north := b.AZ.Sub(up.Mul(b.AZ.Dot(up)))
	if north.Len2() < 1e-9 {
		north = b.AX.Sub(up.Mul(b.AX.Dot(up)))
	}
	north = north.Norm()
	return QLookAt(north.Mul(math.Cos(pitch*deg)).Sub(up.Mul(math.Sin(pitch*deg))), up)
}
