package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

var (
	cHUD    = [3]uint8{120, 220, 255}
	cDim    = [3]uint8{80, 130, 150}
	cWarn   = [3]uint8{255, 180, 70}
	cTarget = [3]uint8{255, 210, 90}
	cWhite  = [3]uint8{235, 240, 245}
	cGood   = [3]uint8{120, 255, 160}
	cBad    = [3]uint8{255, 90, 80}
	cPanel  = [3]uint8{4, 12, 22}
	cLabel  = [3]uint8{170, 200, 215}
	cCity   = [3]uint8{255, 200, 120}
)

func commas(v float64) string {
	s := fmt.Sprintf("%.0f", math.Abs(v))
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if v < 0 {
		return "-" + b.String()
	}
	return b.String()
}

func fmtDist(km float64) string {
	a := math.Abs(km)
	switch {
	case a < 1:
		return fmt.Sprintf("%.0f m", km*1000)
	case a < 100:
		return fmt.Sprintf("%.2f km", km)
	case a < 2e7:
		return commas(km) + " km"
	case a < 0.05*LY:
		return fmt.Sprintf("%.3f AU", km/AU)
	default:
		return fmt.Sprintf("%.2f ly", km/LY)
	}
}

func fmtSpeed(kms float64) string {
	a := math.Abs(kms)
	switch {
	case a < 1:
		return fmt.Sprintf("%.0f m/s", kms*1000)
	case a < 1000:
		return fmt.Sprintf("%.2f km/s", kms)
	case a < 0.01*CLight:
		return commas(kms) + " km/s"
	case a < 10*CLight:
		return fmt.Sprintf("%.3f c", kms/CLight)
	default:
		return commas(kms/CLight) + " c"
	}
}

func fmtDur(s float64) string {
	if math.IsInf(s, 0) || math.IsNaN(s) || s > 1e12 {
		return "—"
	}
	switch {
	case s < 60:
		return fmt.Sprintf("%.0fs", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", int(s)/60, int(s)%60)
	case s < 86400:
		return fmt.Sprintf("%dh %02dm", int(s)/3600, (int(s)%3600)/60)
	case s < 86400*365.25:
		return fmt.Sprintf("%dd %dh", int(s/86400), (int(s)%86400)/3600)
	default:
		return fmt.Sprintf("%.1f years", s/(86400*365.25))
	}
}

func (g *Game) toCell(px, py float64) (int, int) {
	return int(math.Floor(px * float64(g.T.Cols) / float64(g.R.W))), int(math.Floor(py * float64(g.T.Rows) / float64(g.R.H)))
}

func bar(f float64, n int) string {
	f = clamp(f, 0, 1)
	k := int(math.Round(f * float64(n)))
	return strings.Repeat("█", k) + strings.Repeat("░", n-k)
}

func (g *Game) panel(x, y int, lines []string, cols [][3]uint8) {
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	ov := g.Ov
	ov.Fill(x, y, x+w+2, y+len(lines), cPanel)
	for i, l := range lines {
		c := cHUD
		if i < len(cols) && cols[i] != ([3]uint8{}) {
			c = cols[i]
		}
		ov.Text(x+1, y+i, l, c)
	}
}

func (g *Game) drawHUD() {
	if Post.NoHUD {
		return
	}
	if g.Foot != nil {
		g.drawFootHUD()
		return
	}
	ov := g.Ov
	r := g.R
	s := g.Ship
	W, H := g.T.Cols, g.T.Rows
	if g.MapOpen {
		g.drawMapLabels()
	} else if !g.HelpOpen && !g.NavOpen {
		g.drawLabels()
		g.drawTargetMarker()
	}
	if !g.MapOpen {
		// crosshair / boresight
		var bx, by float64
		if g.Cam == CamCockpit {
			bx, by = r.cx, r.cy
		} else {
			x, y, _, ok := r.project(s.Pos().Add(s.Q.Fwd().Mul(1e5)).Sub(r.CamPos))
			bx, by = x, y
			if !ok {
				bx, by = -100, -100
			}
		}
		cx, cy := g.toCell(bx, by)
		ov.Set(cx, cy, '+', cHUD)
		ov.Set(cx-2, cy, '─', cDim)
		ov.Set(cx+2, cy, '─', cDim)
		// prograde marker (velocity relative to the local reference frame)
		v := s.RelVel.Sub(s.frameVel())
		if s.QS == QIdle && v.Len() > 0.0005 {
			if x, y, _, ok := r.project(v.Norm().Mul(1e6)); ok {
				px, py := g.toCell(x, y)
				if px >= 0 && py >= 0 && px < W && py < H {
					ov.Set(px, py, '⊕', cGood)
				}
			}
			if x, y, _, ok := r.project(v.Norm().Mul(-1e6)); ok {
				px, py := g.toCell(x, y)
				if px >= 0 && py >= 0 && px < W && py < H {
					ov.Set(px, py, '⊗', cWarn)
				}
			}
		}
		if g.Cam == CamCockpit {
			g.drawCockpitFrame()
		}
	}
	g.Land = g.landingInfo()
	if g.Land.ok && !g.MapOpen && !g.HelpOpen && !g.NavOpen {
		g.drawLandingHUD(g.Land)
	}
	g.drawPanels()
	if !g.MapOpen && !g.HelpOpen && !g.NavOpen {
		g.drawDockHUD()
		g.drawLanderHUD()
		if g.Ship.Docked != nil {
			sd := g.Ship.Docked
			txt := fmt.Sprintf("DOCKED  %s · gate %s     G undock   Y leave seat", sd.Body.Name, sd.Ports[g.Ship.DockPort].Name)
			x := g.T.Cols/2 - len([]rune(txt))/2
			ov.Fill(x-1, g.T.Rows-12, x+len([]rune(txt))+1, g.T.Rows-11, cPanel)
			ov.Text(x, g.T.Rows-12, txt, cGood)
		}
	}
	g.drawMessages()
	if g.MouseFlight {
		ov.Set(g.MX, g.MY, '◎', cTarget)
		ov.Set(W/2, H/2, '·', cDim)
	}
	if g.NavOpen {
		g.drawNav()
	}
	if g.HelpOpen {
		g.drawHelp()
	}
}

func (g *Game) drawCockpitFrame() {
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	frame := [3]uint8{40, 46, 52}
	// canopy struts
	for y := 0; y < H; y++ {
		x := int(float64(y) * 0.18)
		if y > H*2/3 {
			continue
		}
		ov.SetBG(x, y, frame)
		ov.SetBG(W-1-x, y, frame)
	}
	// dashboard
	for x := 0; x < W; x++ {
		d := math.Abs(float64(x)-float64(W)/2) / (float64(W) / 2)
		top := H - 2 - int((1-d*d)*2)
		for y := top; y < H; y++ {
			ov.SetBG(x, y, [3]uint8{14, 16, 19})
		}
	}
}

func (g *Game) drawLabels() {
	r := g.R
	ov := g.Ov
	s := g.Ship
	type lab struct {
		b    *Body
		pi   ProjInfo
		prio float64
	}
	var labs []lab
	for b, pi := range r.Proj {
		if !pi.On || pi.Hidden || b == g.Target {
			continue
		}
		prio := 0.0
		switch {
		case pi.RadPx >= 1:
			prio = 10 + math.Log10(pi.RadPx+1)
		case b.Kind == KStation && pi.Dist < 3000:
			prio = 8
		case b.Kind == KStar && b.Sys != s.Sys:
			if pi.Mag > 4 {
				continue
			}
			prio = 3 - pi.Mag*0.3
		case pi.Mag < 5:
			prio = 5 - pi.Mag*0.4
		default:
			continue
		}
		labs = append(labs, lab{b, pi, prio})
	}
	sort.Slice(labs, func(i, j int) bool { return labs[i].prio > labs[j].prio })
	for _, l := range labs {
		x, y := g.toCell(l.pi.X, l.pi.Y)
		name := l.b.Name
		if l.pi.RadPx > 3 {
			// label below the disc
			_, yb := g.toCell(l.pi.X, l.pi.Y+l.pi.RadPx/r.Aspect)
			y = yb + 1
			x -= len(name) / 2
			if y >= g.T.Rows-1 {
				_, yt := g.toCell(l.pi.X, l.pi.Y)
				y = yt
			}
		} else {
			x += 2
		}
		if !g.free(x-1, y, len(name)+2) {
			continue
		}
		c := cLabel
		if l.b.Kind == KStar {
			c = [3]uint8{255, 230, 170}
		}
		ov.Text(x, y, name, c)
	}
	g.drawCityLabels()
}

func (g *Game) free(x, y, n int) bool {
	for i := 0; i < n; i++ {
		if g.Ov.Used(x+i, y) {
			return false
		}
	}
	return true
}

func (g *Game) drawCityLabels() {
	s := g.Ship
	r := g.R
	if s.Sys != g.U.Sol {
		return
	}
	earth := g.U.Find("Earth")
	pi, ok := r.Proj[earth]
	if !ok || pi.RadPx < 40 {
		return
	}
	cam := r.CamPos
	alt := cam.Sub(earth.Pos).Len() - earth.Radius
	maxN := 8
	minPop := 6.0
	if alt < 8000 {
		maxN, minPop = 14, 3
	}
	if alt < 1500 {
		maxN, minPop = 22, 0.5
	}
	if alt < 300 {
		maxN, minPop = 30, 0
	}
	type cl struct {
		b    *Body
		x, y float64
		dist float64
	}
	var list []cl
	for _, b := range earth.Children {
		if b.Kind != KCity || b.Pop < minPop {
			continue
		}
		n := b.Pos.Sub(earth.Pos).Norm()
		v := b.Pos.Sub(cam)
		if n.Dot(v) > 0 { // behind the horizon
			continue
		}
		x, y, z, ok := r.project(v)
		if !ok || x < 0 || y < 0 || x >= float64(r.W) || y >= float64(r.H) {
			continue
		}
		ix, iy := int(x), int(y)
		if r.Depth[iy*r.W+ix] < z*0.995 {
			continue
		}
		list = append(list, cl{b, x, y, v.Len()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].b.Pop > list[j].b.Pop })
	shown := 0
	for _, c := range list {
		if shown >= maxN {
			break
		}
		x, y := g.toCell(c.x, c.y)
		txt := "• " + c.b.Name
		if c.b == g.Target {
			continue
		}
		if !g.free(x-1, y, len([]rune(txt))+1) {
			continue
		}
		g.Ov.Text(x, y, txt, cCity)
		shown++
	}
}

func (g *Game) drawTargetMarker() {
	t := g.Target
	if t == nil {
		return
	}
	r := g.R
	s := g.Ship
	ov := g.Ov
	W, H := g.T.Cols, g.T.Rows
	tp := g.targetPos(t, s)
	v := tp.Sub(r.CamPos)
	dist := tp.Sub(s.Pos()).Len()
	if t.Sys != s.Sys {
		v = t.Abs().Sub(r.Sys.Pos.Add(r.CamPos))
		dist = v.Len()
	}
	x, y, _, ok := r.project(v)
	label := fmt.Sprintf("%s  %s", t.Name, fmtDist(dist))
	if ok && x >= 0 && y >= 0 && x < float64(r.W) && y < float64(r.H) {
		rad := 0.0
		if t.Kind != KCity && t.Radius > 0 {
			rad = math.Tan(math.Asin(clamp(t.Radius/max(dist, 1e-9), 0, 1))) * r.scale
		}
		cx, cy := g.toCell(x, y)
		radC := rad * float64(W) / float64(r.W) // radius in cells
		hr := int(max(2, radC+1))
		vr := int(max(1, (radC+1)/cellAspect))
		if hr > W/2 {
			// target fills the screen: just label it
			ov.Text(cx-len([]rune(label))/2, cy+2, label, cTarget)
			return
		}
		ov.Set(cx-hr, cy-vr, '┌', cTarget)
		ov.Set(cx+hr, cy-vr, '┐', cTarget)
		ov.Set(cx-hr, cy+vr, '└', cTarget)
		ov.Set(cx+hr, cy+vr, '┘', cTarget)
		if rad < 1.5 {
			ov.Set(cx, cy, '◇', cTarget)
		}
		ly := cy + vr + 1
		if ly >= H-1 {
			ly = cy - vr - 1
		}
		ov.Text(cx-len([]rune(label))/2, ly, label, cTarget)
		return
	}
	// off-screen arrow on the screen edge
	dx := v.Dot(r.R)
	dy := v.Dot(r.Up)
	ang := math.Atan2(dy, dx)
	ex := float64(W)/2 + math.Cos(ang)*float64(W)*0.46
	ey := float64(H)/2 - math.Sin(ang)*float64(H)*0.42
	arrows := []rune{'→', '↗', '↑', '↖', '←', '↙', '↓', '↘'}
	ai := int(math.Round(ang/(math.Pi/4))+8) % 8
	ix, iy := int(ex), int(ey)
	ov.Set(ix, iy, arrows[ai], cTarget)
	lx := ix + 2
	if ix > W/2 {
		lx = ix - len([]rune(label)) - 1
	}
	ov.Text(lx, iy, label, cTarget)
}

func (g *Game) drawPanels() {
	s := g.Ship
	W, H := g.T.Cols, g.T.Rows
	// --- ship status (top-left)
	mode := "SCM"
	mc := cHUD
	if s.NavMode {
		mode = "NAV"
	}
	switch {
	case s.Landed:
		mode, mc = "LANDED", cGood
	case s.QS == QSpool && s.QJump:
		mode, mc = "FOLD CHARGING", cWarn
	case s.QS == QSpool:
		mode, mc = "QT SPOOLING", cWarn
	case s.QS == QTravel && s.QJump:
		mode, mc = "FOLD JUMP", cWarn
	case s.QS == QTravel:
		mode, mc = "QUANTUM", cWarn
	}
	fa := "COUPLED"
	if !s.Coupled {
		fa = "DECOUPLED"
	}
	spd := s.RelVel.Sub(s.frameVel()).Len()
	if s.QS == QTravel {
		spd = s.QV
	}
	thr := fmt.Sprintf("THR %s %4.0f%%", bar(math.Abs(s.Throttle), 10), s.Throttle*100)
	if !s.Coupled {
		thr = "THR (direct thrust)"
	}
	boost := ""
	if s.Boosting {
		boost = "  BOOST"
	}
	ys := s.Subs
	relTo := fmt.Sprintf("%s rel. %s", fmtSpeed(s.RelVel.Len()), s.Ref.Name)
	if s.Heat > 0.15 {
		relTo = fmt.Sprintf("RE-ENTRY HEAT %3.0f%%", min(s.Heat, 1)*100)
	}
	lines := []string{
		fmt.Sprintf("%s  ·  %s", strings.ToUpper(s.Spec.Name), s.Spec.Class),
		fmt.Sprintf("MODE %-14s FA %s", mode, fa),
		fmt.Sprintf("SPD  %-14s G %4.1f%s", fmtSpeed(spd), s.Gs, boost),
		relTo,
		thr,
		fmt.Sprintf("QT   %s %5.1f%%  HULL %3.0f%%", bar(s.Fuel/100, 8), s.Fuel, s.Hull),
		fmt.Sprintf("H₂   %s %5.1f%%  Δv %s", bar(ys.H2/ys.Spec.H2Cap, 8), ys.H2/ys.Spec.H2Cap*100, fmtSpeed(s.DeltaV())),
		fmt.Sprintf("PWR  %-8s BATT %3.0f%%", fmtMW(ys.Gen), ys.Batt/ys.Spec.BattMWh*100),
	}
	cols := [][3]uint8{cWhite, mc, {}, cDim, {}, {}, {}, {}}
	if ys.H2 < ys.Spec.H2Cap*0.15 {
		cols[6] = cWarn
	}
	switch {
	case len(ys.Warnings) > 0:
		lines = append(lines, "▲ WARNING: "+ys.Warnings[0]+"  (Z)")
		cols = append(cols, cWarn)
	case len(ys.Cautions) > 0:
		lines = append(lines, "● CAUTION: "+ys.Cautions[0]+"  (Z)")
		cols = append(cols, [3]uint8{255, 190, 80})
	}
	if s.Heat > 0.15 {
		cols[3] = cWarn
	}
	if s.Fuel < 15 {
		cols[5] = cWarn
	}
	g.panel(0, 0, lines, cols)

	// --- time (top-right)
	t := unixFromSimTime(g.SimT)
	warp := "×" + fmtWarp(g.Warp())
	if g.Paused {
		warp = "PAUSED"
	}
	tl := []string{
		t.Format("2006-01-02 15:04:05") + " UTC",
		fmt.Sprintf("TIME %-7s %3.0f fps", warp, g.fps),
		fmt.Sprintf("CAM %-8s FOV %3.0f°", camNames[g.Cam], fovLevels[g.FOVIdx]),
	}
	w := 0
	for _, l := range tl {
		w = max(w, len([]rune(l)))
	}
	tc := [][3]uint8{cWhite, {}, cDim}
	if g.Warp() > 1 {
		tc[1] = cWarn
	}
	g.panel(W-w-2, 0, tl, tc)

	// --- location (bottom-left)
	ref := s.Ref
	var loc []string
	loc = append(loc, fmt.Sprintf("SYSTEM %s", s.Sys.Name))
	if ref.Kind == KStar {
		d := s.Rel.Len()
		loc = append(loc, fmt.Sprintf("%s  %s from %s", "HELIOCENTRIC", fmtDist(d), ref.Name))
		if s.Sys != g.U.Sol {
			loc = append(loc, fmt.Sprintf("Sol is %.2f ly away", s.Sys.Pos.Add(s.Pos()).Len()/LY))
		}
	} else {
		alt := s.Altitude()
		gl := ref.GM / s.Rel.Len2() * 1000 / 9.80665
		loc = append(loc, fmt.Sprintf("NEAR %s  ALT %s", ref.Name, fmtDist(alt)))
		extra := fmt.Sprintf("GRAV %.2f g", gl)
		if ref.Atmo != nil && alt < ref.Atmo.H {
			p := math.Exp(-alt / ref.Atmo.HR)
			extra += fmt.Sprintf("  ATMO %.0f%%", p*100)
		}
		if ref.Kind != KStation {
			// orbital speed for a circular orbit at this altitude
			vc := math.Sqrt(ref.GM / s.Rel.Len())
			extra += "  V(orb) " + fmtSpeed(vc)
		}
		loc = append(loc, extra)
		if ref.Surf == SEarth {
			ll := ref.WorldToLocal(s.Rel).Norm()
			la, lo := latLonOf(ll)
			loc = append(loc, fmt.Sprintf("POS %.2f°%s %.2f°%s", math.Abs(la), map[bool]string{true: "N", false: "S"}[la >= 0], math.Abs(lo), map[bool]string{true: "E", false: "W"}[lo >= 0]))
		}
	}
	g.panel(0, H-len(loc), loc, [][3]uint8{cDim})

	// --- target (bottom-right)
	if tg := g.Target; tg != nil {
		tp := g.targetPos(tg, s)
		d := tp.Sub(s.Pos()).Len()
		var tl2 []string
		kind := tg.Kind.String()
		if tg.Desc != "" {
			kind += " · " + tg.Desc
		}
		if len([]rune(kind)) > 46 {
			kind = string([]rune(kind)[:45]) + "…"
		}
		tl2 = append(tl2, "TARGET "+tg.Name, kind)
		closing := 0.0
		if tg.Sys == s.Sys {
			rel := tp.Sub(s.Pos())
			closing = -(tg.Vel.Sub(s.Vel())).Dot(rel.Norm())
		}
		tl2 = append(tl2, fmt.Sprintf("DIST %s  CLOSING %s", fmtDist(d), fmtSpeed(closing)))
		if tg.Radius > 0 && tg.Kind != KStation {
			info := fmt.Sprintf("RADIUS %s", fmtDist(tg.Radius))
			if tg.Gravity > 0 && tg.Kind != KStar {
				info += fmt.Sprintf("  SURF GRAV %.2f g", tg.Gravity)
			}
			tl2 = append(tl2, info)
		}
		if tg.Kind == KCity {
			tl2 = append(tl2, fmt.Sprintf("POP %.1f million", tg.Pop))
		}
		jump := tg.Sys != s.Sys
		var eta float64
		if s.QS == QTravel && s.QTarget == tg {
			eta = (d - s.QOffset) / max(s.QV, 1)
			if s.QJump {
				eta = (d - s.QOffset) / max(s.QV, 1)
			}
			tl2 = append(tl2, fmt.Sprintf("ETA %s  @ %s", fmtDur(eta/max(g.Warp(), 1)), fmtSpeed(s.QV)))
		} else if jump {
			cost := fuelCost(s, d, true)
			tl2 = append(tl2, fmt.Sprintf("FOLD JUMP  fuel %.0f%%  light takes %s", cost, fmtDur(d/CLight)))
		} else {
			vq := s.Spec.QSpeed * CLight
			eta = d / vq
			tl2 = append(tl2, fmt.Sprintf("QT ETA %s @ %.2fc  (light: %s)", fmtDur(eta), s.Spec.QSpeed, fmtDur(d/CLight)))
		}
		w := 0
		for _, l := range tl2 {
			w = max(w, len([]rune(l)))
		}
		g.panel(W-w-2, H-len(tl2), tl2, [][3]uint8{cTarget, cDim})
	}

	// --- quantum spool / travel status (centre)
	if s.QS == QSpool {
		ae := s.alignError(g) / deg
		txt := fmt.Sprintf(" SPOOL %s %3.0f%%   ALIGN %4.1f° ", bar(g.Effects.Spool, 16), g.Effects.Spool*100, ae)
		if s.QJump {
			txt = " FOLD DRIVE" + txt
		}
		x := W/2 - len([]rune(txt))/2
		g.Ov.Fill(x, H/2+3, x+len([]rune(txt)), H/2+4, cPanel)
		g.Ov.Text(x, H/2+3, txt, cWarn)
	}
	if s.QS == QTravel {
		rem := g.targetPos(s.QTarget, s).Sub(s.Pos()).Len() - s.QOffset
		prog := 1 - rem/max(s.QDist0, 1)
		txt := fmt.Sprintf(" %s → %s  %s  %s ", map[bool]string{true: "FOLD", false: "QT"}[s.QJump], s.QTarget.Name, bar(prog, 20), fmtSpeed(s.QV))
		x := W/2 - len([]rune(txt))/2
		g.Ov.Fill(x, H/2+3, x+len([]rune(txt)), H/2+4, cPanel)
		g.Ov.Text(x, H/2+3, txt, cWarn)
	}
}

func (g *Game) drawMessages() {
	W, H := g.T.Cols, g.T.Rows
	y := H - 8
	n := 0
	for i := len(g.Msgs) - 1; i >= 0 && n < 3; i-- {
		m := g.Msgs[i]
		age := g.now - m.t
		if age > 7 {
			continue
		}
		c := cWhite
		if age > 5 {
			k := 1 - (age-5)/2
			c = [3]uint8{uint8(235 * k), uint8(240 * k), uint8(245 * k)}
		}
		x := W/2 - len([]rune(m.text))/2
		g.Ov.Fill(x-1, y, x+len([]rune(m.text))+1, y+1, cPanel)
		g.Ov.Text(x, y, m.text, c)
		y--
		n++
	}
}

func (g *Game) drawNav() {
	W, H := g.T.Cols, g.T.Rows
	ov := g.Ov
	w := min(78, W-4)
	h := min(len(g.navItems)+5, H-4)
	if h < 8 {
		h = min(8, H-2)
	}
	x0 := (W - w) / 2
	y0 := (H - h) / 2
	ov.Fill(x0, y0, x0+w, y0+h, [3]uint8{3, 10, 20})
	title := " NAV COMPUTER "
	ov.Text(x0+2, y0, title, cWhite)
	f := "type to search: " + g.NavFilter + "_"
	ov.Text(x0+2, y0+1, f, cDim)
	listH := h - 4
	start := 0
	if g.NavSel >= listH {
		start = g.NavSel - listH + 1
	}
	s := g.Ship
	for i := 0; i < listH && start+i < len(g.navItems); i++ {
		it := g.navItems[start+i]
		y := y0 + 2 + i
		if it.header {
			ov.Text(x0+2, y, it.label, cDim)
			continue
		}
		b := it.b
		d := g.targetPos(b, s).Sub(s.Pos()).Len()
		name := strings.Repeat("  ", it.depth) + b.Name
		kind := b.Kind.String()
		if b.Kind == KCity {
			kind = b.Desc
		}
		line := fmt.Sprintf("%-34s %-14s %14s", truncate(name, 34), truncate(kind, 14), fmtDist(d))
		c := cLabel
		if b.Kind == KStar {
			c = [3]uint8{255, 230, 170}
		}
		if b.Kind == KCity {
			c = cCity
		}
		if b == g.Target {
			c = cTarget
		}
		if start+i == g.NavSel {
			ov.Fill(x0+1, y, x0+w-1, y+1, [3]uint8{20, 60, 90})
			c = cWhite
		}
		ov.Text(x0+2, y, line, c)
	}
	ov.Text(x0+2, y0+h-1, "↑↓ select · Enter set target · Esc close · then B to jump", cDim)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

var helpLines = []string{
	"FLIGHT",
	"  W / S        throttle up / down (decoupled: thrust fwd/back)",
	"  X            all stop (throttle to zero)",
	"  ↑ ↓ / I K    pitch          ← → / J L   yaw",
	"  Q / E        roll left / right",
	"  A / D        strafe left / right    R / F  strafe up / down",
	"  Space        boost (hold)           V      SCM / NAV speed mode",
	"  U            flight assist coupled / decoupled (Newtonian)",
	"  M            mouse flight (steer toward the pointer)",
	"NAVIGATION",
	"  N            nav computer: search planets, moons, stations, cities, stars",
	"  T / Shift+T  target nearest to crosshair / cycle by distance",
	"  O            auto-align nose to target",
	"  B            engage quantum drive (or fold jump to another star)",
	"  Tab          system map ( + / - zoom,  Y re-centre )",
	"DOCKING & WALKING",
	"  G            near a station: request docking / docking computer on-off",
	"               while docked: undock",
	"               elsewhere: landing computer on-off (Shift+G: always)",
	"  Y            leave the pilot seat and walk around (E on a seat to sit)",
	"  On foot      WASD walk, mouse or arrows/IJKL look, Shift (V) run,",
	"               Space jump, C crouch, E use doors, consoles, trams, terminals",
	"               Fleet terminals at the gates call any of your ships",
	"  Landed       walk out of the airlock onto the planet or moon;",
	"               E by the hatch to climb back aboard",
	"SHIP SYSTEMS",
	"  Z / F4       systems console: power, propulsion, thermal, quantum, nav",
	"               (Tab or 1-6 page, ↑↓ select, ←→ adjust, Enter toggle)",
	"VIEW & TIME",
	"  C            camera: cockpit / chase / orbit",
	"  + / -        zoom (field of view)",
	"  F3           render mode: truecolor / 256 colors / ASCII / mono",
	"  /            window: full pixels or character cells; terminal: pixel density",
	"  F7 / F8 / F9 window: cinema letterbox / film look / hide HUD (photo mode)",
	"  ] / [        time warp faster / slower,  0  real time,  P pause",
	"  ; / F5       sound on / off",
	"  Ctrl + - 0   window only: cell size;  F11 / Alt+Enter fullscreen",
	"  H            this help            Esc Esc   quit",
	"",
	"Fly close to stations to refuel H₂ and quantum fuel. Stars recharge QT fuel.",
	"Tip: pick Earth cities in the nav computer and quantum to them at night.",
	"Landing: X to stop, hold F to descend, watch the RADAR ALT and V/S tapes.",
}

func (g *Game) drawHelp() {
	W, H := g.T.Cols, g.T.Rows
	w := 0
	for _, l := range helpLines {
		w = max(w, len([]rune(l)))
	}
	w += 4
	h := len(helpLines) + 2
	x0 := max(0, (W-w)/2)
	y0 := max(0, (H-h)/2)
	g.Ov.Fill(x0, y0, x0+w, y0+h, [3]uint8{3, 10, 20})
	for i, l := range helpLines {
		c := cLabel
		if l != "" && l[0] != ' ' {
			c = cTarget
		}
		g.Ov.Text(x0+2, y0+1+i, l, c)
	}
}

// ---------------------------------------------------------------------------
// Title UI

var titleArt = []string{
	" ██████ ██      ██     ███████ ██████   █████   ██████ ███████",
	"██      ██      ██     ██      ██   ██ ██   ██ ██      ██     ",
	"██      ██      ██     ███████ ██████  ███████ ██      █████  ",
	"██      ██      ██          ██ ██      ██   ██ ██      ██     ",
	" ██████ ███████ ██     ███████ ██      ██   ██  ██████ ███████",
}

func (g *Game) drawTitleUI() {
	W, H := g.T.Cols, g.T.Rows
	ov := g.Ov
	y := 1
	if W >= 66 {
		for i, l := range titleArt {
			x := (W - len([]rune(l))) / 2
			c := [3]uint8{uint8(140 + i*20), uint8(200 + i*10), 255}
			ov.Text(x, y+i, l, c)
		}
		y += len(titleArt) + 1
	} else {
		ov.Text((W-9)/2, y, "CLI SPACE", cHUD)
		y += 2
	}
	sub := "A real-scale universe, from cockpit to concourse"
	ov.Text((W-len(sub))/2, y, sub, cDim)
	spec := ShipSpecs[g.TitleShip]
	lines := []string{
		fmt.Sprintf("◄  %s  ►", strings.ToUpper(spec.Name)),
		fmt.Sprintf("%s · %s", spec.Class, spec.Maker),
		spec.Desc,
		"",
		fmt.Sprintf("Length %.0f m   Mass %.0f t", spec.Length, spec.Mass),
		fmt.Sprintf("SCM %.0f m/s   NAV %.0f m/s   Accel %.0f m/s² (%.1f g)", spec.SCM, spec.NAV, spec.AccFwd, spec.AccFwd/9.81),
		fmt.Sprintf("Quantum %.2f c   Spool %.0f s   Fold range %.0f ly", spec.QSpeed, spec.QSpool, spec.JumpRange),
	}
	w := 0
	for _, l := range lines {
		w = max(w, len([]rune(l)))
	}
	by := H - len(lines) - len(StartLocs) - 6
	if by < y+2 {
		by = y + 2
	}
	x0 := 2
	ov.Fill(x0, by, x0+w+4, by+len(lines)+1, cPanel)
	for i, l := range lines {
		c := cLabel
		if i == 0 {
			c = cTarget
		}
		ov.Text(x0+2, by+i, l, c)
	}
	// start locations
	ly := by + len(lines) + 2
	ov.Fill(x0, ly-1, x0+w+4, ly+len(StartLocs)+1, cPanel)
	ov.Text(x0+2, ly-1, "START LOCATION  ↑↓", cDim)
	for i, sl := range StartLocs {
		c := cLabel
		pre := "  "
		if i == g.TitleLoc {
			c = cWhite
			pre = "▶ "
			ov.Fill(x0+1, ly+i, x0+w+3, ly+i+1, [3]uint8{20, 60, 90})
		}
		ov.Text(x0+2, ly+i, truncate(pre+sl.Name+" — "+sl.Desc, w+1), c)
	}
	hint := "←→ ship   ↑↓ location   Enter launch   / display   Esc quit"
	ov.Text((W-len([]rune(hint)))/2, H-1, hint, cDim)
}
