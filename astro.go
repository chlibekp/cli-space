package main

import (
	"math"
	"strings"
	"time"
)

const (
	AU        = 149597870.7      // km
	LY        = 9460730472580.8  // km
	CLight    = 299792.458       // km/s
	SunGM     = 1.32712440018e11 // km^3/s^2
	J2000Unix = 946728000.0      // 2000-01-01 12:00 UTC
	Obliquity = 23.4392911 * deg // J2000 obliquity of the ecliptic
	EarthR    = 6371.0
	SolarR    = 695700.0
)

// World frame: heliocentric ecliptic J2000, Z = ecliptic north, X = vernal equinox.

func simTimeFromUnix(t time.Time) float64 {
	return float64(t.UnixNano())/1e9 - J2000Unix
}

func unixFromSimTime(s float64) time.Time {
	sec := s + J2000Unix
	return time.Unix(int64(math.Floor(sec)), int64((sec-math.Floor(sec))*1e9)).UTC()
}

// eqToEcl converts an equatorial J2000 vector to ecliptic J2000.
func eqToEcl(v Vec3) Vec3 {
	c, s := math.Cos(Obliquity), math.Sin(Obliquity)
	return Vec3{v.X, c*v.Y + s*v.Z, -s*v.Y + c*v.Z}
}

// radec returns the ecliptic unit vector for right ascension/declination in degrees.
func radec(ra, dec float64) Vec3 {
	ra *= deg
	dec *= deg
	return eqToEcl(Vec3{math.Cos(dec) * math.Cos(ra), math.Cos(dec) * math.Sin(ra), math.Sin(dec)})
}

func hms(h, m, s float64) float64 { return (h + m/60 + s/3600) * 15 }
func dms(d, m, s float64) float64 {
	if d < 0 || (d == 0 && m < 0) {
		return d - m/60 - s/3600
	}
	return d + m/60 + s/3600
}

// ---------------------------------------------------------------------------
// Orbits

type OrbitKind int

const (
	OFixed OrbitKind = iota
	OKepler
	OLunar
	OCircular
)

type Orbit struct {
	Kind OrbitKind
	// JPL approximate Keplerian elements (a AU, e, I, L, long.peri, long.node) and rates per century
	El, Rate [6]float64
	EMB      bool // Earth: elements are of the Earth-Moon barycentre
	// Circular orbits
	A, Period  float64 // km, days (negative = retrograde)
	Inc, Node  float64 // degrees
	Phase      float64 // degrees at J2000
	Equatorial bool    // orbit referenced to parent's equator rather than the ecliptic
}

func solveKepler(M, e float64) float64 {
	E := M + e*math.Sin(M)
	for i := 0; i < 8; i++ {
		dE := (E - e*math.Sin(E) - M) / (1 - e*math.Cos(E))
		E -= dE
		if math.Abs(dE) < 1e-12 {
			break
		}
	}
	return E
}

func keplerPos(o *Orbit, t float64) Vec3 {
	T := t / (86400 * 36525)
	var el [6]float64
	for i := range el {
		el[i] = o.El[i] + o.Rate[i]*T
	}
	a, e := el[0]*AU, el[1]
	I, L, wb, Om := el[2]*deg, el[3]*deg, el[4]*deg, el[5]*deg
	w := wb - Om
	M := math.Mod(L-wb, 2*math.Pi)
	E := solveKepler(M, e)
	xp := a * (math.Cos(E) - e)
	yp := a * math.Sqrt(1-e*e) * math.Sin(E)
	cw, sw, cO, sO, cI, sI := math.Cos(w), math.Sin(w), math.Cos(Om), math.Sin(Om), math.Cos(I), math.Sin(I)
	return Vec3{
		(cw*cO-sw*sO*cI)*xp + (-sw*cO-cw*sO*cI)*yp,
		(cw*sO+sw*cO*cI)*xp + (-sw*sO+cw*cO*cI)*yp,
		(sw*sI)*xp + (cw*sI)*yp,
	}
}

// lunarPos: low precision geocentric Moon position (ecliptic, km).
func lunarPos(t float64) Vec3 {
	d := t / 86400
	L := (218.316 + 13.176396*d) * deg
	M := (134.963 + 13.064993*d) * deg
	F := (93.272 + 13.229350*d) * deg
	D := (297.850 + 12.190749*d) * deg
	Ms := (357.529 + 0.98560028*d) * deg
	lam := L + (6.289*math.Sin(M)+1.274*math.Sin(2*D-M)+0.658*math.Sin(2*D)+0.214*math.Sin(2*M)-0.186*math.Sin(Ms)-0.114*math.Sin(2*F))*deg
	bet := (5.128*math.Sin(F) + 0.281*math.Sin(M+F) + 0.278*math.Sin(M-F)) * deg
	r := 385001 - 20905*math.Cos(M) - 3699*math.Cos(2*D-M) - 2956*math.Cos(2*D)
	return Vec3{r * math.Cos(bet) * math.Cos(lam), r * math.Cos(bet) * math.Sin(lam), r * math.Sin(bet)}
}

// ---------------------------------------------------------------------------
// Bodies

type Kind int

const (
	KStar Kind = iota
	KPlanet
	KMoon
	KDwarf
	KStation
	KCity
)

func (k Kind) String() string {
	return [...]string{"Star", "Planet", "Moon", "Dwarf planet", "Station", "City"}[k]
}

type SurfType int

const (
	SStar SurfType = iota
	SEarth
	SMoon
	SMercury
	SVenus
	SMars
	SJupiter
	SSaturn
	SUranus
	SNeptune
	SPluto
	SIo
	SEuropa
	SGanymede
	SCallisto
	STitan
	SIcy
	SRocky
	SEyeball
	SOcean
	SLava
	SGasGiant
	SCharon
	STriton
	SEnceladus
	SIapetus
)

type Atmos struct {
	H      float64 // thickness (km)
	BetaR  Vec3    // Rayleigh-like scattering coefficients per km at sea level
	HR     float64 // scale height
	BetaM  float64 // Mie scattering per km
	HM     float64
	G      float64 // Mie anisotropy
	MieCol Vec3    // Mie colour tint (dust)
	Sun    float64 // light intensity for scattering
	Clouds bool
}

type Ring struct {
	Inner, Outer float64
}

type Body struct {
	Name, Desc string
	Kind       Kind
	Sys        *System
	Parent     *Body
	Children   []*Body
	Radius     float64 // equatorial radius (km)
	Flat       float64 // flattening
	GM         float64
	Orbit      Orbit
	PoleRA     float64
	PoleDec    float64
	W0, Wdot   float64 // prime meridian at J2000 (deg) and rate (deg/day)
	Temp       float64 // stars: effective temperature
	AbsMag     float64 // stars: absolute visual magnitude
	Albedo     float64
	Surf       SurfType
	Seed       int
	Tint       Col
	Atmo       *Atmos
	Ring       *Ring
	Mesh       *Mesh
	Lat, Lon   float64 // cities / surface sites (deg)
	Pop        float64 // cities: millions
	SOI        float64
	Orbiting   string // for UI
	Gravity    float64

	// dynamic state (system-local, km and km/s)
	Pos, Vel   Vec3
	AX, AY, AZ Vec3 // body-fixed axes: AX prime meridian, AZ north pole
	Omega      float64
	Q          Quat // mesh orientation
}

type System struct {
	Name   string
	Pos    Vec3 // km from the Sun (ecliptic J2000)
	DistLY float64
	Star   *Body
	Bodies []*Body
	Desc   string
}

func (b *Body) Abs() Vec3 { return b.Sys.Pos.Add(b.Pos) }

// SurfaceRadius returns the radius at a body-fixed direction (accounts for flattening).
func (b *Body) SurfaceRadius(dirWorld Vec3) float64 {
	if b.Flat == 0 {
		return b.Radius
	}
	// exact radius of the oblate spheroid along this direction
	z := dirWorld.Norm().Dot(b.AZ)
	k := 1 / (1 - b.Flat)
	return b.Radius / math.Sqrt(1+z*z*(k*k-1))
}

func (b *Body) Solid() bool {
	switch b.Surf {
	case SJupiter, SSaturn, SUranus, SNeptune, SGasGiant, SStar:
		return false
	}
	return b.Kind != KStation && b.Kind != KCity
}

// WorldToLocal converts a world direction/position (relative to body centre) to body-fixed.
func (b *Body) WorldToLocal(v Vec3) Vec3 {
	return Vec3{v.Dot(b.AX), v.Dot(b.AY), v.Dot(b.AZ)}
}

func (b *Body) LocalToWorld(v Vec3) Vec3 {
	return b.AX.Mul(v.X).Add(b.AY.Mul(v.Y)).Add(b.AZ.Mul(v.Z))
}

func latLonVec(lat, lon float64) Vec3 {
	la, lo := lat*deg, lon*deg
	return Vec3{math.Cos(la) * math.Cos(lo), math.Cos(la) * math.Sin(lo), math.Sin(la)}
}

// bodyFrame computes body-fixed axes from IAU style pole/meridian elements.
func bodyFrame(ra, dec, W float64) (ax, ay, az Vec3) {
	az = radec(ra, dec)
	node := eqToEcl(Vec3{math.Cos((ra + 90) * deg), math.Sin((ra + 90) * deg), 0})
	y0 := az.Cross(node)
	w := W * deg
	ax = node.Mul(math.Cos(w)).Add(y0.Mul(math.Sin(w)))
	ay = az.Cross(ax)
	return
}

// relPos computes a body's position relative to its parent at time t.
func (b *Body) relPos(t float64) Vec3 {
	o := &b.Orbit
	switch o.Kind {
	case OKepler:
		p := keplerPos(o, t)
		if o.EMB {
			p = p.Sub(lunarPos(t).Mul(1 / 82.30057))
		}
		return p
	case OLunar:
		return lunarPos(t)
	case OCircular:
		th := (o.Phase + 360*t/(o.Period*86400)) * deg
		var X, Y, Z Vec3
		if o.Equatorial && b.Parent != nil {
			p := b.Parent
			X, _, Z = bodyFrame(p.PoleRA, p.PoleDec, 0)
			Y = Z.Cross(X)
		} else {
			X, Y, Z = V(1, 0, 0), V(0, 1, 0), V(0, 0, 1)
		}
		// rotate by node about Z, then incline about the node line
		n := o.Node * deg
		Xn := X.Mul(math.Cos(n)).Add(Y.Mul(math.Sin(n)))
		Yn := Z.Cross(Xn)
		i := o.Inc * deg
		Yi := Yn.Mul(math.Cos(i)).Add(Z.Mul(math.Sin(i)))
		return Xn.Mul(o.A * math.Cos(th)).Add(Yi.Mul(o.A * math.Sin(th)))
	}
	return Vec3{}
}

// ---------------------------------------------------------------------------
// Universe

type CatStar struct {
	Name   string
	Dir    Vec3    // unit vector from the Sun
	Dist   float64 // km
	AbsMag float64
	Col    Col
}

type BgStar struct {
	Dir Vec3
	Mag float64
	Col Col
}

type Universe struct {
	Systems []*System
	Bodies  []*Body // all bodies (ordered parents first within each system)
	Cat     []CatStar
	Bg      []BgStar
	Sol     *System
	T       float64
}

func (u *Universe) Find(name string) *Body {
	for _, b := range u.Bodies {
		if b.Name == name {
			return b
		}
	}
	for _, b := range u.Bodies {
		if strings.EqualFold(b.Name, name) {
			return b
		}
	}
	return nil
}

// Update recomputes positions, velocities and orientations for time t.
func (u *Universe) Update(t float64) {
	u.T = t
	const h = 30.0
	for _, s := range u.Systems {
		for _, b := range s.Bodies {
			u.updateBody(b, t, h)
		}
	}
}

func (u *Universe) updateBody(b *Body, t, h float64) {
	d := t / 86400
	var ppos, pvel Vec3
	if b.Parent != nil {
		ppos, pvel = b.Parent.Pos, b.Parent.Vel
	}
	switch b.Kind {
	case KCity:
		p := b.Parent
		r := p.LocalToWorld(latLonVec(b.Lat, b.Lon))
		r = r.Mul(p.SurfaceRadius(r))
		b.Pos = ppos.Add(r)
		b.Vel = pvel.Add(p.AZ.Mul(p.Omega).Cross(r))
		b.AZ = r.Norm()
		return
	default:
		if b.Orbit.Kind == OFixed {
			b.Pos, b.Vel = ppos, pvel
		} else {
			r := b.relPos(t)
			r1 := b.relPos(t + h)
			r0 := b.relPos(t - h)
			b.Pos = ppos.Add(r)
			b.Vel = pvel.Add(r1.Sub(r0).Mul(1 / (2 * h)))
		}
	}
	if b.Kind == KStation {
		// station axis points along its orbit (docking port forward) and spins about it
		r0 := b.relPos(t)
		v := b.relPos(t + 1).Sub(r0)
		base := QLookAt(v, r0)
		b.Q = base.Mul(QAxisAngle(V(0, 1, 0), b.Wdot*deg*t))
		return
	}
	b.AX, b.AY, b.AZ = bodyFrame(b.PoleRA, b.PoleDec, b.W0+b.Wdot*d)
	b.Omega = b.Wdot * deg / 86400
}

// ---------------------------------------------------------------------------
// Data

func planet(name string, r, gm float64, el, rate [6]float64) *Body {
	return &Body{Name: name, Kind: KPlanet, Radius: r, GM: gm, Orbit: Orbit{Kind: OKepler, El: el, Rate: rate}, Albedo: 0.3}
}

func moonC(name string, r, gm, aKm, periodDays, phase float64, surf SurfType) *Body {
	return &Body{Name: name, Kind: KMoon, Radius: r, GM: gm, Surf: surf,
		Orbit: Orbit{Kind: OCircular, A: aKm, Period: periodDays, Phase: phase, Equatorial: true}, Albedo: 0.3}
}

func (s *System) add(parent *Body, b *Body) *Body {
	b.Sys = s
	b.Parent = parent
	if parent != nil {
		parent.Children = append(parent.Children, b)
		b.Orbiting = parent.Name
	}
	// default orientation: ecliptic-ish pole, rotation from orbit (tidally locked) for moons
	if b.PoleRA == 0 && b.PoleDec == 0 && b.Kind != KCity && b.Kind != KStation {
		if parent != nil && b.Kind == KMoon {
			b.PoleRA, b.PoleDec = parent.PoleRA, parent.PoleDec
			if b.Orbit.Period != 0 {
				b.Wdot = 360 / b.Orbit.Period
				b.W0 = b.Orbit.Phase + 180
			}
		} else {
			b.PoleRA, b.PoleDec = 270, 66.56
			if b.Wdot == 0 {
				b.Wdot = 360
			}
		}
	}
	s.Bodies = append(s.Bodies, b)
	return b
}

func earthAtmo() *Atmos {
	return &Atmos{H: 100, BetaR: V(5.8e-3, 13.5e-3, 33.1e-3), HR: 8, BetaM: 21e-3, HM: 1.2, G: 0.76, MieCol: V(1, 1, 1), Sun: 7, Clouds: true}
}

func NewUniverse() *Universe {
	u := &Universe{}

	// ---------------------------------------------------------------- Sol
	sol := &System{Name: "Sol", Desc: "Home system"}
	u.Sol = sol
	sun := sol.add(nil, &Body{Name: "Sun", Kind: KStar, Radius: SolarR, GM: SunGM, Temp: 5772, AbsMag: 4.83,
		PoleRA: 286.13, PoleDec: 63.87, W0: 84.176, Wdot: 14.1844, Surf: SStar, Desc: "G2V main-sequence star"})
	sol.Star = sun

	mercury := sol.add(sun, planet("Mercury", 2439.7, 22032,
		[6]float64{0.38709927, 0.20563593, 7.00497902, 252.25032350, 77.45779628, 48.33076593},
		[6]float64{0.00000037, 0.00001906, -0.00594749, 149472.67411175, 0.16047689, -0.12534081}))
	mercury.PoleRA, mercury.PoleDec, mercury.W0, mercury.Wdot = 281.0103, 61.4155, 329.5988, 6.1385108
	mercury.Surf, mercury.Albedo, mercury.Desc = SMercury, 0.14, "Smallest planet, scorched and cratered"

	venus := sol.add(sun, planet("Venus", 6051.8, 324859,
		[6]float64{0.72333566, 0.00677672, 3.39467605, 181.97909950, 131.60246718, 76.67984255},
		[6]float64{0.00000390, -0.00004107, -0.00078890, 58517.81538729, 0.00268329, -0.27769418}))
	venus.PoleRA, venus.PoleDec, venus.W0, venus.Wdot = 272.76, 67.16, 160.20, -1.4813688
	venus.Surf, venus.Albedo, venus.Desc = SVenus, 0.75, "Runaway greenhouse; 92 bar CO2 atmosphere"
	venus.Atmo = &Atmos{H: 120, BetaR: V(6e-3, 5e-3, 2.5e-3), HR: 15, BetaM: 4e-3, HM: 8, G: 0.7, MieCol: V(1, 0.85, 0.55), Sun: 16}

	earth := sol.add(sun, planet("Earth", 6378.137, 398600.4418,
		[6]float64{1.00000261, 0.01671123, -0.00001531, 100.46457166, 102.93768193, 0.0},
		[6]float64{0.00000562, -0.00004392, -0.01294668, 35999.37244981, 0.32327364, 0.0}))
	earth.Orbit.EMB = true
	earth.Flat = 1 / 298.257
	earth.PoleRA, earth.PoleDec, earth.W0, earth.Wdot = 0, 90, 190.147, 360.9856235
	earth.Surf, earth.Albedo, earth.Desc = SEarth, 0.30, "Home. 8 billion people"
	earth.Atmo = earthAtmo()

	moon := sol.add(earth, &Body{Name: "Moon", Kind: KMoon, Radius: 1737.4, GM: 4902.8, Orbit: Orbit{Kind: OLunar},
		PoleRA: 269.9949, PoleDec: 66.5392, W0: 38.3213, Wdot: 13.17635815, Surf: SMoon, Albedo: 0.12, Desc: "Earth's natural satellite"})
	_ = moon

	mars := sol.add(sun, planet("Mars", 3396.2, 42828.37,
		[6]float64{1.52371034, 0.09339410, 1.84969142, -4.55343205, -23.94362959, 49.55953891},
		[6]float64{0.00001847, 0.00007882, -0.00813131, 19140.30268499, 0.44441088, -0.29257343}))
	mars.Flat = 0.00589
	mars.PoleRA, mars.PoleDec, mars.W0, mars.Wdot = 317.68143, 52.88650, 176.630, 350.89198226
	mars.Surf, mars.Albedo, mars.Desc = SMars, 0.25, "The red planet; thin CO2 atmosphere"
	mars.Atmo = &Atmos{H: 80, BetaR: V(1.2e-4, 1.0e-4, 0.7e-4), HR: 11, BetaM: 2.5e-3, HM: 11, G: 0.6, MieCol: V(1.0, 0.6, 0.35), Sun: 18}
	sol.add(mars, moonC("Phobos", 11.1, 7.087e-4, 9376, 0.31891023, 40, SRocky))
	sol.add(mars, moonC("Deimos", 6.2, 9.6e-5, 23463.2, 1.263, 200, SRocky))

	jup := sol.add(sun, planet("Jupiter", 71492, 1.26686534e8,
		[6]float64{5.20288700, 0.04838624, 1.30439695, 34.39644051, 14.72847983, 100.47390909},
		[6]float64{-0.00011607, -0.00013253, -0.00183714, 3034.74612775, 0.21252668, 0.20469106}))
	jup.Flat = 0.06487
	jup.PoleRA, jup.PoleDec, jup.W0, jup.Wdot = 268.056595, 64.495303, 284.95, 870.5360000
	jup.Surf, jup.Albedo, jup.Desc = SJupiter, 0.5, "Gas giant, 318 Earth masses"
	jup.Atmo = &Atmos{H: 1500, BetaR: V(0.8e-5, 1.4e-5, 2.8e-5), HR: 27, BetaM: 0.4e-5, HM: 27, G: 0.6, MieCol: V(1, 0.95, 0.85), Sun: 14}
	sol.add(jup, moonC("Io", 1821.6, 5959.9, 421700, 1.769137786, 10, SIo)).Desc = "Most volcanically active body known"
	sol.add(jup, moonC("Europa", 1560.8, 3202.7, 671034, 3.551181, 100, SEuropa)).Desc = "Ice shell over a global ocean"
	sol.add(jup, moonC("Ganymede", 2634.1, 9887.8, 1070412, 7.15455296, 220, SGanymede)).Desc = "Largest moon in the Solar System"
	sol.add(jup, moonC("Callisto", 2410.3, 7179.3, 1882709, 16.6890184, 300, SCallisto)).Desc = "Heavily cratered ancient surface"

	sat := sol.add(sun, planet("Saturn", 60268, 3.7931187e7,
		[6]float64{9.53667594, 0.05386179, 2.48599187, 49.95424423, 92.59887831, 113.66242448},
		[6]float64{-0.00125060, -0.00050991, 0.00193609, 1222.49362201, -0.41897216, -0.28867794}))
	sat.Flat = 0.09796
	sat.PoleRA, sat.PoleDec, sat.W0, sat.Wdot = 40.589, 83.537, 38.90, 810.7939024
	sat.Surf, sat.Albedo, sat.Desc = SSaturn, 0.5, "Ringed gas giant"
	sat.Ring = &Ring{Inner: 66900, Outer: 140220}
	sat.Atmo = &Atmos{H: 1500, BetaR: V(0.8e-5, 1.2e-5, 2.2e-5), HR: 59, BetaM: 0.3e-5, HM: 59, G: 0.6, MieCol: V(1, 0.95, 0.8), Sun: 14}
	sol.add(sat, moonC("Enceladus", 252.1, 7.21, 237948, 1.370218, 70, SEnceladus)).Desc = "Geysers of water ice"
	sol.add(sat, moonC("Rhea", 763.8, 153.9, 527108, 4.518212, 150, SIcy))
	ti := sol.add(sat, moonC("Titan", 2574.7, 8978.1, 1221870, 15.945, 260, STitan))
	ti.Desc = "Thick nitrogen haze, methane lakes"
	ti.Atmo = &Atmos{H: 600, BetaR: V(1.2e-3, 2.4e-3, 4.5e-3), HR: 40, BetaM: 6e-3, HM: 60, G: 0.65, MieCol: V(1.0, 0.55, 0.15), Sun: 16}
	ia := sol.add(sat, moonC("Iapetus", 734.5, 120.5, 3560820, 79.3215, 30, SIapetus))
	ia.Orbit.Inc = 15
	ia.Desc = "Two-toned moon with an equatorial ridge"

	ura := sol.add(sun, planet("Uranus", 25559, 5.793939e6,
		[6]float64{19.18916464, 0.04725744, 0.77263783, 313.23810451, 170.95427630, 74.01692503},
		[6]float64{-0.00196176, -0.00004397, -0.00242939, 428.48202785, 0.40805281, 0.04240589}))
	ura.Flat = 0.02293
	ura.PoleRA, ura.PoleDec, ura.W0, ura.Wdot = 257.311, -15.175, 203.81, -501.1600928
	ura.Surf, ura.Albedo, ura.Desc = SUranus, 0.5, "Ice giant tipped on its side"
	ura.Atmo = &Atmos{H: 1000, BetaR: V(0.4e-5, 1.1e-5, 1.6e-5), HR: 28, BetaM: 0.2e-5, HM: 28, G: 0.6, MieCol: V(0.9, 1, 1), Sun: 14}
	sol.add(ura, moonC("Miranda", 235.8, 4.4, 129390, 1.413479, 20, SIcy))
	sol.add(ura, moonC("Titania", 788.9, 228.2, 435910, 8.706234, 120, SIcy))
	sol.add(ura, moonC("Oberon", 761.4, 192.4, 583520, 13.463234, 240, SIcy))

	nep := sol.add(sun, planet("Neptune", 24764, 6.836529e6,
		[6]float64{30.06992276, 0.00859048, 1.77004347, -55.12002969, 44.96476227, 131.78422574},
		[6]float64{0.00026291, 0.00005105, 0.00035372, 218.45945325, -0.32241464, -0.00508664}))
	nep.Flat = 0.01708
	nep.PoleRA, nep.PoleDec, nep.W0, nep.Wdot = 299.36, 43.46, 249.978, 541.1397757
	nep.Surf, nep.Albedo, nep.Desc = SNeptune, 0.45, "Windiest planet in the Solar System"
	nep.Atmo = &Atmos{H: 1000, BetaR: V(0.3e-5, 0.9e-5, 2.4e-5), HR: 20, BetaM: 0.2e-5, HM: 20, G: 0.6, MieCol: V(0.8, 0.9, 1), Sun: 14}
	tr := sol.add(nep, moonC("Triton", 1353.4, 1427.6, 354759, -5.876854, 50, STriton))
	tr.Orbit.Inc = 23
	tr.Desc = "Captured Kuiper belt object, retrograde orbit"

	plu := sol.add(sun, planet("Pluto", 1188.3, 869.6,
		[6]float64{39.48211675, 0.24882730, 17.14001206, 238.92903833, 224.06891629, 110.30393684},
		[6]float64{-0.00031596, 0.00005170, 0.00004818, 145.20780515, -0.04062942, -0.01183482}))
	plu.Kind = KDwarf
	plu.PoleRA, plu.PoleDec, plu.W0, plu.Wdot = 132.993, -6.163, 302.695, 56.3625225
	plu.Surf, plu.Albedo, plu.Desc = SPluto, 0.5, "Dwarf planet with a nitrogen-ice heart"
	ch := sol.add(plu, moonC("Charon", 606, 105.9, 19591, 6.3872304, 302.695+180, SCharon))
	ch.Desc = "Pluto's binary companion"

	// Stations (fictional) -------------------------------------------------
	sol.add(earth, &Body{Name: "Meridian Station", Kind: KStation, Radius: 0.6, Mesh: StationMesh(0),
		Orbit: Orbit{Kind: OCircular, A: 6378 + 420, Period: 92.68 / 1440, Inc: 51.6, Node: 40, Equatorial: true},
		Wdot:  1.0, Desc: "Orbital trade hub, 420 km above Earth"}) // Wdot: spin, deg/s
	sol.add(moon, &Body{Name: "Selene Relay", Kind: KStation, Radius: 0.4, Mesh: StationMesh(1), Wdot: 2,
		Orbit: Orbit{Kind: OCircular, A: 1737.4 + 110, Period: 0.0826, Inc: 85, Node: 10, Equatorial: true},
		Desc:  "Polar lunar orbit relay & refinery"})
	sol.add(mars, &Body{Name: "Ares Gate", Kind: KStation, Radius: 0.6, Mesh: StationMesh(2), Wdot: 1.5,
		Orbit: Orbit{Kind: OCircular, A: 3396.2 + 600, Period: 0.0905, Inc: 20, Node: 100, Equatorial: true},
		Desc:  "Gateway station in low Mars orbit"})
	sol.add(sat, &Body{Name: "Cassini Deep", Kind: KStation, Radius: 0.6, Mesh: StationMesh(2), Wdot: 1.2,
		Orbit: Orbit{Kind: OCircular, A: 160000, Period: 1.1, Inc: 0.3, Node: 0, Equatorial: true},
		Desc:  "Research outpost just outside the main rings"})

	// Cities on Earth
	for _, c := range Cities {
		sol.add(earth, &Body{Name: c.Name, Kind: KCity, Lat: c.Lat, Lon: c.Lon, Pop: c.Pop, Desc: c.Country})
	}

	u.Systems = append(u.Systems, sol)

	// ------------------------------------------------------- Nearby stars
	mk := func(name string, raH, raM, raS, decD, decM, decS, ly float64, desc string) *System {
		s := &System{Name: name, DistLY: ly, Desc: desc}
		s.Pos = radec(hms(raH, raM, raS), dms(decD, decM, decS)).Mul(ly * LY)
		u.Systems = append(u.Systems, s)
		return s
	}
	star := func(s *System, name string, rSol, mSol, temp, absMag float64, desc string) *Body {
		b := s.add(nil, &Body{Name: name, Kind: KStar, Radius: rSol * SolarR, GM: mSol * SunGM, Temp: temp, AbsMag: absMag,
			Surf: SStar, PoleRA: 10, PoleDec: 40, Wdot: 14, Desc: desc})
		if s.Star == nil {
			s.Star = b
		}
		return b
	}
	exo := func(s *System, parent *Body, name string, rEarth, mEarth, aAU, pDays, phase, inc float64, surf SurfType, seed int, desc string) *Body {
		b := s.add(parent, &Body{Name: name, Kind: KPlanet, Radius: rEarth * EarthR, GM: mEarth * 398600.4,
			Orbit: Orbit{Kind: OCircular, A: aAU * AU, Period: pDays, Phase: phase, Inc: inc}, Surf: surf, Seed: seed, Albedo: 0.3, Desc: desc})
		b.PoleRA, b.PoleDec = 270, 60
		b.Wdot = 360 / 1.3
		return b
	}

	ac := mk("Alpha Centauri", 14, 39, 36.49, -60, 50, 2.4, 4.344, "Closest Sun-like binary")
	acA := star(ac, "Alpha Centauri A", 1.2234, 1.0788, 5790, 4.38, "G2V, Rigil Kentaurus")
	acB := star(ac, "Alpha Centauri B", 0.8632, 0.9092, 5260, 5.71, "K1V, Toliman")
	acB.Parent = acA
	acB.Orbit = Orbit{Kind: OCircular, A: 23.4 * AU, Period: 79.91 * 365.25, Phase: 130, Inc: 79}
	exo(ac, acA, "Alpha Centauri Ab", 1.0, 1.0, 1.25, 500, 40, 2, SOcean, 11, "Hypothetical habitable-zone world")

	px := mk("Proxima Centauri", 14, 29, 42.95, -62, 40, 46.1, 4.2465, "Nearest star to the Sun")
	pxs := star(px, "Proxima Centauri", 0.1542, 0.1221, 3042, 15.53, "M5.5Ve red dwarf flare star")
	pb := exo(px, pxs, "Proxima b", 1.07, 1.07, 0.04857, 11.1868, 0, 0, SEyeball, 3, "Tidally locked rocky planet in the habitable zone")
	pb.Wdot = 360 / 11.1868
	pb.Atmo = &Atmos{H: 90, BetaR: V(5.0e-3, 9.0e-3, 18e-3), HR: 9, BetaM: 12e-3, HM: 1.5, G: 0.75, MieCol: V(1, 0.9, 0.8), Sun: 22}
	exo(px, pxs, "Proxima d", 0.81, 0.26, 0.02885, 5.122, 140, 0, SLava, 5, "Hot sub-Earth")

	bs := mk("Barnard's Star", 17, 57, 48.50, 4, 41, 36.2, 5.963, "Fastest moving star in our sky")
	bss := star(bs, "Barnard's Star", 0.187, 0.162, 3134, 13.21, "M4V red dwarf")
	exo(bs, bss, "Barnard b", 0.75, 0.37, 0.0229, 3.154, 60, 0, SLava, 7, "Hot rocky planet")

	w := mk("Wolf 359", 10, 56, 28.9, 7, 0, 53, 7.86, "Dim flare star")
	star(w, "Wolf 359", 0.144, 0.11, 2800, 16.55, "M6V red dwarf")

	la := mk("Lalande 21185", 11, 3, 20.2, 35, 58, 11.6, 8.31, "Bright red dwarf in Ursa Major")
	las := star(la, "Lalande 21185", 0.392, 0.39, 3547, 10.44, "M2V red dwarf")
	exo(la, las, "Lalande 21185 b", 1.7, 2.7, 0.0789, 9.8693, 200, 0, SRocky, 9, "Super-Earth")

	si := mk("Sirius", 6, 45, 8.92, -16, 42, 58.0, 8.60, "Brightest star in Earth's night sky")
	siA := star(si, "Sirius A", 1.711, 2.063, 9940, 1.42, "A1V main-sequence star")
	siB := star(si, "Sirius B", 0.0084, 1.018, 25000, 11.18, "White dwarf")
	siB.Parent = siA
	siB.Orbit = Orbit{Kind: OCircular, A: 19.8 * AU, Period: 50.13 * 365.25, Phase: 70, Inc: 136}

	ee := mk("Epsilon Eridani", 3, 32, 55.84, -9, 27, 29.7, 10.47, "Young star with debris disks")
	ees := star(ee, "Epsilon Eridani", 0.735, 0.82, 5084, 6.19, "K2V")
	aeg := exo(ee, ees, "AEgir", 11.0, 210, 3.53, 2690, 30, 3, SGasGiant, 21, "Jupiter-like gas giant (Epsilon Eridani b)")
	aeg.Tint = RGB(0.75, 0.62, 0.45)

	pr := mk("Procyon", 7, 39, 18.12, 5, 13, 30.0, 11.46, "Binary in Canis Minor")
	prA := star(pr, "Procyon A", 2.048, 1.478, 6530, 2.66, "F5IV-V subgiant")
	prB := star(pr, "Procyon B", 0.01234, 0.592, 7740, 13.0, "White dwarf")
	prB.Parent = prA
	prB.Orbit = Orbit{Kind: OCircular, A: 15 * AU, Period: 40.84 * 365.25, Phase: 10, Inc: 31}

	cy := mk("61 Cygni", 21, 6, 53.94, 38, 44, 57.9, 11.40, "First star to have its distance measured")
	star(cy, "61 Cygni A", 0.665, 0.70, 4526, 7.49, "K5V orange dwarf")

	tc := mk("Tau Ceti", 1, 44, 4.08, -15, 56, 14.9, 11.91, "Sun-like star with candidate planets")
	tcs := star(tc, "Tau Ceti", 0.793, 0.783, 5344, 5.69, "G8V")
	exo(tc, tcs, "Tau Ceti e", 1.8, 3.9, 0.538, 162.9, 0, 5, SRocky, 13, "Candidate super-Earth")
	exo(tc, tcs, "Tau Ceti f", 1.8, 3.9, 1.334, 636.1, 220, 5, SIcy, 14, "Candidate cold super-Earth")

	ve := mk("Vega", 18, 36, 56.34, 38, 47, 1.3, 25.04, "Rapidly rotating A-type star")
	star(ve, "Vega", 2.36, 2.135, 9602, 0.58, "A0V, former pole star")

	tp := mk("TRAPPIST-1", 23, 6, 29.28, -5, 2, 28.6, 40.66, "Seven Earth-sized planets")
	tps := star(tp, "TRAPPIST-1", 0.1192, 0.0898, 2566, 18.4, "M8V ultra-cool dwarf")
	tdata := []struct {
		n       string
		r, m, a float64
		p       float64
		s       SurfType
		d       string
	}{
		{"TRAPPIST-1b", 1.116, 1.374, 0.01154, 1.5109, SLava, "Scorched inner world"},
		{"TRAPPIST-1c", 1.097, 1.308, 0.01580, 2.4218, SVenus, "Venus-like"},
		{"TRAPPIST-1d", 0.788, 0.388, 0.02227, 4.0496, SOcean, "Possibly water-rich"},
		{"TRAPPIST-1e", 0.920, 0.692, 0.02925, 6.0996, SEyeball, "Best habitable candidate"},
		{"TRAPPIST-1f", 1.045, 1.039, 0.03849, 9.2067, SOcean, "Cold ocean world candidate"},
		{"TRAPPIST-1g", 1.129, 1.321, 0.04683, 12.3529, SIcy, "Frozen world"},
		{"TRAPPIST-1h", 0.755, 0.326, 0.06189, 18.7672, SIcy, "Outermost, icy"},
	}
	for i, d := range tdata {
		b := exo(tp, tps, d.n, d.r, d.m, d.a, d.p, float64(i)*77, 0.2, d.s, 30+i, d.d)
		b.Wdot = 360 / d.p
		if d.s == SVenus {
			b.Atmo = &Atmos{H: 120, BetaR: V(6e-3, 5e-3, 2.5e-3), HR: 15, BetaM: 4e-3, HM: 8, G: 0.7, MieCol: V(1, 0.85, 0.55), Sun: 16}
		}
		if d.s == SOcean || d.s == SEyeball {
			b.Atmo = &Atmos{H: 90, BetaR: V(5.0e-3, 9.0e-3, 18e-3), HR: 9, BetaM: 10e-3, HM: 1.5, G: 0.75, MieCol: V(1, 0.9, 0.8), Sun: 22, Clouds: true}
		}
	}

	be := mk("Betelgeuse", 5, 55, 10.31, 7, 24, 25.4, 548, "Red supergiant in Orion")
	star(be, "Betelgeuse", 764, 16.5, 3600, -5.85, "M1-2 Ia-ab red supergiant")

	// derived data
	for _, s := range u.Systems {
		for _, b := range s.Bodies {
			u.Bodies = append(u.Bodies, b)
			if b.GM > 0 && b.Radius > 0 {
				b.Gravity = b.GM / (b.Radius * b.Radius) * 1000 / 9.80665
			}
		}
	}
	u.Update(0)
	for _, s := range u.Systems {
		for _, b := range s.Bodies {
			switch {
			case b.Kind == KStar && b.Parent == nil:
				b.SOI = math.Inf(1)
			case b.Kind == KStation || b.Kind == KCity:
				b.SOI = 0
			case b.Parent != nil && b.GM > 0:
				a := b.Pos.Sub(b.Parent.Pos).Len()
				b.SOI = a * math.Pow(b.GM/b.Parent.GM, 0.4)
				if b.SOI < b.Radius*3 {
					b.SOI = b.Radius * 3
				}
			}
		}
	}
	u.buildCatalog()
	u.buildBackground()
	return u
}

// ---------------------------------------------------------------------------
// Star catalogue: bright naked-eye stars (not navigable). RA hours, Dec deg,
// distance ly, apparent V magnitude (from Earth), temperature.

type catEntry struct {
	n           string
	ra, dec, ly float64
	v, temp     float64
}

var brightStars = []catEntry{
	{"Canopus", 6.399, -52.696, 310, -0.74, 7350},
	{"Arcturus", 14.261, 19.182, 36.7, -0.05, 4290},
	{"Capella", 5.278, 45.998, 42.9, 0.08, 4970},
	{"Rigel", 5.242, -8.202, 860, 0.13, 12100},
	{"Achernar", 1.629, -57.237, 139, 0.46, 15000},
	{"Hadar", 14.064, -60.373, 390, 0.61, 25000},
	{"Altair", 19.846, 8.868, 16.7, 0.76, 7700},
	{"Acrux", 12.443, -63.099, 320, 0.76, 28000},
	{"Aldebaran", 4.599, 16.509, 65, 0.86, 3900},
	{"Antares", 16.490, -26.432, 550, 0.96, 3400},
	{"Spica", 13.420, -11.161, 250, 0.97, 22400},
	{"Pollux", 7.755, 28.026, 34, 1.14, 4590},
	{"Fomalhaut", 22.961, -29.622, 25, 1.16, 8590},
	{"Deneb", 20.690, 45.280, 2600, 1.25, 8500},
	{"Mimosa", 12.795, -59.689, 280, 1.25, 27000},
	{"Regulus", 10.140, 11.967, 79, 1.35, 12460},
	{"Adhara", 6.977, -28.972, 430, 1.50, 22200},
	{"Castor", 7.577, 31.888, 51, 1.58, 10300},
	{"Shaula", 17.560, -37.104, 570, 1.62, 25000},
	{"Gacrux", 12.519, -57.113, 88, 1.64, 3600},
	{"Bellatrix", 5.419, 6.350, 250, 1.64, 22000},
	{"Elnath", 5.438, 28.608, 134, 1.65, 13600},
	{"Miaplacidus", 9.220, -69.717, 113, 1.67, 9000},
	{"Alnilam", 5.604, -1.202, 2000, 1.69, 27500},
	{"Alnair", 22.137, -46.961, 101, 1.74, 13900},
	{"Alnitak", 5.679, -1.943, 1260, 1.77, 29000},
	{"Alioth", 12.900, 55.960, 83, 1.77, 9020},
	{"Dubhe", 11.062, 61.751, 123, 1.79, 4660},
	{"Mirfak", 3.405, 49.861, 510, 1.79, 6350},
	{"Wezen", 7.140, -26.393, 1600, 1.83, 6000},
	{"Sargas", 17.622, -42.998, 300, 1.86, 7300},
	{"Kaus Australis", 18.403, -34.385, 143, 1.85, 9960},
	{"Alkaid", 13.792, 49.313, 104, 1.86, 15500},
	{"Menkalinan", 5.992, 44.947, 81, 1.90, 9350},
	{"Polaris", 2.530, 89.264, 433, 1.98, 6015},
	{"Mirzam", 6.378, -17.956, 500, 1.98, 25000},
	{"Alphard", 9.460, -8.659, 177, 1.98, 4120},
	{"Hamal", 2.120, 23.462, 66, 2.00, 4480},
	{"Algieba", 10.333, 19.842, 130, 2.08, 4470},
	{"Nunki", 18.921, -26.297, 228, 2.05, 18900},
	{"Saiph", 5.796, -9.670, 650, 2.07, 26000},
	{"Algol", 3.136, 40.956, 90, 2.12, 13000},
	{"Denebola", 11.818, 14.572, 36, 2.13, 8500},
	{"Mintaka", 5.533, -0.299, 1200, 2.23, 29500},
	{"Mizar", 13.399, 54.925, 83, 2.23, 9000},
	{"Sadr", 20.370, 40.257, 1800, 2.23, 5790},
	{"Schedar", 0.675, 56.537, 228, 2.24, 4660},
	{"Caph", 0.153, 59.150, 54.7, 2.28, 7080},
	{"Dschubba", 16.006, -22.622, 490, 2.29, 28000},
	{"Merak", 11.031, 56.382, 79.7, 2.37, 9380},
	{"Phecda", 11.897, 53.695, 83, 2.44, 9350},
	{"Navi", 0.945, 60.717, 550, 2.47, 25000},
	{"Aljanah", 20.770, 33.970, 72, 2.48, 4710},
	{"Acrab", 16.090, -19.806, 400, 2.62, 28000},
	{"Ruchbah", 1.430, 60.235, 99, 2.68, 8400},
	{"Imai", 12.252, -58.749, 345, 2.79, 22000},
	{"Fawaris", 19.750, 45.131, 165, 2.87, 9800},
	{"Albireo", 19.512, 27.960, 430, 3.05, 4400},
	{"Megrez", 12.257, 57.033, 58, 3.31, 9480},
	{"Segin", 1.907, 63.670, 410, 3.37, 15000},
	{"Meissa", 5.585, 9.934, 1100, 3.33, 35000},
	{"Alcyone", 3.791, 24.105, 440, 2.87, 13000},
	{"Atlas", 3.819, 24.053, 440, 3.62, 12000},
	{"Electra", 3.748, 24.113, 440, 3.70, 13000},
	{"Maia", 3.763, 24.368, 440, 3.87, 12600},
	{"Merope", 3.772, 23.948, 440, 4.18, 14000},
	{"Taygeta", 3.754, 24.467, 440, 4.30, 12700},
}

func (u *Universe) buildCatalog() {
	for _, e := range brightStars {
		dpc := e.ly / 3.26156
		abs := e.v - 5*math.Log10(dpc) + 5
		u.Cat = append(u.Cat, CatStar{Name: e.n, Dir: radec(e.ra*15, e.dec), Dist: e.ly * LY, AbsMag: abs, Col: Blackbody(e.temp)})
	}
}

// Galactic frame helpers
var (
	galPole   = radec(192.85948, 27.12825)
	galCentre = radec(266.405, -28.936)
)

func (u *Universe) buildBackground() {
	s := uint32(987654321)
	rnd := func() float64 {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		return float64(s) / 4294967296.0
	}
	gx := galCentre
	gy := galPole.Cross(gx).Norm()
	for len(u.Bg) < 9000 {
		// random direction, concentrated toward the galactic plane
		z := rnd()*2 - 1
		phi := rnd() * 2 * math.Pi
		r := math.Sqrt(1 - z*z)
		d := Vec3{r * math.Cos(phi), r * math.Sin(phi), z}
		b := d.Dot(galPole)
		l := math.Atan2(d.Dot(gy), d.Dot(gx))
		p := 0.25 + 0.75*math.Exp(-b*b/0.03)*(0.6+0.4*math.Cos(l*0.5)*math.Cos(l*0.5))
		if rnd() > p {
			continue
		}
		mag := 3.0 + 4.6*math.Pow(rnd(), 0.35)
		t := 3000 + 9000*math.Pow(rnd(), 2)
		if rnd() < 0.1 {
			t = 12000 + 15000*rnd()
		}
		u.Bg = append(u.Bg, BgStar{Dir: d, Mag: mag, Col: Blackbody(t)})
	}
}
