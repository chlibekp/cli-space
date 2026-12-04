package main

import (
	"fmt"
	"math"
)

// Physical buttons on interior walls: aim at one and press E.
//
// Ships get a control panel in the cockpit or bridge (power, lights, red
// alert, docking, door locks, airlock) and a panel beside every bulkhead door
// (room lights and the door lock). The airlock has its own cycle button.

const ItemButton = 100

const (
	BtnPower = iota
	BtnLights
	BtnAlert
	BtnDock
	BtnLockAll
	BtnAirlock
	BtnDoorLock
)

var btnNames = [...]string{"POWER", "LIGHTS", "ALERT", "DOCK", "LOCKS", "AIRLOCK", "LOCK"}

type Button struct {
	Act  int
	Box  int // the lit button cap
	Door int // BtnDoorLock: which door
}

// Interior lighting state driven by the buttons.
type ifx struct {
	Buttons   []Button
	PowerOff  bool
	LightMode int // 0 normal, 1 dimmed, 2 off (emergency lighting)
	Alert     bool
	alertT    float64
}

// lighting returns multipliers for baked light, lamps and screens at time t.
func (in *Interior) lighting(t float64) (light Col, lamp, screen float64) {
	light, lamp, screen = RGB(1, 1, 1), 1, 1
	mode := in.LightMode
	if in.PowerOff {
		mode = 2
		screen = 0.04
	}
	switch mode {
	case 1:
		light, lamp = RGB(0.33, 0.32, 0.3), 0.35
	case 2:
		light, lamp = RGB(0.05, 0.012, 0.01), 0.02
	}
	if in.Alert {
		p := 0.5 + 0.5*math.Sin(t*4.2)
		p = p * p
		light = light.MulC(RGB(0.45, 0.12, 0.1)).Add(RGB(0.5, 0.03, 0.02).Mul(p))
		lamp *= 0.06
	}
	return
}

// buttonPanel mounts a row of buttons on a wall. c is the panel centre on the
// wall surface, n the wall normal (into the room), r the direction along the
// row.
func (b *IB) buttonPanel(c, n, r Vec3, acts []int, door int) {
	in := b.in
	up := V(0, 0, 1)
	w := 0.11*float64(len(acts)) + 0.04
	half := r.Mul(w / 2).Add(up.Mul(0.09))
	b.add(c.Sub(half), c.Add(half).Add(n.Mul(0.025)), MatPaint, RGB(0.07, 0.075, 0.08))
	b.last().Flags |= FNoShadow
	for k, a := range acts {
		p := c.Add(r.Mul(-w/2 + 0.075 + 0.11*float64(k))).Add(n.Mul(0.025)).Sub(up.Mul(0.015))
		lo := p.Sub(r.Mul(0.028)).Sub(up.Mul(0.028))
		hi := p.Add(r.Mul(0.028)).Add(up.Mul(0.028)).Add(n.Mul(0.018))
		i := b.emissive(lo, hi, MatLight, RGB(0.2, 0.8, 0.3))
		b.in.Boxes[i].Flags |= FNoCollide
		in.Buttons = append(in.Buttons, Button{Act: a, Box: i, Door: door})
		b.item(ItemButton, p.Add(n.Mul(0.02)), 0.05, btnNames[a], len(in.Buttons)-1)
		// tiny legend above the cap
		b.sign(p.Add(up.Mul(0.058)), n, btnNames[a], 0.016, RGB(0.8, 0.85, 0.9))
	}
}

// addShipButtons places the ship's panels; called before the BVH is built.
func (b *IB) addShipButtons(rooms []placed, fl float64, airC Vec3, airN Vec3) {
	in := b.in
	// cockpit / bridge: starboard wall, below the windows
	r0 := rooms[0]
	cy := (r0.lo.Y + r0.hi.Y) / 2
	if r0.s.Kind == SecBridge || r0.s.Kind == SecCockpit {
		cy = r0.lo.Y + min(1.2, (r0.hi.Y-r0.lo.Y)*0.3)
	}
	b.buttonPanel(V(r0.hi.X, cy, fl+0.95), V(-1, 0, 0), V(0, 1, 0),
		[]int{BtnPower, BtnLights, BtnAlert, BtnDock, BtnLockAll, BtnAirlock}, -1)
	// beside each bulkhead door, both sides
	for i := 0; i+1 < len(rooms); i++ {
		y := rooms[i].lo.Y
		di := -1
		for k, d := range in.Doors {
			bx := in.Boxes[d.Box]
			if !d.Airlock && bx.Min.Y <= y+0.01 && bx.Max.Y >= y-wallT-0.01 && bx.Min.X < 0.5 && bx.Max.X > -0.5 {
				di = k
			}
		}
		if di < 0 {
			continue
		}
		if x := min(1.25, rooms[i].hi.X-0.25); x > 1.05 {
			b.buttonPanel(V(x, y, fl+1.3), V(0, 1, 0), V(-1, 0, 0), []int{BtnLights, BtnDoorLock}, di)
		}
		if x := min(1.25, rooms[i+1].hi.X-0.25); x > 1.05 {
			b.buttonPanel(V(x, y-wallT, fl+1.3), V(0, -1, 0), V(1, 0, 0), []int{BtnLights, BtnDoorLock}, di)
		}
	}
	// airlock cycle, inside the chamber
	b.buttonPanel(airC, airN, V(1, 0, 0), []int{BtnAirlock}, -1)
}

// refreshButtons colours the caps by state.
func (in *Interior) refreshButtons(t float64) {
	for _, bt := range in.Buttons {
		c := RGB(0.1, 0.9, 0.3)
		switch bt.Act {
		case BtnPower:
			if in.PowerOff {
				c = RGB(1, 0.12, 0.05)
			}
		case BtnLights:
			c = [3]Col{RGB(1, 0.95, 0.8), RGB(0.6, 0.45, 0.15), RGB(0.25, 0.08, 0.04)}[in.LightMode]
		case BtnAlert:
			c = RGB(0.25, 0.04, 0.03)
			if in.Alert && math.Sin(t*8) > 0 {
				c = RGB(1.6, 0.1, 0.05)
			}
		case BtnDock:
			c = RGB(0.2, 0.7, 1)
		case BtnLockAll:
			c = RGB(0.1, 0.9, 0.3)
			for _, d := range in.Doors {
				if d.Locked && !d.Airlock {
					c = RGB(1, 0.15, 0.05)
				}
			}
		case BtnAirlock:
			c = RGB(1, 0.55, 0.1)
		case BtnDoorLock:
			if bt.Door >= 0 && in.Doors[bt.Door].Locked {
				c = RGB(1, 0.15, 0.05)
			}
		}
		if in.PowerOff && bt.Act != BtnPower {
			c = c.Mul(0.12)
		}
		in.Boxes[bt.Box].Emit = c
	}
}

func (g *Game) buttonLabel(in *Interior, bt Button) string {
	switch bt.Act {
	case BtnPower:
		if in.PowerOff {
			return "Power: OFF — switch ship power on"
		}
		return "Power: ON — switch ship power off"
	case BtnLights:
		return []string{"Lights: on — dim them", "Lights: dimmed — switch off", "Lights: off — switch on"}[in.LightMode]
	case BtnAlert:
		if in.Alert {
			return "Red alert: ON — stand down"
		}
		return "Red alert — sound general quarters"
	case BtnDock:
		return "Docking: request clearance / docking computer / undock"
	case BtnLockAll:
		return "Lock or unlock all interior doors"
	case BtnAirlock:
		return "Cycle the outer airlock door"
	case BtnDoorLock:
		if bt.Door >= 0 && in.Doors[bt.Door].Locked {
			return "Door: LOCKED — unlock"
		}
		return "Door: unlocked — lock"
	}
	return ""
}

func (g *Game) pressButton(f *Foot, bt Button) {
	in := f.Host
	if in.PowerOff && bt.Act != BtnPower {
		g.Msg("No power. Press POWER on the cockpit panel.")
		g.Sfx(sfxClick, 0.5)
		return
	}
	g.Sfx(sfxToggleOn, 0.8)
	switch bt.Act {
	case BtnPower:
		in.PowerOff = !in.PowerOff
		if in.PowerOff {
			g.Sfx(sfxToggleOff, 1)
			g.Msg("Ship power OFF. Reactor idling, flight systems offline.")
		} else {
			g.Sfx(sfxEngage, 0.8)
			g.Msg("Ship power ON. All systems online.")
		}
	case BtnLights:
		in.LightMode = (in.LightMode + 1) % 3
		g.Msg([]string{"Lights on", "Lights dimmed", "Lights off: emergency lighting"}[in.LightMode])
	case BtnAlert:
		in.Alert = !in.Alert
		if in.Alert {
			g.Msg("RED ALERT. All hands to stations.")
		} else {
			g.Msg("Standing down from red alert.")
		}
	case BtnDock:
		if f.Ship == nil || f.Ship != g.Ship {
			g.Msg("Docking control is only linked to your active ship.")
			return
		}
		g.RequestDock()
	case BtnLockAll:
		lock := true
		for _, d := range in.Doors {
			if d.Locked && !d.Airlock {
				lock = false
			}
		}
		for _, d := range in.Doors {
			if !d.Airlock {
				d.Locked = lock
				d.Lock = "Locked from the cockpit"
			}
		}
		if lock {
			g.Msg("All interior doors locked.")
		} else {
			g.Msg("All interior doors unlocked.")
		}
	case BtnAirlock:
		if f.Ship == nil || (f.Ship.Docked == nil && !canGoOutside(f.Ship)) {
			g.Msg("Outer door stays sealed: there is vacuum outside.")
			g.Sfx(sfxWarn, 0.5)
			return
		}
		for _, d := range in.Doors {
			if d.Airlock {
				d.Locked = !d.Locked
				if d.Locked {
					d.Lock = "Outer door cycled shut"
					g.Msg("Airlock cycling: outer door sealed.")
				} else {
					g.Msg("Airlock equalised: outer door released.")
				}
			}
		}
	case BtnDoorLock:
		d := in.Doors[bt.Door]
		d.Locked = !d.Locked
		d.Lock = "Locked from the door panel"
		if d.Locked {
			g.Msg(fmt.Sprintf("Door to %s locked.", d.Name))
		} else {
			g.Msg(fmt.Sprintf("Door to %s unlocked.", d.Name))
		}
	}
}

// updateShipFX runs the klaxon and button lights for the ship you are on.
func (g *Game) updateShipFX(dt float64) {
	var in *Interior
	if g.Foot != nil {
		in = g.Foot.Host
	} else if g.Ship != nil && g.Ship.ints != nil {
		in = g.Ship.ints
	}
	if in == nil {
		return
	}
	in.refreshButtons(g.now)
	if in.Alert && !in.PowerOff {
		in.alertT -= dt
		if in.alertT <= 0 {
			in.alertT = 1.6
			g.Sfx(sfxWarn, 0.35)
		}
	}
}
