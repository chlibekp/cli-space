package main

import (
	"fmt"
	"math"
	"strings"
)

// HUD while walking, and the docking display while flying.

func (g *Game) drawFootHUD() {
	f := g.Foot
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	cx, cy := W/2, H/2
	// crosshair
	board := g.nearHatch(f)
	if f.look >= 0 || board {
		ov.Set(cx, cy, '◦', cGood)
		label := ""
		if board {
			label = "Climb aboard the " + f.Ship.Spec.Name
		} else {
			label = g.itemLabel(f, f.look)
		}
		txt := "E  " + label
		x := cx - len([]rune(txt))/2
		ov.Fill(x-2, cy+2, x+len([]rune(txt))+2, cy+3, cPanel)
		ov.Text(x, cy+2, "E", cTarget)
		ov.Text(x+3, cy+2, label, cWhite)
	} else {
		ov.Set(cx, cy, '·', cLabel)
	}
	// where am I
	place := ""
	sub := ""
	switch {
	case f.Out != nil:
		b := f.Out
		place = b.Name
		lat, lon := latLon(b, f.oLoc)
		alt := (f.oLoc.Len() - b.SurfaceRadius(b.LocalToWorld(f.oLoc))) * 1000
		sub = fmt.Sprintf("%s  %.0f m  %.2f g", fmtLatLon(lat, lon), alt, gravityAt(b, f.oLoc)/9.80665)
		if f.Ship != nil {
			d := localToShip(f.Ship, f.oLoc)
			sub += fmt.Sprintf("  ·  %s %.0f m", f.Ship.Spec.Name, math.Hypot(d.X, d.Y))
		}
	case f.Ship != nil:
		place = f.Ship.Spec.Name
		switch {
		case f.Ship.Docked != nil:
			sub = fmt.Sprintf("Docked at %s, gate %s", f.Ship.Docked.Body.Name, f.Ship.Docked.Ports[f.Ship.DockPort].Name)
		case f.Ship.Landed:
			sub = "Landed on " + f.Ship.Ref.Name
		case f.Ship.QS == QTravel:
			sub = "In quantum travel"
		default:
			sub = fmt.Sprintf("Flying unattended near %s, %.0f m/s", f.Ship.Ref.Name, f.Ship.RelVel.Sub(f.Ship.frameVel()).Len()*1000)
		}
	case f.St != nil:
		place = f.St.Body.Name
		sub = fmt.Sprintf("%s · orbiting %s", f.St.Body.Desc, f.St.Body.Parent.Name)
	}
	zone := f.lastZone
	lines := []string{strings.ToUpper(place), sub}
	if zone != "" {
		lines = append([]string{zone}, lines...)
	}
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	ov.Fill(0, 0, w+3, len(lines), cPanel)
	for i, l := range lines {
		c := cLabel
		if i == 0 {
			c = cTarget
		}
		ov.Text(1, i, l, c)
	}
	// clock
	t := unixFromSimTime(g.SimT).Format("2006-01-02 15:04:05 UTC")
	ov.Fill(W-len(t)-2, 0, W, 1, cPanel)
	ov.Text(W-len(t)-1, 0, t, cLabel)
	if g.Warp() > 1 {
		ws := "TIME ×" + fmtWarp(g.Warp())
		ov.Fill(W-len(ws)-2, 1, W, 2, cPanel)
		ov.Text(W-len(ws)-1, 1, ws, cWarn)
	}
	// controls
	hint := "WASD move  mouse/arrows look  Shift run  Space jump  C crouch  E use  H help"
	if !g.T.CanNative {
		hint = "WASD move  arrows/IJKL look  V run  Space jump  C crouch  E use  H help"
	}
	ov.Fill(0, H-1, len(hint)+2, H, cPanel)
	ov.Text(1, H-1, hint, cDim)
	g.drawMessages()
	if f.Menu == 1 {
		g.drawFleetMenu()
	}
	if g.NavOpen {
		g.drawNav()
	}
	if g.HelpOpen {
		g.drawHelp()
	}
}

func (g *Game) drawFleetMenu() {
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	f := g.Foot
	lines := []string{"FLEET TERMINAL", "Press a number to bring that ship to a free gate here. Esc closes.", ""}
	for i, s := range g.Fleet {
		where := ""
		switch {
		case s.Docked != nil:
			where = fmt.Sprintf("%s, gate %s", s.Docked.Body.Name, s.Docked.Ports[s.DockPort].Name)
		case s.Landed:
			where = "landed on " + s.Ref.Name
		case s.Ref != nil:
			where = "in flight near " + s.Ref.Name
		default:
			where = "in storage"
		}
		lines = append(lines, fmt.Sprintf("%d  %-12s %-20s %4.0f m   %s", i+1, s.Spec.Name, s.Spec.Class, s.Spec.Length, where))
	}
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	x0 := (W - w) / 2
	y0 := (H - len(lines)) / 2
	ov.Fill(x0-2, y0-1, x0+w+2, y0+len(lines)+1, [3]uint8{6, 18, 32})
	for i, l := range lines {
		c := cLabel
		switch {
		case i == 0:
			c = cTarget
		case i == 1:
			c = cDim
		case i >= 3 && g.Fleet[i-3].Docked == f.St && f.St != nil:
			c = cGood
		}
		ov.Text(x0, y0+i, l, c)
	}
}

// drawDockHUD shows the berth marker and approach data while cleared to dock.
func (g *Game) drawDockHUD() {
	s := g.Ship
	if s.DockReq == nil || s.dockSt == nil {
		return
	}
	r := g.R
	ov := g.Ov
	b := s.dockSt.Body
	p := s.DockReq
	world := b.Pos.Add(b.Q.Rotate(p.Pos.Mul(0.001)))
	appr := b.Pos.Add(b.Q.Rotate(p.Pos.Add(p.Out.Mul(60)).Mul(0.001)))
	dist, align, closing, _ := g.dockGuidance(s)
	if x, y, _, ok := r.project(world.Sub(r.CamPos)); ok {
		cx, cy := g.toCell(x, y)
		ov.Set(cx-2, cy, '[', cGood)
		ov.Set(cx+2, cy, ']', cGood)
		ov.Set(cx, cy, '◆', cGood)
		ov.Text(cx-3, cy+1, "GATE "+p.Name, cGood)
	}
	if x, y, _, ok := r.project(appr.Sub(r.CamPos)); ok {
		cx, cy := g.toCell(x, y)
		ov.Set(cx, cy, '◇', cDim)
	}
	W, H := g.T.Cols, g.T.Rows
	mode := "MANUAL — line up and touch the collar below 3 m/s"
	if s.AutoDock {
		mode = "DOCKING COMPUTER — hands off the controls"
		if s.dockPhase == 1 {
			mode = "DOCKING COMPUTER — final approach"
		}
	}
	ac := cGood
	if align > 12*deg {
		ac = cWarn
	}
	lines := []string{
		fmt.Sprintf("DOCKING  %s  GATE %s", strings.ToUpper(b.Name), p.Name),
		mode,
		fmt.Sprintf("RANGE %s   CLOSING %+.1f m/s", fmtDist(dist/1000), closing),
		fmt.Sprintf("ALIGNMENT %.1f°", align/deg),
		"G: docking computer on/off",
	}
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	x0 := W/2 - w/2
	y0 := H - 14
	ov.Fill(x0-1, y0, x0+w+1, y0+len(lines), cPanel)
	for i, l := range lines {
		c := cLabel
		if i == 0 {
			c = cTarget
		}
		if i == 3 {
			c = ac
		}
		ov.Text(x0, y0+i, l, c)
	}
	_ = math.Pi
}
