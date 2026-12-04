package main

import (
	"fmt"
	"math"
	"sort"
)

// ---------------------------------------------------------------------------
// Ship decks: a run of sections from bow to stern.

type SecKind int

const (
	SecCockpit SecKind = iota
	SecBridge
	SecCIC
	SecCabin // small ships: bunk, galley, lockers
	SecQuarters
	SecMess
	SecLab
	SecMed
	SecArmory
	SecCargo
	SecEngine
	SecHangar
	SecCorridor
)

var secNames = map[SecKind]string{SecCockpit: "Cockpit", SecBridge: "Bridge", SecCIC: "Combat Information Centre",
	SecCabin: "Cabin", SecQuarters: "Crew Quarters", SecMess: "Mess & Lounge", SecLab: "Science Lab", SecMed: "Medbay",
	SecArmory: "Armory", SecCargo: "Cargo Hold", SecEngine: "Engineering", SecHangar: "Hangar Deck", SecCorridor: "Corridor"}

type Section struct {
	Kind SecKind
	Len  float64
	W, H float64 // 0: ship default
}

type ShipLayout struct {
	W, H   float64
	Floor  float64
	Y0     float64 // bow end of the first section
	Secs   []Section
	AirSec int
	Accent Col
	Hangar []*ShipSpec // craft parked in the hangar
}

// BuildShipInterior lays out a ship's decks.
type placed struct {
	lo, hi Vec3
	s      Section
}

func BuildShipInterior(spec *ShipSpec) *Interior {
	L := spec.Layout
	b := newIB(spec.Name)
	in := b.in
	in.Amb = RGB(0.035, 0.04, 0.05)
	fl := L.Floor
	y := L.Y0
	var rooms []placed
	for _, s := range L.Secs {
		w, h := s.W, s.H
		if w == 0 {
			w = L.W
		}
		if h == 0 {
			h = L.H
		}
		hi := V(w/2, y, fl+h)
		lo := V(-w/2, y-s.Len, fl)
		rooms = append(rooms, placed{lo, hi, s})
		y -= s.Len + wallT
	}
	accent := L.Accent
	if accent.Lum() == 0 {
		accent = RGB(0.08, 0.3, 0.55)
	}
	for i, rm := range rooms {
		lo, hi, s := rm.lo, rm.hi, rm.s
		st := stShip
		switch s.Kind {
		case SecBridge, SecCIC, SecCockpit:
			st = stBridge
		case SecQuarters, SecCabin, SecMess:
			st = stQuarters
		case SecMed, SecLab:
			st = stMed
		case SecEngine, SecCargo, SecArmory:
			st = stIndustrial
		case SecHangar:
			st = stHangar
		}
		if s.Kind != SecEngine && s.Kind != SecCargo && s.Kind != SecHangar {
			st.Accent = accent
		}
		var ops []Opening
		skip := 1<<2 | 1<<3
		// windows along the sides of living spaces
		if s.Kind == SecMess || s.Kind == SecBridge || s.Kind == SecLab || s.Kind == SecCorridor || s.Kind == SecQuarters {
			n := int(s.Len / 3.2)
			for k := 0; k < n; k++ {
				c := lo.Y + (float64(k)+0.5)*s.Len/float64(n)
				for _, wl := range []int{0, 1} {
					if i == L.AirSec && wl == 0 && math.Abs(c-(lo.Y+hi.Y)/2) < 2.2 {
						continue
					}
					if hi.Z-lo.Z > 2.3 {
						ops = append(ops, Opening{Wall: wl, C: c, W: 1.3, H: math.Min(1.1, hi.Z-lo.Z-1.4), Sill: 1.0, Kind: OpGlass})
					}
				}
			}
		}
		if i == L.AirSec {
			ops = append(ops, Opening{Wall: 0, C: (lo.Y + hi.Y) / 2, W: 1.4, H: 2.2, Kind: OpDoor, Name: "Airlock inner door"})
		}
		if i == 0 {
			// bow: windows forward
			if s.Kind == SecCockpit || s.Kind == SecBridge {
				ops = append(ops, Opening{Wall: 3, C: 0, W: hi.X - lo.X - 0.6, H: hi.Z - lo.Z - 0.9, Sill: 0.55, Kind: OpGlass})
			}
			skip &^= 1 << 3
		}
		if i == len(rooms)-1 {
			skip &^= 1 << 2
		}
		if s.Kind == SecCockpit {
			skip |= 1 << 5 // glass canopy instead of a ceiling
		}
		if s.Kind == SecHangar {
			// hangar mouth on the starboard side, held by a force field
			ops = append(ops, Opening{Wall: 1, C: (lo.Y + hi.Y) / 2, W: s.Len * 0.7, H: (hi.Z - lo.Z) * 0.75, Kind: OpHole})
		}
		b.room(secNames[s.Kind], lo, hi, st, skip, ops...)
		b.furnish(s, lo, hi, L, i == 0, i == L.AirSec)
		// bulkhead to the next section
		if i+1 < len(rooms) {
			nx := rooms[i+1]
			wl := math.Max(hi.X, nx.hi.X)
			hz := math.Max(hi.Z, nx.hi.Z)
			wlo := V(-wl, lo.Y, fl)
			whi := V(wl, hi.Y, hz)
			b.wall(2, wlo, whi, st, []Opening{{Wall: 2, C: 0, W: bulkDoorW(hi.X-lo.X, nx.hi.X-nx.lo.X), H: 2.25, Kind: OpDoor, Name: secNames[nx.s.Kind]}})
			sc := RGB(0.6, 0.85, 1.0)
			b.sign(V(0, lo.Y, fl+2.62), V(0, 1, 0), secNames[nx.s.Kind], 0.16, sc)
			b.sign(V(0, lo.Y-wallT, fl+2.62), V(0, -1, 0), secNames[s.Kind], 0.16, sc)
			// fill the step where a narrow section meets a wider one
			if nx.hi.Z < hz {
				b.add(V(-wl-wallT, nx.hi.Y, nx.hi.Z), V(wl+wallT, lo.Y, hz), st.Wall, st.WallCol)
			}
		}
	}
	// airlock chamber off the port side
	ar := rooms[L.AirSec]
	yc := (ar.lo.Y + ar.hi.Y) / 2
	clo := V(ar.lo.X-wallT-2.0, yc-1.1, fl)
	chi := V(ar.lo.X-wallT, yc+1.1, fl+2.5)
	b.room("Airlock", clo, chi, stIndustrial, 1<<1, Opening{Wall: 0, C: yc, W: 1.4, H: 2.2, Kind: OpAirlock, Name: "Outer airlock door"})
	b.add(V(clo.X+0.3, clo.Y, fl), V(chi.X-0.3, chi.Y, fl+0.01), MatHazard, RGB(1, 1, 1))
	b.last().Flags |= FNoCollide
	b.lamp(V(clo.X+0.6, yc-0.2, chi.Z-0.05), V(chi.X-0.6, yc+0.2, chi.Z), RGB(1, 0.35, 0.15), 2, 6)
	b.sign(V(chi.X-0.001, yc, fl+2.35), V(-1, 0, 0), "AIRLOCK", 0.14, RGB(1, 0.6, 0.2))
	ref := V(clo.X-wallT, yc, fl+1.1)
	in.Airlock = ref
	in.AirFloor = fl
	b.portal(V(ref.X-0.35, yc-0.7, fl), V(ref.X, yc+0.7, fl+2.2))
	for _, d := range in.Doors {
		if d.Airlock {
			d.Lock = "Outer door sealed: the ship is not docked"
		}
	}
	in.Spawn = V(0, ar.lo.Y+1.5, fl)
	b.addShipButtons(rooms, fl, V((clo.X+chi.X)/2, chi.Y, fl+1.3), V(0, -1, 0))
	return b.finish()
}

// bulkDoorW is the width of the door between sections w0 and w1 wide.
func bulkDoorW(w0, w1 float64) float64 {
	return clamp(math.Min(w0, w1)*0.5, 1.1, 1.6)
}

// doorClear is how far in front of a bulkhead door the floor is kept free.
const doorClear = 1.3

// furnish fills a section with props for its role. Furniture keeps clear of
// the bulkhead doors (centred on x = 0 at both ends) and, in the airlock
// section, of the inner airlock door on the port wall.
func (b *IB) furnish(s Section, lo, hi Vec3, L *ShipLayout, bow, air bool) {
	in := b.in
	fl := lo.Z
	w := hi.X - lo.X
	cy := (lo.Y + hi.Y) / 2
	scrBlue := RGB(0.3, 0.75, 1.0)
	scrAmber := RGB(1.0, 0.6, 0.2)
	scrGreen := RGB(0.35, 1.0, 0.55)
	switch s.Kind {
	case SecCockpit:
		// glass canopy with ribs
		b.glass(V(lo.X-wallT, lo.Y+0.6, hi.Z), V(hi.X+wallT, hi.Y+wallT, hi.Z+0.04))
		b.add(V(lo.X-wallT, lo.Y-wallT, hi.Z), V(hi.X+wallT, lo.Y+0.6, hi.Z+wallT), MatPanel, stBridge.CeilCol)
		for k := 0; k < 3; k++ {
			yy := lo.Y + 0.6 + (hi.Y-lo.Y-0.6)*float64(k+1)/4
			b.add(V(lo.X-wallT, yy-0.05, hi.Z-0.06), V(hi.X+wallT, yy+0.05, hi.Z+0.06), MatMetal, RGB(0.15, 0.15, 0.16))
		}
		b.add(V(-0.05, lo.Y+0.6, hi.Z-0.06), V(0.05, hi.Y, hi.Z+0.06), MatMetal, RGB(0.15, 0.15, 0.16))
		sy := hi.Y - 1.75
		b.pilotSeat(0, sy, fl, RGB(0.12, 0.12, 0.13))
		// dashboard
		b.add(V(lo.X+0.05, hi.Y-0.85, fl), V(hi.X-0.05, hi.Y-0.05, fl+0.7), MatPaint, RGB(0.08, 0.085, 0.09))
		b.add(V(lo.X+0.05, hi.Y-0.95, fl+0.7), V(hi.X-0.05, hi.Y-0.05, fl+0.76), MatRubber, RGB(0.04, 0.04, 0.04))
		for k, c := range []Col{scrBlue, scrGreen, scrAmber} {
			x0 := lo.X + 0.15 + float64(k)*(w-0.3)/3
			i := b.add(V(x0+0.03, hi.Y-0.62, fl+0.77), V(x0+(w-0.3)/3-0.03, hi.Y-0.56, fl+1.05), MatScreen, RGB(0, 0, 0))
			in.Boxes[i].Emit = c
			in.Boxes[i].Flags |= FNoCollide
		}
		b.holo(V(-0.25, hi.Y-0.75, fl+1.08), V(0.25, hi.Y-0.7, fl+1.28), RGB(0.3, 0.9, 1.0))
		in.Pilot = Seat{Eye: V(0, sy+0.02, fl+1.2), Yaw: 0}
		b.item(ItemSeat, V(0, sy, fl+0.9), 1.4, "Take the pilot seat", 0)
		b.lamp(V(-0.3, lo.Y+0.15, hi.Z-0.05), V(0.3, lo.Y+0.45, hi.Z), RGB(0.7, 0.8, 1.0), 1.0, 5)
	case SecBridge:
		sy := hi.Y - 2.6
		b.pilotSeat(0, sy, fl, RGB(0.1, 0.1, 0.12))
		b.add(V(-1.6, hi.Y-1.5, fl), V(1.6, hi.Y-0.4, fl+0.75), MatPaint, RGB(0.08, 0.085, 0.09))
		for k := 0; k < 4; k++ {
			x0 := -1.5 + float64(k)*0.75
			i := b.add(V(x0+0.04, hi.Y-0.75, fl+0.75), V(x0+0.71, hi.Y-0.68, fl+1.15), MatScreen, RGB(0, 0, 0))
			in.Boxes[i].Emit = []Col{scrBlue, scrGreen, scrAmber, scrBlue}[k]
		}
		in.Pilot = Seat{Eye: V(0, sy+0.02, fl+1.22), Yaw: 0}
		b.item(ItemSeat, V(0, sy, fl+0.9), 1.6, "Take the helm", 0)
		// side stations
		for _, sx := range []float64{-1, 1} {
			x := sx * (w/2 - 0.7)
			if w > 5 {
				b.console(x-0.45, hi.Y-3.2, x+0.45, hi.Y-1.6, fl, V(-sx, 0, 0), []Col{scrAmber, scrGreen}[int(sx+1)/2])
				b.chair(x-sx*0.95, hi.Y-2.4, fl, V(sx, 0, 0), RGB(0.15, 0.15, 0.18))
			}
		}
		if s.Len > 7 {
			// captain's chair and a tactical holo table
			b.pilotSeat(0, lo.Y+2.2, fl+0.25, RGB(0.35, 0.08, 0.06))
			b.add(V(-1.2, lo.Y+1.2, fl), V(1.2, lo.Y+3.4, fl+0.25), MatMetal, RGB(0.2, 0.2, 0.22))
			b.item(ItemCrewSeat, V(0, lo.Y+2.2, fl+1.0), 1.0, "Sit in the captain's chair", 0)
		}
		b.item(ItemConsole, V(w/2-0.7, hi.Y-2.4, fl+1.0), 1.2, "Ship systems console", 0)
	case SecCIC:
		// round holo table in the middle
		b.add(V(-1.6, cy-1.6, fl), V(1.6, cy+1.6, fl+0.9), MatPaint, RGB(0.1, 0.1, 0.11))
		b.add(V(-1.7, cy-1.7, fl+0.9), V(1.7, cy+1.7, fl+0.95), MatMetal, RGB(0.3, 0.3, 0.32))
		b.emissive(V(-1.5, cy-1.5, fl+0.95), V(1.5, cy+1.5, fl+0.96), MatScreen, scrBlue)
		b.holo(V(-1.2, cy-1.2, fl+1.0), V(1.2, cy+1.2, fl+2.1), RGB(0.25, 0.85, 1.0))
		b.item(ItemMap, V(0, cy, fl+1.2), 2.6, "Tactical star map", 0)
		for _, sx := range []float64{-1, 1} {
			for k := 0; k < int(s.Len/2.5); k++ {
				y := lo.Y + 1.2 + float64(k)*2.5
				x := sx * (w/2 - 0.5)
				b.console(x-0.4, y-0.8, x+0.4, y+0.8, fl, V(-sx, 0, 0), []Col{scrBlue, scrAmber, scrGreen}[k%3])
				b.chair(x-sx*0.9, y, fl, V(sx, 0, 0), RGB(0.12, 0.12, 0.14))
			}
		}
		b.item(ItemConsole, V(w/2-0.6, lo.Y+1.2, fl+1.0), 1.2, "Ship systems console", 0)
		b.light(V(0, cy, fl+2.2), RGB(0.3, 0.8, 1.0).Mul(1.2), 6, 0.6)
	case SecCabin:
		// a narrow cabin: an aisle down the middle from door to door, the
		// airlock on the port side amidships. Starboard: the bunk aft and a
		// galley counter across from the airlock. Port: lockers aft, the
		// systems console forward.
		bunkW := math.Min(0.75, w/2-0.5)
		b.bunk(hi.X-0.05-bunkW, lo.Y+0.15, hi.X-0.05, lo.Y+2.05, fl, RGB(0.25, 0.3, 0.4))
		b.item(ItemBed, V(hi.X-0.4, lo.Y+1.1, fl+0.8), 1.2, "Rest in the bunk (skip 1 hour)", 0)
		b.lockers(lo.X+0.05, lo.Y+0.2, lo.X+0.45, cy-0.9, fl, 2.0, RGB(0.35, 0.38, 0.4))
		g0, g1 := lo.Y+2.25, math.Min(hi.Y-doorClear, lo.Y+3.6)
		b.add(V(hi.X-0.5, g0, fl), V(hi.X-0.05, g1, fl+0.9), MatPaint, RGB(0.6, 0.6, 0.6))
		b.add(V(hi.X-0.53, g0-0.03, fl+0.9), V(hi.X-0.02, g1+0.03, fl+0.94), MatMetal, RGB(0.5, 0.5, 0.52))
		b.emissive(V(hi.X-0.06, g0+0.1, fl+1.3), V(hi.X-0.05, g1-0.1, fl+1.7), MatScreen, scrAmber)
		b.item(ItemVend, V(hi.X-0.3, (g0+g1)/2, fl+1.0), 1.0, "Make a coffee", 0)
		c0 := math.Max(cy+0.9, hi.Y-doorClear-0.2)
		b.console(lo.X+0.05, c0, lo.X+0.45, math.Min(c0+1.1, hi.Y-0.1), fl, V(1, 0, 0), scrBlue)
		b.item(ItemConsole, V(lo.X+0.3, c0+0.5, fl+1.2), 1.0, "Ship systems console", 0)
	case SecQuarters:
		n := int((s.Len - 1) / 2.2)
		for k := 0; k < n; k++ {
			y0 := lo.Y + 0.5 + float64(k)*2.2
			for _, sx := range []float64{-1, 1} {
				x0 := sx*(w/2) - sx*0.05
				x1 := sx*(w/2) - sx*0.95
				col := []Col{RGB(0.25, 0.3, 0.45), RGB(0.45, 0.2, 0.15), RGB(0.2, 0.35, 0.25)}[(k+int(sx+1))%3]
				b.bunk(math.Min(x0, x1), y0, math.Max(x0, x1), y0+2.0, fl, col)
				if w > 5 {
					lx := sx * (w/2 - 1.0)
					b.lockers(math.Min(lx, lx-sx*0.5), y0+0.1, math.Max(lx, lx-sx*0.5), y0+0.4, fl, 1.9, RGB(0.3, 0.32, 0.36))
				}
			}
			b.item(ItemBed, V(w/2-0.5, y0+1, fl+0.8), 1.2, "Rest in the bunk (skip 1 hour)", 0)
		}
	case SecMess:
		// galley along the back wall, either side of the door aft
		gx := 1.25
		for _, sx := range []float64{-1, 1} {
			x0, x1 := sx*gx, sx*(w/2-0.3)
			if math.Abs(x1)-math.Abs(x0) < 0.8 {
				continue
			}
			a, c := math.Min(x0, x1), math.Max(x0, x1)
			b.add(V(a, lo.Y+0.05, fl), V(c, lo.Y+0.75, fl+0.9), MatPaint, RGB(0.55, 0.55, 0.55))
			b.add(V(a-0.02, lo.Y+0.03, fl+0.9), V(c+0.02, lo.Y+0.78, fl+0.95), MatMetal, RGB(0.6, 0.6, 0.62))
			b.add(V(a, lo.Y+0.05, fl+1.5), V(c, lo.Y+0.45, fl+2.1), MatPanel, RGB(0.6, 0.6, 0.6))
			b.emissive(V(a, lo.Y+0.46, fl+1.45), V(c, lo.Y+0.5, fl+1.5), MatLight, RGB(1, 0.85, 0.6).Mul(0.6))
			b.last().Flags |= FNoCollide
			b.light(V((a+c)/2, lo.Y+0.8, fl+1.3), RGB(1, 0.85, 0.6).Mul(0.8), 4, 0.3)
			b.item(ItemVend, V((a+c)/2, lo.Y+0.9, fl+1.0), 1.4, "Grab a meal from the galley", 0)
		}
		nt := max(1, int((s.Len-2.5)/2.6))
		for k := 0; k < nt; k++ {
			y := lo.Y + 2.2 + float64(k)*2.6
			if y+0.6 > hi.Y-doorClear {
				break
			}
			for _, x := range []float64{-w / 4, w / 4} {
				if w < 4 && x < 0 {
					continue
				}
				if air && x < 0 && math.Abs(y-cy) < 1.9 {
					continue // keep the way to the airlock clear
				}
				b.table(x-0.6, y-0.5, x+0.6, y+0.5, fl, RGB(0.35, 0.22, 0.12))
				b.chair(x-0.95, y, fl, V(1, 0, 0), RGB(0.5, 0.15, 0.1))
				b.chair(x+0.95, y, fl, V(-1, 0, 0), RGB(0.5, 0.15, 0.1))
			}
		}
		b.plant(hi.X-0.5, hi.Y-0.5, fl, 1)
		b.plant(lo.X+0.5, hi.Y-0.5, fl, 1)
	case SecLab:
		for _, sx := range []float64{-1, 1} {
			x := sx * (w/2 - 0.45)
			b.add(V(x-0.4, lo.Y+0.4, fl), V(x+0.4, hi.Y-0.4, fl+0.9), MatPaint, RGB(0.7, 0.72, 0.72))
			b.add(V(x-0.42, lo.Y+0.38, fl+0.9), V(x+0.42, hi.Y-0.38, fl+0.94), MatMetal, RGB(0.15, 0.15, 0.16))
			for k := 0; k < int((s.Len-1)/1.3); k++ {
				y := lo.Y + 0.9 + float64(k)*1.3
				// sample cylinders (glowing specimens)
				b.glass(V(x-0.12, y-0.12, fl+0.94), V(x+0.12, y+0.12, fl+1.4))
				c := []Col{RGB(0.2, 1, 0.5), RGB(0.3, 0.6, 1), RGB(1, 0.5, 0.2)}[k%3]
				b.emissive(V(x-0.07, y-0.07, fl+0.96), V(x+0.07, y+0.07, fl+1.2), MatLight, c.Mul(0.5))
			}
		}
		b.holo(V(-0.6, cy-0.6, fl+1.0), V(0.6, cy+0.6, fl+2.0), RGB(0.3, 1.0, 0.6))
		b.add(V(-0.7, cy-0.7, fl), V(0.7, cy+0.7, fl+0.95), MatMetal, RGB(0.25, 0.25, 0.27))
		b.item(ItemMap, V(0, cy, fl+1.2), 2, "Star chart", 0)
	case SecMed:
		for k := 0; k < int(s.Len/2.6); k++ {
			y := lo.Y + 1.3 + float64(k)*2.6
			for _, sx := range []float64{-1, 1} {
				x := sx * (w/2 - 0.6)
				b.add(V(x-0.45, y-1.0, fl), V(x+0.45, y+1.0, fl+0.7), MatPaint, RGB(0.85, 0.87, 0.87))
				b.add(V(x-0.42, y-0.97, fl+0.7), V(x+0.42, y+0.97, fl+0.8), MatFabric, RGB(0.7, 0.8, 0.82))
				b.add(V(x+sx*0.4-0.05, y-0.3, fl+0.8), V(x+sx*0.4+0.05, y+0.3, fl+1.9), MatMetal, RGB(0.5, 0.5, 0.5))
				i := b.add(V(x+sx*0.35-0.02, y-0.25, fl+1.4), V(x+sx*0.35+0.02, y+0.25, fl+1.85), MatScreen, RGB(0, 0, 0))
				in.Boxes[i].Emit = scrGreen
			}
		}
		b.item(ItemBed, V(w/2-0.6, lo.Y+1.3, fl+0.8), 1.2, "Lie down on the medical bed", 0)
	case SecArmory:
		for _, sx := range []float64{-1, 1} {
			x := sx * (w/2 - 0.35)
			b.lockers(x-0.3, lo.Y+0.3, x+0.3, hi.Y-0.3, fl, 2.2, RGB(0.25, 0.27, 0.22))
		}
		b.crateStack(0, cy, fl, 3)
	case SecCargo:
		for k := 0; k < int(s.Len/2.2); k++ {
			y := lo.Y + 1.2 + float64(k)*2.2
			for _, x := range []float64{-w/2 + 1.0, w/2 - 1.0} {
				b.crateStack(x, y, fl, k*3+int(x*7)&7)
			}
		}
		// hazard lane
		b.add(V(-1.1, lo.Y, fl), V(-1.0, hi.Y, fl+0.01), MatHazard, RGB(1, 1, 1))
		b.last().Flags |= FNoCollide
		b.add(V(1.0, lo.Y, fl), V(1.1, hi.Y, fl+0.01), MatHazard, RGB(1, 1, 1))
		b.last().Flags |= FNoCollide
	case SecEngine:
		// reactor column in the centre behind a glass shield (small ships:
		// against the aft wall, so the door has room)
		r := math.Min(1.2, w/6)
		if w < 4 {
			cy = lo.Y + r + 0.45
		}
		b.add(V(-r-0.3, cy-r-0.3, fl), V(r+0.3, cy+r+0.3, fl+0.4), MatMetal, RGB(0.25, 0.25, 0.27))
		b.add(V(-r-0.3, cy-r-0.3, hi.Z-0.5), V(r+0.3, cy+r+0.3, hi.Z), MatMetal, RGB(0.25, 0.25, 0.27))
		ri := b.add(V(-r*0.6, cy-r*0.6, fl+0.4), V(r*0.6, cy+r*0.6, hi.Z-0.5), MatReactor, RGB(0, 0, 0))
		in.Boxes[ri].Emit = RGB(0.35, 0.7, 1.0).Mul(1.6)
		in.Boxes[ri].Flags |= FNoShadow
		b.glass(V(-r, cy-r, fl+0.4), V(r, cy+r, hi.Z-0.5))
		for _, sx := range []float64{-1, 1} {
			b.add(V(sx*r-0.05, cy-r-0.05, fl+0.4), V(sx*r+0.05, cy-r+0.05, hi.Z-0.5), MatMetal, RGB(0.3, 0.3, 0.3))
			b.add(V(sx*r-0.05, cy+r-0.05, fl+0.4), V(sx*r+0.05, cy+r+0.05, hi.Z-0.5), MatMetal, RGB(0.3, 0.3, 0.3))
		}
		b.light(V(0, cy, (fl+hi.Z)/2), RGB(0.35, 0.7, 1.0).Mul(6), 10, r*0.6)
		// pipes along the ceiling and walls
		for k, x := range []float64{lo.X + 0.25, lo.X + 0.55, hi.X - 0.25, hi.X - 0.55} {
			col := []Col{RGB(0.55, 0.15, 0.1), RGB(0.12, 0.3, 0.55), RGB(0.5, 0.45, 0.1), RGB(0.3, 0.3, 0.32)}[k]
			b.pipeRun(V(x, lo.Y, hi.Z-0.25), V(x, hi.Y, hi.Z-0.25), 0.1, col)
		}
		if w < 4 {
			// wall-mounted consoles either side of the reactor
			for _, sx := range []float64{-1, 1} {
				x := sx * (w/2 - 0.22)
				b.console(x-0.17, lo.Y+0.15, x+0.17, cy+r+0.2, fl, V(-sx, 0, 0), []Col{scrAmber, scrGreen}[int(sx+1)/2])
			}
			b.item(ItemConsole, V(w/2-0.3, cy, fl+1.0), 1.3, "Engineering: ship systems", 0)
			break
		}
		for _, sx := range []float64{-1, 1} {
			x := sx * (w/2 - 0.5)
			b.console(x-0.4, lo.Y+0.4, x+0.4, lo.Y+1.6, fl, V(-sx, 0, 0), scrAmber)
			b.add(V(x-0.4, hi.Y-doorClear-1.3, fl), V(x+0.4, hi.Y-doorClear, fl+1.8), MatPanel, RGB(0.4, 0.38, 0.3))
			b.emissive(V(x-sx*0.41-0.01, hi.Y-doorClear-1.1, fl+1.2), V(x-sx*0.41+0.01, hi.Y-doorClear-0.2, fl+1.6), MatScreen, scrGreen)
		}
		b.item(ItemConsole, V(w/2-0.6, lo.Y+1.0, fl+1.0), 1.3, "Engineering: ship systems", 0)
		b.item(ItemConsole, V(-w/2+0.6, lo.Y+1.0, fl+1.0), 1.3, "Engineering: ship systems", 0)
	case SecHangar:
		// landing pads with hazard borders and parked craft
		n := len(L.Hangar)
		for k, sp := range L.Hangar {
			y := lo.Y + s.Len*(float64(k)+0.5)/float64(max(n, 1))
			x := lo.X + w*0.32
			if k%2 == 1 {
				x = lo.X + w*0.68
			}
			pad := sp.Length * 0.55
			b.add(V(x-pad, y-pad, fl), V(x+pad, y+pad, fl+0.02), MatPaint, RGB(0.15, 0.16, 0.17))
			b.last().Flags |= FNoCollide
			for _, e := range [][4]float64{{-1, -1, 1, -0.9}, {-1, 0.9, 1, 1}, {-1, -1, -0.9, 1}, {0.9, -1, 1, 1}} {
				b.add(V(x+e[0]*pad, y+e[1]*pad, fl+0.02), V(x+e[2]*pad, y+e[3]*pad, fl+0.03), MatHazard, RGB(1, 1, 1))
				b.last().Flags |= FNoCollide
			}
			in.Hangar = append(in.Hangar, HangarSlot{Pos: V(x, y, fl), Yaw: -math.Pi / 2, Mesh: sp.MakeMesh()})
		}
		// force field across the hangar mouth
		fi := b.add(V(hi.X+0.05, cy-s.Len*0.35, fl), V(hi.X+0.1, cy+s.Len*0.35, fl+(hi.Z-lo.Z)*0.75), MatForce, RGB(0, 0, 0))
		in.Boxes[fi].Flags |= FSeeThrough | FNoShadow
		// control tower on the far wall
		b.add(V(lo.X, cy-4, fl+6), V(lo.X+3, cy+4, fl+6.3), MatMetal, RGB(0.3, 0.3, 0.32))
		b.glass(V(lo.X+2.95, cy-4, fl+6.3), V(lo.X+3, cy+4, fl+8.5))
		b.emissive(V(lo.X+0.1, cy-3.5, fl+6.3), V(lo.X+0.15, cy+3.5, fl+7.5), MatScreen, scrBlue)
		b.sign(V(lo.X+0.01, cy, hi.Z-2), V(1, 0, 0), "FLIGHT DECK", 1.2, RGB(1, 0.7, 0.3))
		// stacks of crates and fuel carts along the inner wall
		for k := 0; k < int(s.Len/8); k++ {
			b.crateStack(lo.X+1.2, lo.Y+4+float64(k)*8, fl, k)
		}
	case SecCorridor:
		if s.Len > 12 {
			for k := 1; k < int(s.Len/6); k++ {
				y := lo.Y + float64(k)*6
				b.add(V(lo.X, y-0.15, hi.Z-0.3), V(hi.X, y+0.15, hi.Z), MatMetal, RGB(0.2, 0.2, 0.22))
				b.add(V(lo.X, y-0.15, fl), V(lo.X+0.15, y+0.15, hi.Z), MatMetal, RGB(0.2, 0.2, 0.22))
				b.add(V(hi.X-0.15, y-0.15, fl), V(hi.X, y+0.15, hi.Z), MatMetal, RGB(0.2, 0.2, 0.22))
			}
		}
		b.pipeRun(V(lo.X+0.2, lo.Y, hi.Z-0.2), V(lo.X+0.2, hi.Y, hi.Z-0.2), 0.08, RGB(0.12, 0.3, 0.55))
		b.pipeRun(V(hi.X-0.2, lo.Y, hi.Z-0.2), V(hi.X-0.2, hi.Y, hi.Z-0.2), 0.08, RGB(0.5, 0.45, 0.1))
	}
}

// ---------------------------------------------------------------------------
// Stations

// Port is a docking berth: the outer face of the collar door. A ship docks
// with its airlock there.
type Port struct {
	Name   string
	Pos    Vec3 // station local metres, door centre 1.1 m above the floor
	Out    Vec3 // outward (±X)
	MaxLen float64
	Ship   *Ship
	Link   int
	Door   *Door
	Ext    float64 // collar length outside the hull (for the exterior mesh)
	Base   float64 // where the collar meets the hull / pier (x)
}

type StationInfo struct {
	Body    *Body
	Int     *Interior
	Ports   []*Port
	KeepOut [][2]Vec3 // station structure ships must not overlap
	Kind    int
	Trams   []Vec3
	Conv    []Conveyor
}

type Conveyor struct {
	Lo, Hi Vec3
	Vel    Vec3 // m/s
}

func stationKind(b *Body) int {
	switch b.Name {
	case "Meridian Station":
		return 0
	case "Selene Relay":
		return 1
	}
	return 2
}

type stationGeom struct {
	hubR, hubHalf  float64 // pressurised hub
	hallW, hallLen float64 // concourse half width, half length
	floor, ceil    float64
	pier           float64 // 0: none, +1/-1: pier along ±Y
	pierLen        float64
	gates          []gateDef
	pierGates      []gateDef
	keep           [][2]Vec3
}

type gateDef struct {
	y, side, maxLen float64
	name            string
}

func stationGeometry(kind int) stationGeom {
	switch kind {
	case 0:
		return stationGeom{hubR: 45, hubHalf: 160, hallW: 18, hallLen: 150, floor: -4, ceil: 7, pier: -1, pierLen: 760,
			gates:     []gateDef{{30, 1, 45, "A1"}, {75, 1, 60, "A2"}, {125, 1, 120, "A3"}, {30, -1, 45, "B1"}, {95, -1, 140, "B2"}, {135, -1, 45, "B3"}},
			pierGates: []gateDef{{-460, -1, 300, "C1"}, {-600, 1, 700, "C2"}, {-760, -1, 160, "C3"}},
			keep: [][2]Vec3{{V(-460, -10, -10), V(460, 10, 10)}, {V(-10, -10, -460), V(10, 10, 460)},
				{V(-390, -250, -70), V(390, -230, 70)}, {V(-390, 230, -70), V(390, 250, 70)}}}
	case 1:
		return stationGeom{hubR: 15, hubHalf: 80, hallW: 7, hallLen: 70, floor: -3, ceil: 3.6,
			gates: []gateDef{{-40, 1, 50, "A1"}, {38, 1, 100, "A2"}, {-40, -1, 50, "B1"}, {38, -1, 120, "B2"}},
			keep:  [][2]Vec3{{V(-230, 80, -10), V(230, 140, 10)}, {V(-230, -140, -10), V(230, -80, 10)}, {V(-45, 95, 25), V(45, 115, 50)}}}
	}
	return stationGeom{hubR: 60, hubHalf: 220, hallW: 22, hallLen: 95, floor: -4, ceil: 7, pier: 1, pierLen: 700,
		gates:     []gateDef{{35, 1, 45, "A1"}, {75, 1, 45, "A2"}, {-35, -1, 45, "B1"}, {-75, -1, 45, "B2"}},
		pierGates: []gateDef{{400, -1, 700, "C1"}, {480, 1, 300, "C2"}, {700, 1, 160, "C3"}},
		keep: [][2]Vec3{{V(-505, -10, -45), V(505, 10, 45)}, {V(-345, 108, -345), V(345, 132, 345)}, {V(-345, -132, -345), V(345, -108, 345)},
			{V(-70, -270, -70), V(70, 270, 70)}}}
}

// BuildStation builds a station's interior and its docking ports.
func BuildStation(body *Body) *StationInfo {
	kind := stationKind(body)
	G := stationGeometry(kind)
	si := &StationInfo{Body: body, Kind: kind}
	b := newIB(body.Name)
	in := b.in
	in.Amb = RGB(0.06, 0.06, 0.065)
	fl, ce := G.floor, G.ceil
	W, HL := G.hallW, G.hallLen
	lo, hi := V(-W, -HL, fl), V(W, HL, ce)
	st := stConcourse
	if kind == 1 {
		st.LightInt = 5
		st.LightGap = 4
	}
	// openings: gates on the side walls, the pier at one end
	var ops []Opening
	for _, g := range G.gates {
		wl := 1
		if g.side < 0 {
			wl = 0
		}
		ops = append(ops, Opening{Wall: wl, C: g.y, W: 3.2, H: 3.0, Kind: OpHole})
	}
	if G.pier != 0 {
		wl := 3
		if G.pier < 0 {
			wl = 2
		}
		ops = append(ops, Opening{Wall: wl, C: 0, W: 6.4, H: 3.6, Kind: OpHole})
	}
	// panoramic windows high on the side walls
	for y := -HL + 8; y < HL-6; y += 9 {
		near := false
		for _, g := range G.gates {
			if math.Abs(g.y-y) < 5 {
				near = true
			}
		}
		if !near && ce-fl > 6 {
			ops = append(ops, Opening{Wall: 0, C: y, W: 6, H: ce - fl - 5.2, Sill: 4.4, Kind: OpGlass})
			ops = append(ops, Opening{Wall: 1, C: y, W: 6, H: ce - fl - 5.2, Sill: 4.4, Kind: OpGlass})
		}
	}
	st.NoCeilLights = true
	b.room("Concourse", lo, hi, st, 1<<5, ops...)
	// ceiling with a glass skylight down the middle
	sk := W * 0.3
	if kind == 1 {
		sk = 0
	}
	b.addSplit(V(-W-wallT, -HL-wallT, ce), V(-sk, HL+wallT, ce+wallT), MatCeil, st.CeilCol)
	b.addSplit(V(sk, -HL-wallT, ce), V(W+wallT, HL+wallT, ce+wallT), MatCeil, st.CeilCol)
	if sk > 0 {
		b.glass(V(-sk, -HL, ce+0.05), V(sk, HL, ce+0.1))
		for y := -HL; y <= HL; y += 8 {
			b.add(V(-sk, y-0.2, ce-0.3), V(sk, y+0.2, ce+0.15), MatMetal, RGB(0.35, 0.36, 0.38))
		}
		b.add(V(-sk-0.3, -HL, ce-0.4), V(-sk, HL, ce), MatMetal, RGB(0.35, 0.36, 0.38))
		b.add(V(sk, -HL, ce-0.4), V(sk+0.3, HL, ce), MatMetal, RGB(0.35, 0.36, 0.38))
	}
	// light strips along the ceiling either side of the skylight
	for _, sx := range []float64{-1, 1} {
		x := sx * (sk + (W-sk)/2)
		for y := -HL + 2; y < HL-2; y += 6 {
			b.lamp(V(x-0.3, y, ce-0.06), V(x+0.3, y+4, ce), st.LightCol, st.LightInt, 16)
		}
	}
	// columns
	for y := -HL + 12; y < HL-6; y += 24 {
		for _, sx := range []float64{-1, 1} {
			x := sx * (W * 0.55)
			b.add(V(x-0.5, y-0.5, fl), V(x+0.5, y+0.5, ce), MatPanel, RGB(0.7, 0.7, 0.68))
			b.add(V(x-0.55, y-0.55, fl), V(x+0.55, y+0.55, fl+0.3), MatMetal, RGB(0.2, 0.2, 0.22))
			b.add(V(x-0.52, y-0.52, fl+2.6), V(x+0.52, y+0.52, fl+2.7), MatLight, RGB(1, 1, 1))
			in.Boxes[len(in.Boxes)-1].Emit = RGB(1, 0.8, 0.5).Mul(0.5)
			b.light(V(x, y, fl+2.9), RGB(1, 0.8, 0.5).Mul(1.2), 7, 0.4)
		}
	}
	signC := RGB(0.6, 0.9, 1.0)
	b.sign(V(0, HL, ce-1.6), V(0, -1, 0), body.Name, 1.0, RGB(1, 0.75, 0.35))
	b.sign(V(0, -HL, ce-1.6), V(0, 1, 0), body.Name, 1.0, RGB(1, 0.75, 0.35))
	// gates
	for _, g := range G.gates {
		x0 := W + wallT
		P := G.hubR + 12
		if g.side < 0 {
			x0, P = -W-wallT, -(G.hubR + 12)
		}
		si.addGate(b, g, x0, P, fl, signC, false)
	}
	// shops, seating, kiosks in the hall
	b.stationShops(G, kind, si)
	// the pier
	if G.pier != 0 {
		s := G.pier
		y0 := s * (HL + wallT)
		y1 := s * (HL + G.pierLen)
		plo, phi := V(-3, math.Min(y0, y1), fl), V(3, math.Max(y0, y1), fl+3.6)
		var pops []Opening
		for y := plo.Y + 4; y < phi.Y-3; y += 7 {
			near := false
			for _, gd := range G.pierGates {
				if math.Abs(gd.y-y) < 4.5 {
					near = true
				}
			}
			if !near {
				pops = append(pops, Opening{Wall: 0, C: y, W: 5, H: 2.2, Sill: 0.6, Kind: OpGlass}, Opening{Wall: 1, C: y, W: 5, H: 2.2, Sill: 0.6, Kind: OpGlass})
			}
		}
		for _, gd := range G.pierGates {
			wl := 1
			if gd.side < 0 {
				wl = 0
			}
			pops = append(pops, Opening{Wall: wl, C: gd.y, W: 3.2, H: 3.0, Kind: OpHole})
		}
		skip := 1 << 3
		if s > 0 {
			skip = 1 << 2
		}
		ps := stShip
		ps.LightGap = 6
		ps.LightInt = 4
		ps.Accent = RGB(0.75, 0.45, 0.08)
		b.room("Capital Pier", plo, phi, ps, skip, pops...)
		// moving walkways: outbound on the left, inbound on the right
		// they stop short of each berth so you can step off at the gate
		var cuts [][2]float64
		gys := make([]float64, 0, len(G.pierGates))
		for _, gd := range G.pierGates {
			gys = append(gys, gd.y)
		}
		sort.Float64s(gys)
		cy0 := plo.Y + 6
		for _, gy := range gys {
			cuts = append(cuts, [2]float64{cy0, gy - 7})
			cy0 = gy + 7
		}
		cuts = append(cuts, [2]float64{cy0, phi.Y - 6})
		for _, sx := range []float64{-1, 1} {
			dir := s
			if sx > 0 {
				dir = -s
			}
			for _, c := range cuts {
				y0, y1 := math.Min(c[0], c[1]), math.Max(c[0], c[1])
				if y1-y0 < 10 {
					continue
				}
				b.add(V(sx*0.4, y0, fl), V(sx*2.4, y1, fl+0.06), MatRubber, RGB(0.06, 0.06, 0.07))
				b.last().Flags |= FNoCollide
				for _, e := range []float64{0.4, 2.4} {
					b.emissive(V(sx*e-0.03, y0, fl+0.06), V(sx*e+0.03, y1, fl+0.08), MatLight, RGB(0.2, 0.6, 1.0).Mul(0.6))
					b.last().Flags |= FNoCollide
				}
				for _, e := range []float64{y0, y1 - 0.25} {
					b.add(V(math.Min(sx*0.4, sx*2.4), e, fl), V(math.Max(sx*0.4, sx*2.4), e+0.25, fl+0.07), MatHazard, RGB(1, 1, 1))
					b.last().Flags |= FNoCollide
				}
				si.Conv = append(si.Conv, Conveyor{V(math.Min(sx*0.4, sx*2.4), y0, fl-0.1), V(math.Max(sx*0.4, sx*2.4), y1, fl+0.5), V(0, dir*7, 0)})
			}
		}
		b.sign(V(0, y0-s*wallT, fl+3.1), V(0, -s, 0), "CAPITAL PIER  ·  BERTHS C1–C3", 0.3, RGB(1, 0.7, 0.3))
		for _, gd := range G.pierGates {
			// capital berths get a long collar so wide hulls clear the pier
			x0 := 3 + wallT
			P := 12.0
			if gd.maxLen > 400 {
				P = 36
			}
			if gd.side < 0 {
				x0, P = -x0, -P
			}
			si.addGate(b, gd, x0, P, fl, signC, true)
			si.Trams = append(si.Trams, V(-gd.side*1.5, gd.y+s*3, fl))
		}
		si.Trams = append([]Vec3{V(0, s*(HL-6), fl)}, si.Trams...)
		for k, p := range si.Trams {
			lbl := "Tram to the concourse"
			if k > 0 {
				lbl = "Tram to berth " + G.pierGates[k-1].name
			}
			_ = lbl
			b.add(V(p.X-0.25, p.Y-0.25, fl), V(p.X+0.25, p.Y+0.25, fl+1.2), MatPaint, RGB(0.15, 0.15, 0.17))
			b.emissive(V(p.X-0.2, p.Y-0.26, fl+0.8), V(p.X+0.2, p.Y-0.25, fl+1.15), MatScreen, RGB(1, 0.65, 0.25))
			b.emissive(V(p.X-0.2, p.Y+0.25, fl+0.8), V(p.X+0.2, p.Y+0.26, fl+1.15), MatScreen, RGB(1, 0.65, 0.25))
			b.item(ItemTram, V(p.X, p.Y, fl+1.0), 1.4, "Tram", k)
		}
	}
	in.Spawn = V(0, 0, fl)
	si.Int = b.finish()
	si.KeepOut = G.keep
	return si
}

// addGate builds a collar corridor from the hall (or pier) wall at x0 to the
// docking face at P and registers the port.
func (si *StationInfo) addGate(b *IB, g gateDef, x0, P, fl float64, signC Col, pier bool) {
	in := b.in
	s := g.side
	clo := V(math.Min(x0, P-s*wallT), g.y-1.5, fl)
	chi := V(math.Max(x0, P-s*wallT), g.y+1.5, fl+3.0)
	wIn, wOut := 0, 1
	if s < 0 {
		wIn, wOut = 1, 0
	}
	var ops []Opening
	ops = append(ops, Opening{Wall: wOut, C: g.y, W: 1.4, H: 2.2, Kind: OpAirlock, Name: "Gate " + g.name})
	l := chi.X - clo.X
	for k := 0; k < int((l-3)/4); k++ {
		x := clo.X + 2.5 + float64(k)*4
		ops = append(ops, Opening{Wall: 2, C: x, W: 2.4, H: 1.5, Sill: 0.8, Kind: OpGlass}, Opening{Wall: 3, C: x, W: 2.4, H: 1.5, Sill: 0.8, Kind: OpGlass})
	}
	cs := stShip
	cs.LightGap = 3
	cs.Accent = RGB(0.75, 0.45, 0.08)
	b.room("Gate "+g.name, clo, chi, cs, 1<<wIn, ops...)
	d := in.Doors[len(in.Doors)-1]
	d.Lock = "Gate " + g.name + " is empty: no ship docked"
	link := b.portal(V(math.Min(P, P+s*0.35), g.y-0.7, fl), V(math.Max(P, P+s*0.35), g.y+0.7, fl+2.2))
	port := &Port{Name: g.name, Pos: V(P, g.y, fl+1.1), Out: V(s, 0, 0), MaxLen: g.maxLen, Link: link, Door: d, Base: x0}
	d.Port = len(si.Ports)
	si.Ports = append(si.Ports, port)
	// signage over the gate on the hall side
	label := fmt.Sprintf("GATE %s", g.name)
	cls := "LIGHT CRAFT"
	switch {
	case g.maxLen > 400:
		cls = "CAPITAL SHIPS"
	case g.maxLen > 200:
		cls = "HEAVY HULLS"
	case g.maxLen > 70:
		cls = "MEDIUM HULLS"
	}
	n := V(-s, 0, 0)
	sx := x0 - s*wallT
	b.sign(V(sx, g.y, fl+3.6), n, label, 0.42, signC)
	b.sign(V(sx, g.y, fl+3.2), n, cls, 0.18, RGB(1, 0.75, 0.35))
	// gate desk with a screen
	b.console(math.Min(x0, x0+s*1.5)+0.2, g.y+1.6, math.Max(x0, x0+s*1.5)-0.2, g.y+2.4, fl, V(0, -1, 0), RGB(0.3, 0.8, 1))
	if pier {
		b.sign(V(-s*3, g.y, fl+2.6), V(s, 0, 0), label, 0.3, signC)
	}
}

// stationShops fills the concourse with places.
func (b *IB) stationShops(G stationGeom, kind int, si *StationInfo) {
	in := b.in
	fl := G.floor
	W, HL := G.hallW, G.hallLen
	type shop struct {
		name  string
		col   Col
		kind  int
		label string
	}
	shops := []shop{
		{"FLEET SERVICES", RGB(0.3, 0.8, 1.0), ItemFleet, "Fleet terminal: call a ship to a gate"},
		{"FUEL & REPAIR", RGB(1.0, 0.6, 0.2), ItemService, "Refuel and repair docked ships"},
		{"ORBITAL NOODLE BAR", RGB(1.0, 0.35, 0.3), ItemVend, "Order a bowl of noodles"},
		{"HALVORSEN OUTFITTERS", RGB(0.5, 1.0, 0.6), ItemInfo, "Browse flight suits"},
		{"STATION INFORMATION", RGB(0.85, 0.85, 1.0), ItemInfo, "Station directory"},
		{"THE DRIFT LOUNGE", RGB(0.9, 0.5, 1.0), ItemVend, "Buy a drink"},
	}
	// shops sit against the walls in the half without gates
	k := 0
	for y := -HL + 10; y < -8 && k < len(shops)*2; y += 16 {
		for _, sx := range []float64{-1, 1} {
			if k >= len(shops) && kind != 0 {
				break
			}
			clash := false
			for _, g := range G.gates {
				if g.side == sx && math.Abs(g.y-y) < 7 {
					clash = true
				}
			}
			if clash {
				continue
			}
			sh := shops[k%len(shops)]
			k++
			x := sx * W
			ix := x - sx*4 // counter front
			// back wall feature and counter
			b.add(V(math.Min(x, x-sx*0.5), y-5, fl), V(math.Max(x, x-sx*0.5), y+5, fl+3.5), MatWood, RGB(0.3, 0.2, 0.12))
			b.add(V(math.Min(ix, ix+sx*0.8), y-3.5, fl), V(math.Max(ix, ix+sx*0.8), y+3.5, fl+1.05), MatPanel, sh.col.Mul(0.25).Add(RGB(0.15, 0.15, 0.15)))
			b.add(V(math.Min(ix, ix+sx*0.8)-0.05, y-3.55, fl+1.05), V(math.Max(ix, ix+sx*0.8)+0.05, y+3.55, fl+1.1), MatMetal, RGB(0.5, 0.5, 0.52))
			b.emissive(V(math.Min(ix, ix+sx*0.02)-0.01, y-3.5, fl+0.1), V(math.Max(ix, ix+sx*0.02), y+3.5, fl+0.16), MatLight, sh.col.Mul(0.6))
			// canopy and the sign
			b.add(V(math.Min(x, ix-sx*0.5), y-5, fl+3.5), V(math.Max(x, ix-sx*0.5), y+5, fl+3.8), MatPaint, RGB(0.12, 0.12, 0.13))
			b.sign(V(ix-sx*0.5-sx*0.02, y, fl+4.2), V(-sx, 0, 0), sh.name, 0.55, sh.col)
			b.light(V(ix-sx*1.5, y, fl+3.2), sh.col.Lerp(RGB(1, 1, 1), 0.5).Mul(2.5), 9, 0.4)
			// screens behind the counter
			b.emissive(V(math.Min(x-sx*0.5, x-sx*0.55), y-3, fl+1.6), V(math.Max(x-sx*0.5, x-sx*0.55), y+3, fl+3.0), MatScreen, sh.col)
			b.item(sh.kind, V(ix-sx*0.5, y, fl+1.2), 2.2, sh.label, 0)
			// stools
			for j := -2; j <= 2; j += 2 {
				sxs := ix - sx*1.2
				sy := y + float64(j)
				b.add(V(sxs-0.04, sy-0.04, fl), V(sxs+0.04, sy+0.04, fl+0.7), MatMetal, RGB(0.4, 0.4, 0.42))
				b.add(V(sxs-0.22, sy-0.22, fl+0.7), V(sxs+0.22, sy+0.22, fl+0.8), MatFabric, sh.col.Mul(0.4))
			}
		}
	}
	if W < 12 {
		b.holo(V(-1, -HL*0.6-1, fl+0.6), V(1, -HL*0.6+1, fl+2.6), RGB(0.3, 0.75, 1.0))
		b.add(V(-1.2, -HL*0.6-1.2, fl), V(1.2, -HL*0.6+1.2, fl+0.6), MatMetal, RGB(0.25, 0.25, 0.27))
		b.item(ItemMap, V(0, -HL*0.6, fl+1.2), 2.5, "Interactive star map", 0)
		b.add(V(-0.4, 4-0.4, fl), V(0.4, 4+0.4, fl+1.3), MatPaint, RGB(0.15, 0.15, 0.17))
		b.emissive(V(-0.35, 4-0.41, fl+0.5), V(0.35, 4-0.4, fl+1.25), MatScreen, RGB(0.4, 0.85, 1))
		b.item(ItemFleet, V(0, 4, fl+1.0), 1.5, "Fleet terminal: call a ship to a gate", 0)
		return
	}
	// observation gallery: a glass floor over the planet below
	gy0, gy1 := -26.0, -8.0
	b.cutFloor(V(-7, gy0, fl), V(7, gy1, fl), fl)
	b.glass(V(-7, gy0, fl-0.08), V(7, gy1, fl))
	b.last().Mat = MatGlass
	for _, x := range []float64{-7.15, 7} {
		b.add(V(x, gy0-0.15, fl-0.3), V(x+0.15, gy1+0.15, fl+0.02), MatMetal, RGB(0.4, 0.4, 0.42))
	}
	for y := gy0; y <= gy1+0.01; y += 6 {
		b.add(V(-7, y-0.08, fl-0.3), V(7, y+0.08, fl+0.01), MatMetal, RGB(0.4, 0.4, 0.42))
	}
	b.zone("Observation Gallery", V(-7, gy0, fl), V(7, gy1, fl+3))
	for _, x := range []float64{-8.2, 8.2} {
		b.add(V(x-0.3, gy0+3, fl), V(x+0.3, gy1-3, fl+0.45), MatWood, RGB(0.35, 0.22, 0.12))
		b.item(ItemCrewSeat, V(x, (gy0+gy1)/2, fl+0.8), 2.5, "Sit and watch the planet turn", 0)
	}
	// central plaza: holo of the parent world, benches and planters
	py := -HL * 0.45
	b.add(V(-3, py-3, fl), V(3, py+3, fl+0.5), MatMetal, RGB(0.25, 0.25, 0.27))
	b.emissive(V(-2.6, py-2.6, fl+0.5), V(2.6, py+2.6, fl+0.52), MatScreen, RGB(0.3, 0.8, 1))
	b.holo(V(-2.2, py-2.2, fl+1.0), V(2.2, py+2.2, fl+5.4), RGB(0.3, 0.75, 1.0))
	b.light(V(0, py, fl+3), RGB(0.3, 0.75, 1.0).Mul(4), 12, 1.5)
	b.item(ItemMap, V(0, py, fl+1.5), 4.5, "Interactive star map", 0)
	for _, a := range []float64{0, 1, 2, 3} {
		ang := a * math.Pi / 2
		bx, by := math.Cos(ang)*6, py+math.Sin(ang)*6
		if math.Abs(math.Cos(ang)) > 0.5 {
			b.add(V(bx-0.3, by-1.5, fl), V(bx+0.3, by+1.5, fl+0.45), MatWood, RGB(0.35, 0.22, 0.12))
		} else {
			b.add(V(bx-1.5, by-0.3, fl), V(bx+1.5, by+0.3, fl+0.45), MatWood, RGB(0.35, 0.22, 0.12))
		}
		b.item(ItemCrewSeat, V(bx, by, fl+0.8), 1.6, "Sit on the bench", 0)
	}
	for _, d := range [][2]float64{{-6, -6}, {6, -6}, {-6, 6}, {6, 6}} {
		b.plant(d[0], py+d[1], fl, 1.6)
	}
	// planters and benches down the gate half
	for y := 12.0; y < HL-8; y += 24 {
		b.plant(0, y, fl, 2.0)
		b.add(V(-0.3, y-3.5, fl), V(0.3, y-2, fl+0.45), MatWood, RGB(0.35, 0.22, 0.12))
		b.add(V(-0.3, y+2, fl), V(0.3, y+3.5, fl+0.45), MatWood, RGB(0.35, 0.22, 0.12))
	}
	// info kiosks
	for _, y := range []float64{4, -HL + 4} {
		b.add(V(-0.4, y-0.4, fl), V(0.4, y+0.4, fl+1.3), MatPaint, RGB(0.15, 0.15, 0.17))
		for _, sy := range []float64{-1, 1} {
			b.emissive(V(-0.35, y+sy*0.41-0.005, fl+0.5), V(0.35, y+sy*0.41+0.005, fl+1.25), MatScreen, RGB(0.4, 0.85, 1))
		}
		b.item(ItemFleet, V(0, y, fl+1.0), 1.5, "Fleet terminal: call a ship to a gate", 0)
	}
	_ = in
}
