package main

import "math"

// Large hulls (all original designs) and the deck layouts of every ship.

func init() {
	ShipSpecs = append(ShipSpecs,
		&ShipSpec{Name: "Marlin C4", Class: "Corvette", Maker: "Tessaly Yards",
			Desc:     "Fast patrol corvette. Bridge, CIC, crew of twelve.",
			MakeMesh: MarlinMesh, Length: 112, Mass: 6500,
			AccFwd: 18, AccBack: 10, AccStrafe: 8, AccUp: 9, SCM: 170, NAV: 950, Boost: 1.25,
			Pitch: 14, Yaw: 12, Roll: 20, QSpeed: 0.18, QSpool: 9, JumpRange: 60},
		&ShipSpec{Name: "Bastion", Class: "Frigate", Maker: "Brann-Mercer Industries",
			Desc:     "Armoured escort frigate with a two-craft hangar.",
			MakeMesh: BastionMesh, Length: 262, Mass: 48000,
			AccFwd: 9, AccBack: 6, AccStrafe: 4, AccUp: 5, SCM: 120, NAV: 800, Boost: 1.2,
			Pitch: 7, Yaw: 6, Roll: 10, QSpeed: 0.15, QSpool: 14, JumpRange: 120},
		&ShipSpec{Name: "Leviathan", Class: "Carrier", Maker: "Corvane Systems",
			Desc:     "Six hundred metres of flight deck. Carries its own fighters.",
			MakeMesh: LeviathanMesh, Length: 600, Mass: 310000,
			AccFwd: 5, AccBack: 3, AccStrafe: 2, AccUp: 2.5, SCM: 90, NAV: 600, Boost: 1.15,
			Pitch: 3, Yaw: 2.5, Roll: 4, QSpeed: 0.12, QSpool: 20, JumpRange: 400},
	)
	sysSpecs["Marlin C4"] = SysSpec{ReactorMW: 900, BattMWh: 120, BattMW: 600, H2Cap: 1.5e6, Isp: 15000, Scale: 18, Mains: 3}
	sysSpecs["Bastion"] = SysSpec{ReactorMW: 4000, BattMWh: 600, BattMW: 2500, H2Cap: 9e6, Isp: 14000, Scale: 80, Mains: 4}
	sysSpecs["Leviathan"] = SysSpec{ReactorMW: 16000, BattMWh: 2500, BattMW: 9000, H2Cap: 6e7, Isp: 13000, Scale: 320, Mains: 6}

	byName := map[string]*ShipSpec{}
	for _, s := range ShipSpecs {
		byName[s.Name] = s
	}
	k := byName["Kestrel F7"]
	byName["Kestrel F7"].Layout = &ShipLayout{W: 2.2, H: 2.25, Floor: -0.75, Y0: 7.6, AirSec: 1,
		Secs: []Section{{SecCockpit, 4.4, 2.0, 0}, {SecCabin, 4.6, 2.6, 0}, {SecEngine, 3.0, 2.2, 2.1}}}
	byName["Wayfarer X3"].Layout = &ShipLayout{W: 6, H: 2.7, Floor: -1.3, Y0: 17, AirSec: 1, Accent: RGB(0.08, 0.45, 0.5),
		Secs: []Section{{SecBridge, 5, 5, 0}, {SecMess, 6, 0, 0}, {SecLab, 5, 0, 0}, {SecQuarters, 6.6, 0, 0}, {SecEngine, 7, 0, 3}}}
	byName["Atlas Hauler"].Layout = &ShipLayout{W: 8, H: 2.8, Floor: -1.5, Y0: 43, AirSec: 1, Accent: RGB(0.6, 0.4, 0.05),
		Secs: []Section{{SecBridge, 6, 0, 0}, {SecMess, 6, 0, 0}, {SecQuarters, 4.4, 7, 0}, {SecCorridor, 55, 2.4, 2.4}, {SecEngine, 7, 12, 3.4}}}
	byName["Marlin C4"].Layout = &ShipLayout{W: 10, H: 3, Floor: -2, Y0: 50, AirSec: 4, Accent: RGB(0.55, 0.08, 0.08),
		Secs: []Section{{SecBridge, 9, 0, 0}, {SecCIC, 9, 0, 0}, {SecCorridor, 5, 3, 0}, {SecQuarters, 13.2, 0, 0}, {SecMess, 10, 0, 0},
			{SecMed, 8, 0, 0}, {SecArmory, 6, 0, 0}, {SecCargo, 14, 0, 0}, {SecEngine, 12, 12, 5}}}
	byName["Bastion"].Layout = &ShipLayout{W: 14, H: 3.2, Floor: -3, Y0: 120, AirSec: 4, Accent: RGB(0.1, 0.4, 0.2), Hangar: []*ShipSpec{k, k},
		Secs: []Section{{SecBridge, 12, 0, 0}, {SecCIC, 12, 0, 0}, {SecCorridor, 10, 3.5, 0}, {SecQuarters, 17.6, 0, 0}, {SecMess, 14, 0, 0},
			{SecMed, 10.4, 0, 0}, {SecCorridor, 8, 3.5, 0}, {SecHangar, 48, 30, 12}, {SecCargo, 24, 0, 0}, {SecEngine, 22, 20, 8}}}
	w := byName["Wayfarer X3"]
	byName["Leviathan"].Layout = &ShipLayout{W: 20, H: 3.4, Floor: -4, Y0: 270, AirSec: 4, Accent: RGB(0.08, 0.25, 0.6), Hangar: []*ShipSpec{k, w, k, k, w, k},
		Secs: []Section{{SecBridge, 16, 0, 0}, {SecCIC, 14, 0, 0}, {SecCorridor, 20, 4, 0}, {SecQuarters, 24.2, 0, 0}, {SecMess, 18, 0, 0},
			{SecMed, 13, 0, 0}, {SecCorridor, 26, 4, 0}, {SecHangar, 150, 60, 22}, {SecCargo, 40, 0, 0}, {SecEngine, 36, 30, 10}}}
}

// MarlinMesh: a sleek 112 m corvette.
func MarlinMesh() *Mesh {
	m := &Mesh{EngineR: 3.2, EngCol: RGB(0.5, 0.75, 1.0)}
	hull := RGB(0.42, 0.44, 0.47)
	dark := RGB(0.14, 0.15, 0.16)
	red := RGB(0.5, 0.06, 0.05)
	m.loft([]Sec{
		{56, 0, -1, 1, 0.8},
		{46, 0, -0.5, 5, 3.5},
		{30, 0, 0, 8, 5},
		{0, 0, 0, 9, 5.5},
		{-30, 0, 0, 8.5, 5.5},
		{-48, 0, 0, 7, 4.5},
	}, 14, hull, 0, false)
	// bridge canopy
	m.loft([]Sec{{52, 0, 1.6, 0.4, 0.3}, {48, 0, 3.6, 3.6, 1.2}, {41, 0, 4.4, 4.6, 1.4}, {38, 0, 4.2, 3.6, 1.0}}, 10, glassCol, 0, true)
	// dorsal superstructure
	m.loft([]Sec{{36, 0, 5, 2, 1}, {30, 0, 6, 4, 1.8}, {0, 0, 6, 4, 1.8}, {-10, 0, 5.2, 2.5, 1}}, 8, hull, 0, false)
	m.box(V(0, 18, 8.6), V(0.2, 0.2, 2.4), dark) // mast
	m.box(V(0, 18, 11), V(2.2, 0.3, 0.2), dark)
	for _, s := range []float64{-1, 1} {
		// sponsons with turrets
		m.loft([]Sec{{20, s * 9, -1, 0.5, 0.5}, {14, s * 10.5, -1, 2.6, 2.2}, {-26, s * 10.5, -1, 2.6, 2.2}, {-32, s * 10, -1, 1.6, 1.6}}, 10, hull, 0, false)
		m.box(V(s*11, 5, 1.6), V(1.3, 1.3, 0.6), dark)
		m.box(V(s*11, 7.5, 1.8), V(0.15, 2.4, 0.15), dark)
		m.box(V(s*11, -15, 1.6), V(1.3, 1.3, 0.6), dark)
		m.box(V(s*11, -12.5, 1.8), V(0.15, 2.4, 0.15), dark)
		// red hull stripe
		m.box(V(s*8.6, 24, 1.5), V(0.3, 10, 0.4), red)
		// window rows
		for k := 0; k < 12; k++ {
			m.tri(V(s*9.05, 26-float64(k)*5, 1.4), V(s*9.05, 24-float64(k)*5, 1.4), V(s*9.05, 24-float64(k)*5, 2.0), RGB(1, 0.85, 0.55), 0.7, false)
			m.tri(V(s*9.05, 26-float64(k)*5, 1.4), V(s*9.05, 24-float64(k)*5, 2.0), V(s*9.05, 26-float64(k)*5, 2.0), RGB(1, 0.85, 0.55), 0.7, false)
		}
		m.Lights = append(m.Lights, NavLight{V(s*13, -20, -1), RGB(map[bool]float64{true: 0, false: 1}[s > 0], map[bool]float64{true: 1, false: 0}[s > 0], 0), 1.5, 0})
		m.loft([]Sec{{-44, s * 5, 0, 2.6, 2.6}, {-52, s * 5, 0, 3.2, 3.2}, {-53, s * 5, 0, 2.8, 2.8}}, 12, dark, 2.5, false)
		m.Engines = append(m.Engines, V(s*5, -53.4, 0))
	}
	m.loft([]Sec{{-44, 0, 2.5, 2.4, 2.4}, {-52, 0, 2.5, 3, 3}, {-53, 0, 2.5, 2.6, 2.6}}, 12, dark, 2.5, false)
	m.Engines = append(m.Engines, V(0, -53.4, 2.5))
	m.Lights = append(m.Lights, NavLight{V(0, 18, 11.2), RGB(1, 0.2, 0.1), 1.8, 0.2}, NavLight{V(0, 56, -1), RGB(1, 1, 1), 1.0, 0})
	return m.finish()
}

// BastionMesh: a blocky armoured frigate with a hangar on the starboard side.
func BastionMesh() *Mesh {
	m := &Mesh{EngineR: 6, EngCol: RGB(0.55, 0.8, 1.0)}
	hull := RGB(0.36, 0.38, 0.36)
	armour := RGB(0.27, 0.3, 0.27)
	dark := RGB(0.1, 0.11, 0.11)
	m.loft([]Sec{{131, 0, -2, 3, 2}, {118, 0, -1, 10, 6}, {100, 0, 0, 13, 8}, {-110, 0, 0, 16, 9}, {-124, 0, 0, 13, 8}}, 8, hull, 0, false)
	// armour plates down the flanks
	for k := 0; k < 9; k++ {
		y := 90 - float64(k)*22
		for _, s := range []float64{-1, 1} {
			m.box(V(s*15.4, y, 0), V(0.8, 10, 6.5), armour)
		}
	}
	// hangar bay block on the starboard side with its glowing mouth
	m.box(V(14, -19, 0), V(6, 26, 7), hull)
	m.box(V(20.05, -19, -0.5), V(0.1, 17, 4.5), RGB(0.12, 0.35, 0.6))
	n := len(m.Tris)
	for i := n - 12; i < n; i++ {
		m.Tris[i].Emit = 0.6
	}
	// bridge tower
	m.box(V(0, 60, 11), V(5, 9, 4), hull)
	m.box(V(0, 66, 15.5), V(4, 4, 1.2), hull)
	m.box(V(0, 70.1, 15.6), V(3.6, 0.1, 0.8), glassCol)
	m.box(V(0, 54, 19), V(0.3, 0.3, 4), dark)
	// turrets
	for _, y := range []float64{100, 30, -60} {
		m.box(V(0, y, 9.5), V(3, 3, 1.5), dark)
		m.box(V(-0.8, y+6, 10), V(0.3, 4, 0.3), dark)
		m.box(V(0.8, y+6, 10), V(0.3, 4, 0.3), dark)
	}
	// window strips
	for _, s := range []float64{-1, 1} {
		for k := 0; k < 20; k++ {
			y := 100 - float64(k)*4
			m.tri(V(s*16.3, y, 3), V(s*16.3, y-2.5, 3), V(s*16.3, y-2.5, 3.6), RGB(1, 0.85, 0.55), 0.7, false)
			m.tri(V(s*16.3, y, 3), V(s*16.3, y-2.5, 3.6), V(s*16.3, y, 3.6), RGB(1, 0.85, 0.55), 0.7, false)
		}
		m.Lights = append(m.Lights, NavLight{V(s*17, -100, 0), RGB(map[bool]float64{true: 0, false: 1}[s > 0], map[bool]float64{true: 1, false: 0}[s > 0], 0), 1.8, 0})
	}
	for _, x := range []float64{-7, 7} {
		for _, z := range []float64{-4, 4} {
			m.loft([]Sec{{-118, x, z, 4.5, 4.5}, {-128, x, z, 5.6, 5.6}, {-129, x, z, 5, 5}}, 12, dark, 2.5, false)
			m.Engines = append(m.Engines, V(x, -129.4, z))
		}
	}
	m.Lights = append(m.Lights, NavLight{V(0, 54, 23), RGB(1, 0.2, 0.1), 2.0, 0.3})
	return m.finish()
}

// LeviathanMesh: a 600 m carrier with a long flight deck and an island.
func LeviathanMesh() *Mesh {
	m := &Mesh{EngineR: 12, EngCol: RGB(0.6, 0.78, 1.0)}
	hull := RGB(0.5, 0.51, 0.53)
	deck := RGB(0.2, 0.21, 0.22)
	dark := RGB(0.1, 0.1, 0.11)
	blue := RGB(0.08, 0.25, 0.6)
	m.loft([]Sec{{300, 0, -6, 6, 4}, {270, 0, -4, 24, 14}, {200, 0, 0, 34, 20}, {-200, 0, 0, 38, 22}, {-280, 0, 0, 32, 20}}, 8, hull, 0, false)
	// flight deck on top
	m.box(V(0, 0, 22.5), V(30, 250, 1.2), deck)
	for k := 0; k < 25; k++ {
		y := 240 - float64(k)*20
		m.box(V(0, y, 23.8), V(0.4, 4, 0.05), RGB(0.7, 0.6, 0.1))
	}
	// island superstructure on the port side
	m.box(V(-26, 40, 34), V(5, 30, 11), hull)
	m.box(V(-26, 52, 47), V(4, 14, 3), hull)
	m.box(V(-26, 66.1, 47.5), V(3.6, 0.1, 1.6), glassCol)
	m.box(V(-26, 44, 56), V(0.4, 0.4, 7), dark)
	m.box(V(-26, 44, 62), V(5, 0.4, 0.3), dark)
	// hangar mouth on the starboard side
	m.box(V(36, 15, 0), V(2.2, 77, 12), hull)
	m.box(V(38.25, 15, 0), V(0.05, 52, 8.5), RGB(0.1, 0.35, 0.65))
	n := len(m.Tris)
	for i := n - 12; i < n; i++ {
		m.Tris[i].Emit = 0.7
	}
	// blue stripe and window rows
	for _, s := range []float64{-1, 1} {
		m.box(V(s*37.5, 150, 8), V(0.4, 90, 1), blue)
		for k := 0; k < 30; k++ {
			y := 260 - float64(k)*8
			if s > 0 && y < 95 && y > -65 {
				continue
			}
			m.tri(V(s*37.8, y, 12), V(s*37.8, y-5, 12), V(s*37.8, y-5, 13), RGB(1, 0.85, 0.55), 0.7, false)
			m.tri(V(s*37.8, y, 12), V(s*37.8, y-5, 13), V(s*37.8, y, 13), RGB(1, 0.85, 0.55), 0.7, false)
		}
		m.Lights = append(m.Lights, NavLight{V(s*40, -250, 0), RGB(map[bool]float64{true: 0, false: 1}[s > 0], map[bool]float64{true: 1, false: 0}[s > 0], 0), 2.0, 0})
	}
	for _, x := range []float64{-20, 0, 20} {
		for _, z := range []float64{-8, 8} {
			m.loft([]Sec{{-275, x, z, 7, 7}, {-292, x, z, 9, 9}, {-294, x, z, 8, 8}}, 12, dark, 2.5, false)
			m.Engines = append(m.Engines, V(x, -294.5, z))
		}
	}
	m.Lights = append(m.Lights, NavLight{V(-26, 44, 63), RGB(1, 0.2, 0.1), 2.2, 0.3}, NavLight{V(0, 300, -6), RGB(1, 1, 1), 1.0, 0})
	_ = math.Pi
	return m.finish()
}
