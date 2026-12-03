package main

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------
// Ship systems: electrical power, thermal, propulsion (hydrogen), quantum drive
// settings and attitude hold. The model is simple first-order physics, but every
// value feeds back into flight: no power or too much heat means less thrust,
// an empty tank means no thrust at all.

const g0 = 9.80665

// SysSpec holds the engineering data of a hull.
type SysSpec struct {
	ReactorMW float64 // electrical output of the fusion plant
	BattMWh   float64 // battery capacity
	BattMW    float64 // max charge/discharge rate
	H2Cap     float64 // hydrogen propellant, kg
	Isp       float64 // specific impulse of the main drive, s
	Scale     float64 // multiplier for power draw of big hulls
	Mains     int     // number of main engine nozzles
}

var sysSpecs = map[string]SysSpec{
	"Kestrel F7":   {ReactorMW: 32, BattMWh: 2.5, BattMW: 40, H2Cap: 5000, Isp: 18000, Scale: 1, Mains: 2},
	"Wayfarer X3":  {ReactorMW: 70, BattMWh: 9, BattMW: 90, H2Cap: 40000, Isp: 30000, Scale: 2.2, Mains: 2},
	"Atlas Hauler": {ReactorMW: 160, BattMWh: 30, BattMW: 200, H2Cap: 180000, Isp: 12000, Scale: 5, Mains: 4},
}

// Power consumers
const (
	PLife = iota
	PAvionics
	PSensors
	PEngines
	PRCS
	PQuantum
	PCoolers
	PLights
	numConsumers
)

var consumerNames = [numConsumers]string{"LIFE SUPPORT", "AVIONICS", "SENSORS", "MAIN ENGINES", "RCS THRUSTERS", "QUANTUM DRIVE", "COOLERS", "NAV LIGHTS"}

type Consumer struct {
	On     bool
	Prio   int     // 1 critical .. 3 low
	Demand float64 // MW wanted this frame
	Supply float64 // MW delivered
}

// Ratio is the fraction of the demand that was delivered.
func (c *Consumer) Ratio() float64 {
	if !c.On {
		return 0
	}
	if c.Demand <= 1e-9 {
		return 1
	}
	return clamp(c.Supply/c.Demand, 0, 1)
}

// Temperatures
const (
	TReactor = iota
	TEngines
	TRCS
	TQuantum
	TBattery
	TAvionics
	TCabin
	THull
	numTemps
)

var tempNames = [numTemps]string{"REACTOR CORE", "MAIN ENGINES", "RCS CLUSTERS", "QUANTUM DRIVE", "BATTERY", "AVIONICS", "CABIN", "HULL SKIN"}

// nominal max (caution) and critical temperatures, K
var tempCaution = [numTemps]float64{900, 1650, 900, 470, 330, 340, 303, 900}
var tempCritical = [numTemps]float64{1000, 1900, 1100, 540, 345, 360, 315, 1500}

// Attitude hold modes
const (
	HoldOff = iota
	HoldPrograde
	HoldRetrograde
	HoldNormal
	HoldAntiNormal
	HoldRadialOut
	HoldRadialIn
	HoldTarget
	HoldAntiTarget
	HoldHorizon
	numHolds
)

var holdNames = [numHolds]string{"OFF", "PROGRADE", "RETROGRADE", "NORMAL", "ANTI-NORMAL", "RADIAL OUT", "RADIAL IN", "TARGET", "ANTI-TARGET", "LEVEL HORIZON"}

// Engine modes
const (
	EngStandard = iota
	EngEconomy
	numEngModes
)

var engModeNames = [numEngModes]string{"STANDARD", "HIGH-ISP CRUISE"}

// Thrusters for the schematic and the per-nozzle readout.
type Thruster struct {
	Name   string
	X, Y   float64 // schematic position: X right, Y forward (-1..1)
	DX, DY float64 // nozzle direction in the schematic (exhaust direction)
	Side   bool    // drawn on the side view (dorsal/ventral)
	Main   bool
	Out    float64 // 0..1 current output
	MaxKN  float64
}

type Systems struct {
	Spec SysSpec

	ReactorMode int     // 0 OFF, 1 AUTO (load-follow), 2 MANUAL
	ReactorSet  float64 // manual setpoint 0..1.1
	ReactorOut  float64 // MW actual
	ReactorMax  float64 // MW available after thermal derate

	Batt     float64 // MWh
	BattOn   bool
	BattFlow float64 // MW, positive = charging

	Cons [numConsumers]Consumer
	Gen  float64 // MW generated (reactor + battery discharge)
	Use  float64 // MW consumed

	H2      float64 // kg
	H2Flow  float64 // kg/s
	EngMode int
	Limiter float64 // thrust limiter 0.1..1
	GLimit  float64 // 0 = off, else g

	Temp     [numTemps]float64
	Coolers  [2]bool
	CoolSet  float64 // cooling power setting 0.5..1.5
	Radiator bool    // radiators deployed

	QSpeedSet float64 // fraction of max quantum speed

	Hold int

	// performance factors fed into the flight model
	EngFactor, RCSFactor, QDFactor float64

	Thrusters []Thruster
	ThrustKN  float64 // total thrust
	AccelG    float64

	Cautions []string
	Warnings []string

	Hist     *SysHistory
	histT    float64
	flowAcc  float64
	qdLoad   float64
	mainLoad float64
	rcsLoad  float64
	envTemp  float64
}

func NewSystems(spec *ShipSpec) *Systems {
	ss, ok := sysSpecs[spec.Name]
	if !ok {
		ss = sysSpecs["Kestrel F7"]
	}
	y := &Systems{Spec: ss, ReactorMode: 1, ReactorSet: 0.8, BattOn: true, Batt: ss.BattMWh * 0.92,
		H2: ss.H2Cap, Limiter: 1, CoolSet: 1, Radiator: true, QSpeedSet: 1,
		EngFactor: 1, RCSFactor: 1, QDFactor: 1}
	y.Coolers = [2]bool{true, true}
	prios := [numConsumers]int{1, 1, 2, 1, 1, 2, 1, 3}
	for i := range y.Cons {
		y.Cons[i] = Consumer{On: true, Prio: prios[i]}
	}
	base := [numTemps]float64{520, 420, 300, 300, 298, 305, 294, 285}
	y.Temp = base
	y.Hist = newSysHistory()
	// thruster layout (schematic coordinates)
	mainKN := spec.Mass * 1000 * spec.AccFwd / 1000 / float64(ss.Mains) // kN per main nozzle
	for i := 0; i < ss.Mains; i++ {
		x := (float64(i) - float64(ss.Mains-1)/2) * 0.32
		y.Thrusters = append(y.Thrusters, Thruster{Name: fmt.Sprintf("MAIN-%d", i+1), X: x, Y: -0.92, DX: 0, DY: -1, Main: true, MaxKN: mainKN})
	}
	m := spec.Mass
	retro := m * spec.AccBack / 2
	lat := m * spec.AccStrafe / 2
	up := m * spec.AccUp / 2
	y.Thrusters = append(y.Thrusters,
		Thruster{Name: "RETRO-L", X: -0.28, Y: 0.8, DX: 0, DY: 1, MaxKN: retro},
		Thruster{Name: "RETRO-R", X: 0.28, Y: 0.8, DX: 0, DY: 1, MaxKN: retro},
		Thruster{Name: "PORT-FWD", X: -0.42, Y: 0.45, DX: -1, DY: 0, MaxKN: lat},
		Thruster{Name: "PORT-AFT", X: -0.62, Y: -0.55, DX: -1, DY: 0, MaxKN: lat},
		Thruster{Name: "STBD-FWD", X: 0.42, Y: 0.45, DX: 1, DY: 0, MaxKN: lat},
		Thruster{Name: "STBD-AFT", X: 0.62, Y: -0.55, DX: 1, DY: 0, MaxKN: lat},
		Thruster{Name: "VENT-FWD", X: 0, Y: 0.5, DX: 0, DY: -1, Side: true, MaxKN: up},
		Thruster{Name: "VENT-AFT", X: 0, Y: -0.6, DX: 0, DY: -1, Side: true, MaxKN: up},
		Thruster{Name: "DORS-FWD", X: 0, Y: 0.5, DX: 0, DY: 1, Side: true, MaxKN: up},
		Thruster{Name: "DORS-AFT", X: 0, Y: -0.6, DX: 0, DY: 1, Side: true, MaxKN: up},
	)
	return y
}

// MassT is the current ship mass in tonnes (dry mass + propellant).
func (s *Ship) MassT() float64 {
	y := s.Subs
	return s.Spec.Mass - y.Spec.H2Cap/1000 + y.H2/1000
}

// IspNow returns the effective specific impulse.
func (y *Systems) IspNow(boost bool) float64 {
	isp := y.Spec.Isp
	if y.EngMode == EngEconomy {
		isp *= 1.8
	}
	if boost {
		isp *= 0.7
	}
	return isp
}

// ModeThrust is the thrust multiplier of the engine mode.
func (y *Systems) ModeThrust() float64 {
	if y.EngMode == EngEconomy {
		return 0.45
	}
	return 1
}

// DeltaV is the remaining delta-v (km/s) by the rocket equation.
func (s *Ship) DeltaV() float64 {
	y := s.Subs
	m1 := s.MassT()
	m0 := m1 - y.H2/1000
	if m0 <= 0 {
		return 0
	}
	return y.IspNow(false) * g0 / 1000 * math.Log(m1/m0)
}

// Performance factors used by the flight model.
func (s *Ship) perf() (main, rcs float64) {
	y := s.Subs
	if y.H2 <= 0 {
		return 0, 0
	}
	massK := s.Spec.Mass / s.MassT()
	return y.EngFactor * y.Limiter * y.ModeThrust() * massK, y.RCSFactor * y.Limiter * massK
}

// burnFuel removes propellant for an acceleration a (km/s^2, magnitude) over h seconds.
func (s *Ship) burnFuel(a, h float64, boost bool) {
	y := s.Subs
	if a <= 0 || y.H2 <= 0 {
		return
	}
	F := s.MassT() * 1000 * a * 1000 // N
	mdot := F / (y.IspNow(boost) * g0)
	y.H2 = math.Max(0, y.H2-mdot*h)
	y.flowAcc += mdot * h
}

// ---------------------------------------------------------------------------
// per-frame systems update

func (s *Ship) updateSystems(g *Game, dt, simDt float64) {
	y := s.Subs
	sc := y.Spec.Scale
	// effective integration step: thermal/electrical states settle quickly, so
	// clamp huge time-warp steps
	h := math.Min(simDt, 2)
	if h <= 0 {
		h = 0
	}
	// fuel flow (measured during the flight substeps)
	if simDt > 0 {
		y.H2Flow = y.flowAcc / simDt
	}
	y.flowAcc = 0

	// ---- activity
	thr := s.Thrust
	main := math.Max(0, thr.Y)
	rcs := (math.Abs(thr.X) + math.Abs(thr.Z) + math.Max(0, -thr.Y) + s.RotCmd.Len()*0.6) / 2
	y.mainLoad += (main - y.mainLoad) * (1 - math.Exp(-dt/0.3))
	y.rcsLoad += (rcs - y.rcsLoad) * (1 - math.Exp(-dt/0.2))
	qd := 0.0
	switch s.QS {
	case QSpool:
		qd = 1
		if s.QJump {
			qd = 1.5
		}
	case QTravel:
		qd = 0.35
	}
	y.qdLoad += (qd - y.qdLoad) * (1 - math.Exp(-dt/0.5))

	// ---- demand (MW)
	cl := 0.0
	for _, c := range y.Coolers {
		if c {
			cl++
		}
	}
	dem := [numConsumers]float64{
		PLife:     0.35 * sc,
		PAvionics: 0.6 * sc,
		PSensors:  0.9 * sc,
		PEngines:  (0.6 + 11*y.mainLoad) * sc,
		PRCS:      (0.15 + 3*y.rcsLoad) * sc,
		PQuantum:  (0.3 + 20*y.qdLoad) * sc,
		PCoolers:  1.3 * cl * y.CoolSet * sc,
		PLights:   0.01,
	}
	if y.Radiator {
		dem[PCoolers] += 0.1 * sc
	}
	total := 0.0
	for i := range y.Cons {
		c := &y.Cons[i]
		c.Demand = dem[i]
		if c.On {
			total += c.Demand
		}
	}

	// ---- generation: reactor follows load (AUTO) or a set point (MANUAL)
	y.ReactorMax = y.Spec.ReactorMW * 1.1 * smoothstep(tempCritical[TReactor]+60, tempCritical[TReactor]-40, y.Temp[TReactor])
	want := 0.0
	switch y.ReactorMode {
	case 1:
		want = total
		if y.BattOn && y.Batt < y.Spec.BattMWh*0.98 {
			want += math.Min(y.Spec.BattMW*0.5, (y.Spec.BattMWh-y.Batt)*3600/30)
		}
		want = math.Min(want, y.Spec.ReactorMW)
	case 2:
		want = y.ReactorSet * y.Spec.ReactorMW
	}
	want = math.Min(want, y.ReactorMax)
	ramp := y.Spec.ReactorMW * 0.12 * h // 12% per second
	if y.ReactorOut < want {
		y.ReactorOut = math.Min(want, y.ReactorOut+ramp)
	} else {
		y.ReactorOut = math.Max(want, y.ReactorOut-ramp*2)
	}
	if y.ReactorMode == 0 {
		y.ReactorOut = math.Max(0, y.ReactorOut-ramp*3)
	}

	// ---- battery buffers the difference
	avail := y.ReactorOut
	surplus := y.ReactorOut - total
	y.BattFlow = 0
	if y.BattOn {
		if surplus > 0 {
			ch := math.Min(surplus, y.Spec.BattMW)
			ch = math.Min(ch, (y.Spec.BattMWh-y.Batt)*3600/math.Max(h, 1e-3))
			y.BattFlow = math.Max(ch, 0)
		} else if y.Batt > 0 {
			dis := math.Min(-surplus, y.Spec.BattMW)
			dis = math.Min(dis, y.Batt*3600/math.Max(h, 1e-3))
			y.BattFlow = -dis
			avail += dis
		}
		y.Batt = clamp(y.Batt+y.BattFlow*h/3600, 0, y.Spec.BattMWh)
	}

	// ---- distribute by priority
	left := avail
	for p := 1; p <= 3; p++ {
		need := 0.0
		for i := range y.Cons {
			if y.Cons[i].On && y.Cons[i].Prio == p {
				need += y.Cons[i].Demand
			}
		}
		f := 1.0
		if need > left {
			f = left / need
		}
		for i := range y.Cons {
			c := &y.Cons[i]
			if c.Prio != p {
				continue
			}
			if !c.On {
				c.Supply = 0
				continue
			}
			c.Supply = c.Demand * f
		}
		left = math.Max(0, left-need*f)
	}
	y.Gen = y.ReactorOut + math.Max(0, -y.BattFlow)
	y.Use = 0
	for i := range y.Cons {
		y.Use += y.Cons[i].Supply
	}

	// ---- thermal model
	coolCap := 0.0
	for _, c := range y.Coolers {
		if c {
			coolCap += 1
		}
	}
	coolCap *= y.CoolSet * y.Cons[PCoolers].Ratio()
	if y.Radiator {
		coolCap *= 1.25
	}
	// passive radiation always removes a little heat
	coolCap += 0.25
	// environment: sunlight on the hull and atmospheric heating
	st := s.Sys.Star
	dAU := s.Pos().Sub(st.Pos).Len() / AU
	lum := math.Pow(10, -0.4*(st.AbsMag-4.83))
	sunT := 278 * math.Pow(lum, 0.25) / math.Sqrt(math.Max(dAU, 0.003))
	sunT *= 0.15 + 0.85*s.sunlit(g)
	sunT = math.Max(sunT, 40)
	if s.Ref.Atmo != nil && s.Ref.Kind != KStar && s.Altitude() < s.Ref.Atmo.H*0.5 {
		sunT = mix(sunT, 288, 0.8) // conduction with the air
		if s.Ref.Surf == SVenus {
			sunT = 735
		}
	}
	y.envTemp = sunT
	waste := y.ReactorOut / y.Spec.ReactorMW // 0..1.1
	eq := [numTemps]float64{
		TReactor:  300 + 220*waste + 900*waste*waste/(coolCap*0.5+0.01)*0.5,
		TEngines:  320 + 1150*y.mainLoad/(0.45+0.27*coolCap),
		TRCS:      300 + 520*y.rcsLoad/(0.6+0.2*coolCap),
		TQuantum:  295 + 230*y.qdLoad/(0.45+0.27*coolCap),
		TBattery:  296 + 40*math.Abs(y.BattFlow)/y.Spec.BattMW/(0.5+0.25*coolCap),
		TAvionics: 304 + 30/(0.5+0.25*coolCap)*y.Cons[PAvionics].Ratio(),
		TCabin:    294,
		THull:     sunT + s.Heat*1800,
	}
	if !y.Cons[PLife].On || y.Cons[PLife].Ratio() < 0.5 {
		eq[TCabin] = mix(sunT, 294, 0.3)
	}
	taus := [numTemps]float64{25, 12, 6, 15, 40, 30, 240, 20}
	for i := range y.Temp {
		k := 1 - math.Exp(-h/taus[i])
		y.Temp[i] += (eq[i] - y.Temp[i]) * k
	}

	// ---- performance factors
	engHeat := smoothstep(tempCritical[TEngines]+150, tempCritical[TEngines]-100, y.Temp[TEngines])
	y.EngFactor = y.Cons[PEngines].Ratio() * engHeat
	y.RCSFactor = y.Cons[PRCS].Ratio() * smoothstep(tempCritical[TRCS]+100, tempCritical[TRCS]-80, y.Temp[TRCS])
	y.QDFactor = y.Cons[PQuantum].Ratio() * smoothstep(tempCritical[TQuantum], tempCaution[TQuantum], y.Temp[TQuantum])

	// ---- thrusters
	rc := s.RotCmd
	tx, ty, tz := thr.X, thr.Y, thr.Z
	total = 0
	for i := range y.Thrusters {
		t := &y.Thrusters[i]
		o := 0.0
		switch t.Name {
		case "RETRO-L", "RETRO-R":
			o = math.Max(0, -ty)
		case "PORT-FWD":
			o = math.Max(0, tx) + math.Max(0, rc.Z)*0.6
		case "PORT-AFT":
			o = math.Max(0, tx) + math.Max(0, -rc.Z)*0.6
		case "STBD-FWD":
			o = math.Max(0, -tx) + math.Max(0, -rc.Z)*0.6
		case "STBD-AFT":
			o = math.Max(0, -tx) + math.Max(0, rc.Z)*0.6
		case "VENT-FWD":
			o = math.Max(0, tz) + math.Max(0, rc.X)*0.6 + math.Abs(rc.Y)*0.25
		case "VENT-AFT":
			o = math.Max(0, tz) + math.Max(0, -rc.X)*0.6 + math.Abs(rc.Y)*0.25
		case "DORS-FWD":
			o = math.Max(0, -tz) + math.Max(0, -rc.X)*0.6 + math.Abs(rc.Y)*0.25
		case "DORS-AFT":
			o = math.Max(0, -tz) + math.Max(0, rc.X)*0.6 + math.Abs(rc.Y)*0.25
		default:
			if t.Main {
				o = main
			}
		}
		o = clamp(o, 0, 1.7)
		if y.H2 <= 0 || s.QS != QIdle || s.Landed {
			o = 0
		}
		t.Out += (o - t.Out) * (1 - math.Exp(-dt/0.08))
		total += t.Out * t.MaxKN
	}
	y.ThrustKN = total
	y.AccelG = s.Gs

	// ---- cautions and warnings
	y.Cautions = y.Cautions[:0]
	y.Warnings = y.Warnings[:0]
	for i := range y.Temp {
		if i == TCabin || i == THull && s.Heat < 0.05 && y.Temp[i] < tempCaution[i] {
			if i == TCabin && (y.Temp[i] < 280 || y.Temp[i] > tempCaution[i]) {
				y.Warnings = append(y.Warnings, fmt.Sprintf("CABIN TEMP %.0f°C", y.Temp[i]-273.15))
			}
			continue
		}
		if y.Temp[i] > tempCritical[i] {
			y.Warnings = append(y.Warnings, tempNames[i]+" OVERHEAT")
		} else if y.Temp[i] > tempCaution[i] {
			y.Cautions = append(y.Cautions, tempNames[i]+" HOT")
		}
	}
	if y.H2 <= 0 {
		y.Warnings = append(y.Warnings, "PROPELLANT EXHAUSTED")
	} else if y.H2 < y.Spec.H2Cap*0.1 {
		y.Cautions = append(y.Cautions, "PROPELLANT LOW")
	}
	if y.ReactorMode == 0 {
		y.Cautions = append(y.Cautions, "REACTOR OFFLINE")
	}
	if y.Use < total*0.97 && total > 0 && y.Gen < y.Use+0.01 {
		y.Cautions = append(y.Cautions, "POWER DEFICIT")
	}
	for i := range y.Cons {
		c := &y.Cons[i]
		if c.On && c.Demand > 0.05 && c.Ratio() < 0.9 {
			y.Cautions = append(y.Cautions, consumerNames[i]+" UNDERPOWERED")
		}
	}
	if y.BattOn && y.Batt < y.Spec.BattMWh*0.1 {
		y.Cautions = append(y.Cautions, "BATTERY LOW")
	}
	if !y.Cons[PLife].On {
		y.Warnings = append(y.Warnings, "LIFE SUPPORT OFF")
	}
	for i := range y.Cons {
		if i != PLife && i != PLights && !y.Cons[i].On {
			y.Cautions = append(y.Cautions, consumerNames[i]+" BREAKER OPEN")
		}
	}
	if !y.BattOn {
		y.Cautions = append(y.Cautions, "BATTERY ISOLATED")
	}
	switch {
	case !y.Coolers[0] && !y.Coolers[1]:
		y.Cautions = append(y.Cautions, "ALL COOLERS OFF")
	case !y.Coolers[0]:
		y.Cautions = append(y.Cautions, "COOLER A OFF")
	case !y.Coolers[1]:
		y.Cautions = append(y.Cautions, "COOLER B OFF")
	}
	if !y.Radiator {
		y.Cautions = append(y.Cautions, "RADIATORS STOWED")
	}
	if s.Hull < 50 {
		y.Warnings = append(y.Warnings, fmt.Sprintf("HULL INTEGRITY %.0f%%", s.Hull))
	}
	if s.Fuel < 10 {
		y.Cautions = append(y.Cautions, "QUANTUM FUEL LOW")
	}

	// ---- history (real time)
	y.histT += dt
	if y.histT >= 0.25 {
		y.histT = 0
		y.Hist.push(s, y)
	}
}

// sunlit returns 1 in sunlight, 0 in the shadow of the reference body.
func (s *Ship) sunlit(g *Game) float64 {
	b := s.Ref
	if b.Kind == KStar || b.Kind == KStation || b.Kind == KCity {
		return 1
	}
	p := s.Pos()
	L := s.Sys.Star.Pos.Sub(p).Norm()
	v := b.Pos.Sub(p)
	t := v.Dot(L)
	if t <= 0 {
		return 1
	}
	perp := v.Sub(L.Mul(t)).Len()
	return smoothstep(b.Radius*0.98, b.Radius*1.02, perp)
}

// ---------------------------------------------------------------------------
// history buffers for the console graphs

const histLen = 480 // 2 minutes at 4 Hz

type Series struct {
	V   [histLen]float64
	N   int // samples written
	pos int
}

func (s *Series) Push(v float64) {
	s.V[s.pos] = v
	s.pos = (s.pos + 1) % histLen
	s.N++
}

// At returns the i-th most recent sample counting from the oldest kept (0..Len-1).
func (s *Series) Len() int { return min(s.N, histLen) }
func (s *Series) At(i int) float64 {
	n := s.Len()
	start := (s.pos - n + histLen) % histLen
	return s.V[(start+i)%histLen]
}
func (s *Series) Last() float64 {
	if s.N == 0 {
		return 0
	}
	return s.V[(s.pos-1+histLen)%histLen]
}

type SysHistory struct {
	Gen, Use, Batt, Thrust, Accel, H2, Speed, Alt Series
	Temp                                          [numTemps]Series
}

func newSysHistory() *SysHistory { return &SysHistory{} }

func (hh *SysHistory) push(s *Ship, y *Systems) {
	hh.Gen.Push(y.Gen)
	hh.Use.Push(y.Use)
	hh.Batt.Push(y.Batt / y.Spec.BattMWh * 100)
	hh.Thrust.Push(y.ThrustKN)
	hh.Accel.Push(s.Gs)
	hh.H2.Push(y.H2 / y.Spec.H2Cap * 100)
	spd := s.RelVel.Sub(s.frameVel()).Len() * 1000
	if s.QS == QTravel {
		spd = s.QV * 1000
	}
	hh.Speed.Push(spd)
	hh.Alt.Push(s.Altitude())
	for i := range y.Temp {
		hh.Temp[i].Push(y.Temp[i])
	}
}

// ---------------------------------------------------------------------------
// attitude hold (SAS)

// holdDir returns the world direction the nose should point at for the hold mode
// (and an up hint), or ok=false.
func (s *Ship) holdDir(g *Game) (Vec3, Vec3, bool) {
	y := s.Subs
	v := s.RelVel
	r := s.Rel.Norm()
	n := s.Rel.Cross(v).Norm()
	up := s.Q.Up()
	switch y.Hold {
	case HoldPrograde, HoldRetrograde:
		if v.Len2() < 1e-12 {
			return Vec3{}, up, false
		}
		d := v.Norm()
		if y.Hold == HoldRetrograde {
			d = d.Neg()
		}
		return d, r, true
	case HoldNormal, HoldAntiNormal:
		if n.Len2() < 1e-9 {
			return Vec3{}, up, false
		}
		if y.Hold == HoldAntiNormal {
			n = n.Neg()
		}
		return n, r, true
	case HoldRadialOut:
		return r, n, true
	case HoldRadialIn:
		return r.Neg(), n, true
	case HoldTarget, HoldAntiTarget:
		if g.Target == nil {
			return Vec3{}, up, false
		}
		d := g.targetPos(g.Target, s).Sub(s.Pos())
		if d.Len2() == 0 {
			return Vec3{}, up, false
		}
		d = d.Norm()
		if y.Hold == HoldAntiTarget {
			d = d.Neg()
		}
		return d, r, true
	case HoldHorizon:
		f := s.Q.Fwd()
		f = f.Sub(r.Mul(f.Dot(r)))
		if f.Len2() < 1e-9 {
			f = n.Cross(r)
		}
		return f.Norm(), r, true
	}
	return Vec3{}, up, false
}

// applyHold turns the ship towards the hold direction at the ship's own turn rates.
// Returns the commanded body rates (rad/s).
func (s *Ship) applyHold(g *Game, dt float64) (Vec3, bool) {
	y := s.Subs
	if y.Hold == HoldOff {
		return Vec3{}, false
	}
	sp := s.Spec
	maxR := Vec3{sp.Pitch * deg, sp.Roll * deg, sp.Yaw * deg}
	d, upHint, ok := s.holdDir(g)
	if !ok {
		return Vec3{}, true
	}
	want := QLookAt(d, upHint)
	if y.Hold != HoldHorizon && y.Hold != HoldRadialOut && y.Hold != HoldRadialIn {
		// keep the current roll: only point the nose
		want = QLookAt(d, s.Q.Up())
	}
	// error rotation in body frame
	e := s.Q.Conj().Mul(want).Norm()
	if e.W < 0 {
		e = Quat{-e.W, -e.X, -e.Y, -e.Z}
	}
	ang := 2 * math.Acos(clamp(e.W, -1, 1))
	axis := Vec3{e.X, e.Y, e.Z}
	if axis.Len2() < 1e-14 || ang < 1e-5 {
		return Vec3{}, true
	}
	axis = axis.Norm()
	// body rates: X pitch, Y roll, Z yaw (matching AngVel)
	rate := math.Min(ang*2.2, 1) // proportional, saturating
	w := axis.Mul(rate)
	w = Vec3{clamp(w.X*maxR.X, -maxR.X, maxR.X), clamp(w.Y*maxR.Y, -maxR.Y, maxR.Y), clamp(w.Z*maxR.Z, -maxR.Z, maxR.Z)}
	_ = dt
	return w, true
}
