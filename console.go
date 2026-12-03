package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// Systems console: a full-screen multi-function display with six pages.

const (
	PgOverview = iota
	PgPower
	PgPropulsion
	PgThermal
	PgQuantum
	PgNav
	numPages
)

var pageNames = [numPages]string{"OVERVIEW", "POWER", "PROPULSION", "THERMAL", "QUANTUM", "NAVIGATION"}
var pageShort = [numPages]string{"OVR", "PWR", "PROP", "THERM", "QT", "NAV"}

type Console struct {
	Open bool
	Page int
	Sel  [numPages]int
}

// control is one adjustable line in a page's configuration list.
type control struct {
	label string
	value string
	col   [3]uint8
	adj   func(dir int) // left/right
	act   func()        // enter
	help  string
	sep   bool // a section header
}

// ---------------------------------------------------------------------------
// input

func (g *Game) consoleKey(ev Event) bool {
	c := &g.Con
	k := ev.Key
	ctl := g.controls(c.Page)
	if !ev.Repeat || k == "up" || k == "down" {
		switch k {
		case "tab", "1", "2", "3", "4", "5", "6", "up", "down":
			g.Sfx(sfxClick, 1)
		case "left", "-", "_":
			g.Sfx(sfxToggleOff, 1)
		case "right", "+", "=", "enter", "space":
			g.Sfx(sfxToggleOn, 1)
		case "z", "Z", "f4", "esc":
			g.Sfx(sfxClose, 1)
		}
	}
	move := func(d int) {
		if len(ctl) == 0 {
			return
		}
		i := c.Sel[c.Page]
		for n := 0; n < len(ctl); n++ {
			i = (i + d + len(ctl)) % len(ctl)
			if !ctl[i].sep {
				break
			}
		}
		c.Sel[c.Page] = i
	}
	cur := func() *control {
		if len(ctl) == 0 {
			return nil
		}
		i := clampI(c.Sel[c.Page], 0, len(ctl)-1)
		if ctl[i].sep {
			move(1)
			i = c.Sel[c.Page]
		}
		return &ctl[i]
	}
	switch k {
	case "z", "Z", "f4", "esc":
		if ev.Repeat {
			return true
		}
		c.Open = false
		return true
	case "tab":
		if ev.Shift {
			c.Page = (c.Page + numPages - 1) % numPages
		} else {
			c.Page = (c.Page + 1) % numPages
		}
		return true
	case "1", "2", "3", "4", "5", "6":
		c.Page = int(k[0] - '1')
		return true
	case "up":
		move(-1)
		return true
	case "down":
		move(1)
		return true
	case "left", "-", "_":
		if x := cur(); x != nil && x.adj != nil {
			x.adj(-1)
		}
		return true
	case "right", "+", "=":
		if x := cur(); x != nil && x.adj != nil {
			x.adj(1)
		}
		return true
	case "enter":
		if ev.Repeat {
			return true
		}
		if x := cur(); x != nil {
			if x.act != nil {
				x.act()
			} else if x.adj != nil {
				x.adj(1)
			}
		}
		return true
	case "n", "N", "f2":
		c.Open = false
		return false
	}
	return false
}

func cycle(v *int, n, d int) { *v = (*v + d + n) % n }

func stepF(v *float64, d int, step, lo, hi float64) {
	*v = clamp(math.Round((*v+float64(d)*step)/step)*step, lo, hi)
}

func (g *Game) controls(page int) []control {
	s := g.Ship
	y := s.Subs
	var c []control
	hdr := func(t string) { c = append(c, control{label: t, sep: true}) }
	switch page {
	case PgOverview:
		hdr("QUICK SETTINGS")
		c = append(c,
			control{label: "Reactor", value: []string{"OFF", "AUTO", "MANUAL"}[y.ReactorMode], adj: func(d int) { cycle(&y.ReactorMode, 3, d) }},
			control{label: "Attitude hold", value: holdNames[y.Hold], adj: func(d int) { cycle(&y.Hold, numHolds, d) }},
			control{label: "Flight assist", value: map[bool]string{true: "COUPLED", false: "DECOUPLED"}[s.Coupled], adj: func(int) { s.Coupled = !s.Coupled }},
			control{label: "Engine mode", value: engModeNames[y.EngMode], adj: func(d int) { cycle(&y.EngMode, numEngModes, d) }},
		)
	case PgPower:
		hdr("FUSION REACTOR")
		c = append(c,
			control{label: "Mode", value: []string{"OFF", "AUTO (load follow)", "MANUAL"}[y.ReactorMode], adj: func(d int) { cycle(&y.ReactorMode, 3, d) },
				help: "AUTO follows the load and recharges the battery"},
			control{label: "Manual set point", value: pct(y.ReactorSet), adj: func(d int) {
				stepF(&y.ReactorSet, d, 0.05, 0, 1.1)
				y.ReactorMode = 2
			}, help: "Above 100% the core runs hot"},
		)
		hdr("BATTERY")
		c = append(c, control{label: "Bus connection", value: map[bool]string{true: "CONNECTED", false: "ISOLATED"}[y.BattOn], act: func() { y.BattOn = !y.BattOn }, adj: func(int) { y.BattOn = !y.BattOn }})
		hdr("BREAKERS                 PRIO")
		for i := range y.Cons {
			i := i
			cn := &y.Cons[i]
			col := uiGood
			if !cn.On {
				col = uiBad
			}
			c = append(c, control{label: consumerNames[i], value: fmt.Sprintf("%-3s   P%d", onOff(cn.On), cn.Prio), col: col,
				act: func() { cn.On = !cn.On }, adj: func(d int) { cn.Prio = clampI(cn.Prio+d, 1, 3) },
				help: "Enter: breaker   ←→: priority (P1 is served first)"})
		}
	case PgPropulsion:
		hdr("MAIN DRIVE")
		c = append(c,
			control{label: "Engine mode", value: engModeNames[y.EngMode], adj: func(d int) { cycle(&y.EngMode, numEngModes, d) },
				help: "Cruise: 45% thrust, 1.8× specific impulse"},
			control{label: "Thrust limiter", value: pct(y.Limiter), adj: func(d int) { stepF(&y.Limiter, d, 0.05, 0.1, 1) }},
			control{label: "G-limiter", value: map[bool]string{true: "OFF"}[y.GLimit == 0] + gl(y.GLimit), adj: func(d int) {
				levels := []float64{0, 1, 2, 3, 4, 6, 8, 10}
				i := 0
				for j, v := range levels {
					if v == y.GLimit {
						i = j
					}
				}
				y.GLimit = levels[clampI(i+d, 0, len(levels)-1)]
			}, help: "Caps total acceleration (protects the pilot)"},
		)
		hdr("FLIGHT CONTROL")
		c = append(c,
			control{label: "Flight assist", value: map[bool]string{true: "COUPLED", false: "DECOUPLED"}[s.Coupled], adj: func(int) { s.Coupled = !s.Coupled }},
			control{label: "Speed mode", value: map[bool]string{true: fmt.Sprintf("NAV  %.0f m/s", s.Spec.NAV), false: fmt.Sprintf("SCM  %.0f m/s", s.Spec.SCM)}[s.NavMode], adj: func(int) { s.NavMode = !s.NavMode }},
			control{label: "Attitude hold", value: holdNames[y.Hold], adj: func(d int) { cycle(&y.Hold, numHolds, d) }},
		)
	case PgThermal:
		hdr("COOLING")
		for i := range y.Coolers {
			i := i
			col := uiGood
			if !y.Coolers[i] {
				col = uiBad
			}
			c = append(c, control{label: fmt.Sprintf("Cooler %c", 'A'+i), value: onOff(y.Coolers[i]), col: col, act: func() { y.Coolers[i] = !y.Coolers[i] }, adj: func(int) { y.Coolers[i] = !y.Coolers[i] }})
		}
		c = append(c,
			control{label: "Coolant pump power", value: pct(y.CoolSet), adj: func(d int) { stepF(&y.CoolSet, d, 0.1, 0.5, 1.5) }, help: "More cooling, more power draw"},
			control{label: "Radiators", value: map[bool]string{true: "DEPLOYED", false: "STOWED"}[y.Radiator], adj: func(int) { y.Radiator = !y.Radiator }, help: "Stowed radiators lower the IR signature"},
		)
	case PgQuantum:
		hdr("QUANTUM DRIVE")
		c = append(c,
			control{label: "Drive breaker", value: onOff(y.Cons[PQuantum].On), act: func() { y.Cons[PQuantum].On = !y.Cons[PQuantum].On }, adj: func(int) { y.Cons[PQuantum].On = !y.Cons[PQuantum].On }},
			control{label: "Cruise speed", value: fmt.Sprintf("%s  %.3f c", pct(y.QSpeedSet), s.Spec.QSpeed*y.QSpeedSet), adj: func(d int) { stepF(&y.QSpeedSet, d, 0.05, 0.25, 1) },
				help: "Slower is more fuel efficient"},
		)
		hdr("ROUTE")
		tn := "—"
		if g.Target != nil {
			tn = g.Target.Name
		}
		c = append(c,
			control{label: "Destination", value: tn, adj: func(d int) { g.cycleTarget(d) }, help: "←→ cycles destinations by distance"},
			control{label: "Engage / abort", value: qsName(s), act: func() { g.EngageQuantum() }, adj: func(int) { g.EngageQuantum() }},
		)
	case PgNav:
		hdr("AUTOPILOT")
		c = append(c,
			control{label: "Attitude hold", value: holdNames[y.Hold], adj: func(d int) { cycle(&y.Hold, numHolds, d) }, help: "Points the nose; manual input overrides"},
			control{label: "Auto-align target", value: onOff(s.AutoAlign), adj: func(int) { s.AutoAlign = !s.AutoAlign && g.Target != nil }},
		)
		hdr("TARGET")
		tn := "—"
		if g.Target != nil {
			tn = g.Target.Name
		}
		c = append(c, control{label: "Target", value: tn, adj: func(d int) { g.cycleTarget(d) }, act: func() { g.Con.Open = false; g.openNav() }, help: "Enter opens the nav computer search"})
	}
	return c
}

func gl(v float64) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f g", v)
}

func qsName(s *Ship) string {
	switch s.QS {
	case QSpool:
		return "SPOOLING (abort)"
	case QTravel:
		return "IN TRANSIT (drop out)"
	}
	return "READY"
}

// ---------------------------------------------------------------------------
// drawing

func (g *Game) drawConsole() {
	ov := g.Ov
	W, H := ov.W, ov.H
	fillRect(ov, 0, 0, W, H, uiBG)
	if W < 90 || H < 26 {
		txt(ov, 1, 1, "SYSTEMS CONSOLE needs a terminal of at least 90×26 — enlarge the window (Z closes)", uiWarn, uiBG)
		return
	}
	s := g.Ship
	y := s.Subs
	c := &g.Con
	// header
	fillRect(ov, 0, 0, W, 1, [3]uint8{14, 30, 46})
	x := txt(ov, 1, 0, "◈ "+strings.ToUpper(s.Spec.Name)+" SYSTEMS", uiTitle, [3]uint8{14, 30, 46})
	x += 2
	names := pageNames[:]
	need := x + 24
	for _, n := range pageNames {
		need += len(n) + 5
	}
	if need > W {
		names = pageShort[:]
	}
	for i, n := range names {
		lab := fmt.Sprintf(" %d %s ", i+1, n)
		bg, fg := [3]uint8{14, 30, 46}, uiLabel
		if i == c.Page {
			bg, fg = uiTitle, [3]uint8{4, 16, 26}
		}
		x = txt(ov, x, 0, lab, fg, bg) + 1
	}
	// master caution / warning
	blink := math.Mod(g.now, 1) < 0.6
	switch {
	case len(y.Warnings) > 0:
		col := uiBad
		if !blink {
			col = scaleC(uiBad, 0.5)
		}
		rtxt(ov, W-1, 0, pick(W-x > 17, " MASTER WARNING ", " WARN "), [3]uint8{20, 0, 0}, col)
	case len(y.Cautions) > 0:
		col := uiWarn
		if !blink {
			col = scaleC(uiWarn, 0.6)
		}
		rtxt(ov, W-1, 0, pick(W-x > 17, " MASTER CAUTION ", " CAUT "), [3]uint8{30, 15, 0}, col)
	default:
		rtxt(ov, W-1, 0, pick(W-x > 22, " ALL SYSTEMS NOMINAL ", " NOMINAL "), uiGood, [3]uint8{14, 30, 46})
	}
	// footer
	fillRect(ov, 0, H-1, W, 1, [3]uint8{14, 30, 46})
	help := " Tab/1-6 page   ↑↓ select   ←→ adjust   Enter toggle   Z/Esc close   ·   flight keys (W/S/A/D/Q/E/IJKL/B) stay live"
	ctl := g.controls(c.Page)
	if i := c.Sel[c.Page]; i >= 0 && i < len(ctl) && ctl[i].help != "" {
		help = " " + ctl[i].help + "   ·   ↑↓ select  ←→ adjust  Enter toggle  Z close"
	}
	txt(ov, 0, H-1, padR(help, W), uiLabel, [3]uint8{14, 30, 46})

	top, bot := 1, H-1
	switch c.Page {
	case PgOverview:
		g.pageOverview(0, top, W, bot-top)
	default:
		cw := clampI(W*30/100, 34, 44)
		g.drawControls(0, top, cw, bot-top, ctl)
		rx, rw := cw, W-cw
		switch c.Page {
		case PgPower:
			g.pagePower(rx, top, rw, bot-top)
		case PgPropulsion:
			g.pagePropulsion(rx, top, rw, bot-top)
		case PgThermal:
			g.pageThermal(rx, top, rw, bot-top)
		case PgQuantum:
			g.pageQuantum(rx, top, rw, bot-top)
		case PgNav:
			g.pageNav(rx, top, rw, bot-top)
		}
	}
}

func (g *Game) drawControls(x, y, w, h int, ctl []control) {
	ov := g.Ov
	ix, iy, iw, ih := box(ov, x, y, w, h, "CONFIGURATION")
	sel := g.Con.Sel[g.Con.Page]
	row := iy
	for i, c := range ctl {
		if row >= iy+ih {
			break
		}
		if c.sep {
			if i > 0 {
				row++
			}
			txt(ov, ix, row, padR(c.label, iw), uiTitle, uiPanel)
			row++
			continue
		}
		bg := uiPanel
		fg := uiLabel
		if i == sel {
			bg = uiSel
			fg = uiValue
			fillRect(ov, ix-1, row, iw+2, 1, bg)
			txt(ov, ix-1, row, "▶", uiAccent, bg)
		}
		txt(ov, ix+1, row, c.label, fg, bg)
		vc := c.col
		if vc == ([3]uint8{}) {
			vc = uiValue
		}
		v := c.value
		if c.adj != nil {
			v = "‹ " + v + " ›"
		}
		rtxt(ov, ix+iw, row, v, vc, bg)
		row++
	}
}

// ---------------------------------------------------------------------------
// OVERVIEW

func (g *Game) pageOverview(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	gh := clampI(h*30/100, 7, 12) // graphs strip
	sw := w * 46 / 100
	// schematic
	ix, iy, iw, ih := box(ov, x, y, sw, h-gh, "SHIP SCHEMATIC · TOP VIEW · POWER FLOW")
	g.drawSchematic(ix, iy, iw, ih)
	// status
	rx := x + sw
	rw := w - sw
	sh := clampI((h-gh)*60/100, 12, 18)
	ix, iy, iw, _ = box(ov, rx, y, rw, sh, "STATUS")
	lw := 14
	row := iy
	line := func(label string, f float64, col [3]uint8, val string) {
		txt(ov, ix, row, label, uiLabel, uiPanel)
		bw := iw - lw - 18
		hbar(ov, ix+lw, row, bw, f, col, uiPanel)
		rtxt(ov, ix+iw, row, val, uiValue, uiPanel)
		row++
	}
	genF := ys.Gen / (ys.Spec.ReactorMW + ys.Spec.BattMW)
	line("POWER GEN", genF, uiCyan, fmtMW(ys.Gen))
	line("POWER USE", ys.Use/(ys.Spec.ReactorMW+ys.Spec.BattMW), uiAccent, fmtMW(ys.Use))
	bf := ys.Batt / ys.Spec.BattMWh
	line("BATTERY", bf, levelColor(bf), fmt.Sprintf("%.1f%% %s", bf*100, arrow(ys.BattFlow)))
	hf := ys.H2 / ys.Spec.H2Cap
	line("PROPELLANT H₂", hf, levelColor(hf), fmt.Sprintf("%.1f%%", hf*100))
	line("QUANTUM FUEL", s.Fuel/100, levelColor(s.Fuel/100), fmt.Sprintf("%.1f%%", s.Fuel))
	line("HULL", s.Hull/100, levelColor(s.Hull/100), fmt.Sprintf("%.0f%%", s.Hull))
	row++
	kv := func(k, v string, col [3]uint8) {
		kvRow(ov, ix, row, iw/2-1, k, v, uiLabel, col)
	}
	kv2 := func(k, v string, col [3]uint8) {
		kvRow(ov, ix+iw/2+1, row, iw-iw/2-1, k, v, uiLabel, col)
		row++
	}
	kv("Δv remaining", fmt.Sprintf("%.1f km/s", s.DeltaV()), uiValue)
	kv2("Mass", fmt.Sprintf("%.1f t", s.MassT()), uiValue)
	gl := s.localG()
	twr := "—"
	if gl > 0.01 {
		twr = fmt.Sprintf("%.2f", s.Spec.AccFwd*ys.ModeThrust()*ys.Limiter*s.Spec.Mass/s.MassT()/gl)
	}
	kv("TWR (local g)", twr, uiValue)
	kv2("Thrust", fmtKN(ys.ThrustKN), uiValue)
	kv("Reactor", fmt.Sprintf("%.0f%%", ys.ReactorOut/ys.Spec.ReactorMW*100), uiValue)
	kv2("Hold", holdNames[ys.Hold], uiAccent)
	if row < y+sh-1 {
		kv("Cabin", fmt.Sprintf("%.1f °C", ys.Temp[TCabin]-273.15), uiValue)
		kv2("Hull skin", fmt.Sprintf("%.0f K", ys.Temp[THull]), uiValue)
	}
	// cautions
	ch := h - gh - sh
	ix, iy, iw, ih = box(ov, rx, y+sh, rw, ch, "CAUTIONS & WARNINGS")
	row = iy
	for _, m := range ys.Warnings {
		if row < iy+ih {
			txt(ov, ix, row, "▲ "+m, uiBad, uiPanel)
			row++
		}
	}
	for _, m := range ys.Cautions {
		if row < iy+ih {
			txt(ov, ix, row, "● "+m, uiWarn, uiPanel)
			row++
		}
	}
	if row == iy {
		txt(ov, ix, row, "✓ No cautions. All systems within limits.", uiGood, uiPanel)
	}
	// quick settings in the remaining space
	if row+6 < iy+ih {
		g.drawControlsInline(ix, iy+ih-5, iw, 5)
	}
	// graphs
	gy := y + h - gh
	gw := w / 3
	ix, iy, iw, ih = box(ov, x, gy, gw, gh, "POWER")
	graph(ov, ix, iy, iw, ih, "MW", []plotSeries{{S: &ys.Hist.Gen, Col: uiCyan, Name: "gen"}, {S: &ys.Hist.Use, Col: uiAccent, Name: "use"}}, 0, math.NaN())
	ix, iy, iw, ih = box(ov, x+gw, gy, gw, gh, "THRUST")
	graph(ov, ix, iy, iw, ih, "kN", []plotSeries{{S: &ys.Hist.Thrust, Col: uiViolet, Name: "thrust"}}, 0, math.NaN())
	ix, iy, iw, ih = box(ov, x+2*gw, gy, w-2*gw, gh, "TEMPERATURES")
	graph(ov, ix, iy, iw, ih, "K", []plotSeries{{S: &ys.Hist.Temp[TReactor], Col: uiWarn, Name: "reactor"}, {S: &ys.Hist.Temp[TEngines], Col: uiBad, Name: "engines"}, {S: &ys.Hist.Temp[TQuantum], Col: uiCyan, Name: "QD"}}, math.NaN(), math.NaN())
}

// drawControlsInline draws the quick settings of the overview page.
func (g *Game) drawControlsInline(x, y, w, h int) {
	ov := g.Ov
	ctl := g.controls(PgOverview)
	sel := g.Con.Sel[PgOverview]
	row := y
	for i, c := range ctl {
		if row >= y+h {
			break
		}
		if c.sep {
			txt(ov, x, row, c.label, uiTitle, uiPanel)
			row++
			continue
		}
		bg := uiPanel
		if i == sel {
			bg = uiSel
			fillRect(ov, x, row, w, 1, bg)
			txt(ov, x, row, "▶", uiAccent, bg)
		}
		txt(ov, x+2, row, c.label, uiLabel, bg)
		rtxt(ov, x+w, row, "‹ "+c.value+" ›", uiValue, bg)
		row++
	}
}

func arrow(flow float64) string {
	switch {
	case flow > 0.01:
		return "▲"
	case flow < -0.01:
		return "▼"
	}
	return "■"
}

func levelColor(f float64) [3]uint8 {
	switch {
	case f < 0.1:
		return uiBad
	case f < 0.25:
		return uiWarn
	}
	return uiGood
}

func (s *Ship) localG() float64 {
	r := s.Rel.Len()
	return s.Ref.GM / (r * r) * 1000 // m/s^2
}

// component locations on the schematic (fractions of the half extents)
type comp struct {
	name   string
	x, y   float64
	status func() (string, [3]uint8)
	power  int // consumer index, -1 for none
}

func tempCol(y *Systems, i int) [3]uint8 {
	switch {
	case y.Temp[i] > tempCritical[i]:
		return uiBad
	case y.Temp[i] > tempCaution[i]:
		return uiWarn
	}
	return uiGood
}

func (g *Game) drawSchematic(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	legendW := 30
	if w < 60 {
		legendW = 24
	}
	cw := w - legendW
	cv := NewCanvas(x, y, cw, h, uiPanel)
	// blueprint grid
	grid := mixC(uiPanel, uiFrame, 0.3)
	for py := 0; py < cv.PH(); py += 8 {
		for px := 0; px < cv.PW(); px += 2 {
			cv.Set(px, py, grid)
		}
	}
	for px := 0; px < cv.PW(); px += 8 {
		for py := 0; py < cv.PH(); py += 2 {
			cv.Set(px, py, grid)
		}
	}
	tf := meshTopView(cv, s.Mesh, 0.86)
	comps := []comp{
		{"COCKPIT / LIFE SUPPORT", 0, 0.62, func() (string, [3]uint8) {
			return fmt.Sprintf("%.1f°C", ys.Temp[TCabin]-273.15), consumerCol(ys, PLife)
		}, PLife},
		{"AVIONICS & SENSORS", 0, 0.38, func() (string, [3]uint8) {
			return fmtMW(ys.Cons[PAvionics].Supply + ys.Cons[PSensors].Supply), consumerCol(ys, PSensors)
		}, PSensors},
		{"QUANTUM DRIVE", 0, 0.08, func() (string, [3]uint8) {
			return fmtK(ys.Temp[TQuantum]), worst(consumerCol(ys, PQuantum), tempCol(ys, TQuantum))
		}, PQuantum},
		{"FUSION REACTOR", 0, -0.28, func() (string, [3]uint8) {
			return fmtMW(ys.ReactorOut), worst(tempCol(ys, TReactor), map[bool][3]uint8{true: uiBad, false: uiGood}[ys.ReactorMode == 0])
		}, -1},
		{"BATTERY BANK", -0.34, -0.12, func() (string, [3]uint8) {
			return fmt.Sprintf("%.0f%% %s", ys.Batt/ys.Spec.BattMWh*100, arrow(ys.BattFlow)), levelColor(ys.Batt / ys.Spec.BattMWh)
		}, -2},
		{"H₂ TANKS", 0.34, -0.12, func() (string, [3]uint8) {
			return fmt.Sprintf("%.0f%%", ys.H2/ys.Spec.H2Cap*100), levelColor(ys.H2 / ys.Spec.H2Cap)
		}, -1},
		{"COOLERS A/B", 0, -0.55, func() (string, [3]uint8) {
			return fmt.Sprintf("%s/%s", onOff(ys.Coolers[0]), onOff(ys.Coolers[1])), consumerCol(ys, PCoolers)
		}, PCoolers},
		{"MAIN ENGINES", 0, -0.86, func() (string, [3]uint8) {
			return fmtK(ys.Temp[TEngines]), worst(consumerCol(ys, PEngines), tempCol(ys, TEngines))
		}, PEngines},
	}
	// power flow lines from the reactor
	rx, ry := tf(comps[3].x, comps[3].y)
	for i, c := range comps {
		if i == 3 {
			continue
		}
		px, py := tf(c.x, c.y)
		mw := 0.0
		if c.power >= 0 {
			mw = ys.Cons[c.power].Supply
		} else if c.power == -2 {
			mw = math.Abs(ys.BattFlow)
		}
		base := mixC(uiPanel, uiCyan, 0.35)
		if mw <= 0.001 {
			base = mixC(uiPanel, uiDim, 0.5)
		}
		cv.Line(rx, ry, rx, py, base)
		cv.Line(rx, py, px, py, base)
		if mw > 0.001 {
			// moving packets, faster with more power
			l1 := math.Abs(py - ry)
			l2 := math.Abs(px - rx)
			L := l1 + l2
			sp := 6 + 10*math.Min(mw/5, 3)
			from, to := 0.0, 1.0
			if c.power == -2 && ys.BattFlow < 0 {
				from, to = 1, 0
			}
			for k := 0.0; k < L; k += 5 {
				d := math.Mod(k+g.now*sp, L)
				t := d / L
				if from > to {
					d = L - d
				}
				_ = t
				var qx, qy float64
				if d < l1 {
					qx, qy = rx, ry+math.Copysign(d, py-ry)
				} else {
					qx, qy = rx+math.Copysign(d-l1, px-rx), py
				}
				cv.Set(int(qx), int(qy), uiCyan)
			}
		}
	}
	// engine plumes
	for _, t := range ys.Thrusters {
		if !t.Main || t.Out < 0.02 {
			continue
		}
		px, py := tf(t.X, t.Y)
		cv.Glow(px, py+2, 3+5*t.Out, [3]uint8{120, 170, 255}, 0.9)
	}
	cv.Blit(ov)
	// numbers on the markers
	for i, c := range comps {
		px, py := tf(c.x, c.y)
		cx, cy := x+int(px), y+int(py)/2
		if cx >= x && cx < x+cw && cy >= y && cy < y+h {
			_, col := c.status()
			txt(ov, cx, cy, string(rune('1'+i)), [3]uint8{0, 0, 0}, col)
		}
	}
	// legend
	lx := x + cw + 1
	row := y
	for i, c := range comps {
		if row+1 >= y+h {
			break
		}
		v, col := c.status()
		txt(ov, lx, row, fmt.Sprintf("%d", i+1), [3]uint8{0, 0, 0}, col)
		txt(ov, lx+2, row, c.name, uiLabel, uiPanel)
		row++
		txt(ov, lx+2, row, v, col, uiPanel)
		row++
	}
}

func worst(a, b [3]uint8) [3]uint8 {
	rank := func(c [3]uint8) int {
		switch c {
		case uiBad:
			return 2
		case uiWarn:
			return 1
		}
		return 0
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

func consumerCol(y *Systems, i int) [3]uint8 {
	c := &y.Cons[i]
	switch {
	case !c.On:
		return uiBad
	case c.Ratio() < 0.9:
		return uiWarn
	}
	return uiGood
}

// meshTopView rasterises the ship mesh seen from above into the canvas and returns
// a transform from schematic fractions (-1..1 of the half extents) to pixels.
func meshTopView(cv *Canvas, m *Mesh, fill float64) func(fx, fy float64) (float64, float64) {
	minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, t := range m.Tris {
		for _, v := range []Vec3{t.A, t.B, t.C} {
			minX, maxX = math.Min(minX, v.X), math.Max(maxX, v.X)
			minY, maxY = math.Min(minY, v.Y), math.Max(maxY, v.Y)
		}
	}
	hw := math.Max(math.Abs(minX), math.Abs(maxX))
	hl := math.Max(math.Abs(minY), math.Abs(maxY))
	pw, ph := float64(cv.PW()), float64(cv.PH())
	sc := math.Min(pw*fill/2/hw, ph*fill/2/hl)
	cx, cy := pw/2, ph/2
	toPx := func(v Vec3) (float64, float64) { return cx + v.X*sc, cy - v.Y*sc }
	tris := append([]Tri(nil), m.Tris...)
	sort.Slice(tris, func(i, j int) bool {
		return tris[i].A.Z+tris[i].B.Z+tris[i].C.Z < tris[j].A.Z+tris[j].B.Z+tris[j].C.Z
	})
	// rasterise into a separate layer so the outline pass sees only the hull
	sentinel := [3]uint8{1, 2, 3}
	layer := NewCanvas(0, 0, cv.W, cv.H, sentinel)
	for _, t := range tris {
		n := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Norm()
		l := 0.35 + 0.5*math.Abs(n.Z) + 0.15*n.Y
		base := [3]uint8{60, 92, 112}
		if t.Emit > 0 {
			base = [3]uint8{110, 160, 210}
		}
		col := scaleC(base, l)
		ax, ay := toPx(t.A)
		bx, by := toPx(t.B)
		qx, qy := toPx(t.C)
		layer.Tri(ax, ay, bx, by, qx, qy, col)
	}
	for py := 0; py < layer.PH(); py++ {
		for px := 0; px < layer.PW(); px++ {
			c := layer.Get(px, py)
			if c == sentinel {
				continue
			}
			edge := layer.Get(px-1, py) == sentinel || layer.Get(px+1, py) == sentinel ||
				layer.Get(px, py-1) == sentinel || layer.Get(px, py+1) == sentinel ||
				px == 0 || py == 0 || px == layer.PW()-1 || py == layer.PH()-1
			if edge {
				c = [3]uint8{120, 200, 240}
			}
			cv.Set(px, py, c)
		}
	}
	return func(fx, fy float64) (float64, float64) { return cx + fx*hw*sc, cy - fy*hl*sc }
}

// ---------------------------------------------------------------------------
// POWER

func (g *Game) pagePower(x, y, w, h int) {
	ov := g.Ov
	ys := g.Ship.Subs
	topH := clampI(h*45/100, 12, 16)
	// reactor dial
	dw := w * 28 / 100
	ix, iy, iw, ih := box(ov, x, y, dw, topH, "FUSION REACTOR")
	cv := NewCanvas(ix, iy, iw, ih-3, uiPanel)
	f := ys.ReactorOut / ys.Spec.ReactorMW
	dial(cv, f/1.1, ys.ReactorSet/1.1, ys.ReactorMode == 2, heatColor)
	cv.Blit(ov)
	ctr := ix + iw/2
	val := fmt.Sprintf("%.1f / %.0f MW", ys.ReactorOut, ys.Spec.ReactorMW)
	txt(ov, ctr-len(val)/2, iy+ih-4, val, uiValue, uiPanel)
	st := []string{"OFFLINE", "LOAD FOLLOW", "MANUAL"}[ys.ReactorMode]
	stc := map[bool][3]uint8{true: uiBad, false: uiGood}[ys.ReactorMode == 0]
	txt(ov, ix, iy+ih-3, "Mode", uiLabel, uiPanel)
	rtxt(ov, ix+iw, iy+ih-3, st, stc, uiPanel)
	txt(ov, ix, iy+ih-2, "Core", uiLabel, uiPanel)
	rtxt(ov, ix+iw, iy+ih-2, fmtK(ys.Temp[TReactor]), tempCol(ys, TReactor), uiPanel)
	txt(ov, ix, iy+ih-1, "Waste heat", uiLabel, uiPanel)
	rtxt(ov, ix+iw, iy+ih-1, fmtMW(ys.ReactorOut*0.55), uiValue, uiPanel)

	// battery
	bw := w * 27 / 100
	ix, iy, iw, ih = box(ov, x+dw, y, bw, topH, "BATTERY")
	cv = NewCanvas(ix, iy, 7, ih, uiPanel)
	bf := ys.Batt / ys.Spec.BattMWh
	battery(cv, bf, ys.BattFlow, g.now)
	cv.Blit(ov)
	tx := ix + 8
	row := iy
	tw := ix + iw - tx
	kv := func(k, v string, col [3]uint8) {
		if tw >= 18 {
			if row < iy+ih {
				kvRow(ov, tx, row, tw, k, v, uiLabel, col)
				row++
			}
		} else if row+1 < iy+ih {
			txt(ov, tx, row, k, uiLabel, uiPanel)
			txt(ov, tx+1, row+1, v, col, uiPanel)
			row += 2
		}
	}
	state, rate, tk, tt := "IDLE", "", "", ""
	switch {
	case !ys.BattOn:
		state = "ISOLATED"
	case ys.BattFlow > 0.01:
		state, rate = "CHARGING", fmtMW(ys.BattFlow)
		tk, tt = "Full in", fmtDur((ys.Spec.BattMWh-ys.Batt)*3600/ys.BattFlow)
	case ys.BattFlow < -0.01:
		state, rate = "DISCHARGE", fmtMW(-ys.BattFlow)
		tk, tt = "Empty in", fmtDur(ys.Batt*3600/-ys.BattFlow)
	}
	stc = uiValue
	if state == "ISOLATED" || state == "DISCHARGE" {
		stc = uiWarn
	}
	kv("Charge", fmt.Sprintf("%.1f%%", bf*100), levelColor(bf))
	kv("State", state, stc)
	if rate != "" {
		kv("Rate", rate, uiValue)
		kv(tk, tt, uiValue)
	}
	kv("Cell temp", fmtK(ys.Temp[TBattery]), tempCol(ys, TBattery))
	kv("Stored", fmt.Sprintf("%.2f/%.1f MWh", ys.Batt, ys.Spec.BattMWh), levelColor(bf))
	kv("Max rate", fmtMW(ys.Spec.BattMW), uiDim)

	// distribution
	ix, iy, iw, ih = box(ov, x+dw+bw, y, w-dw-bw, topH, "POWER DISTRIBUTION")
	row = iy
	txt(ov, ix, row, "CONSUMER", uiDim, uiPanel)
	rtxt(ov, ix+iw, row, "MW  SUPPLY/DEMAND", uiDim, uiPanel)
	row++
	maxMW := 1.0
	for i := range ys.Cons {
		maxMW = math.Max(maxMW, math.Max(ys.Cons[i].Demand, ys.Cons[i].Supply)*1.15)
	}
	for i := range ys.Cons {
		if row >= iy+ih {
			break
		}
		c := &ys.Cons[i]
		col := consumerCol(ys, i)
		name := consumerNames[i]
		txt(ov, ix, row, "●", col, uiPanel)
		txt(ov, ix+2, row, padR(name, 13), uiLabel, uiPanel)
		bwid := iw - 16 - 10
		hbar(ov, ix+16, row, bwid, c.Supply/maxMW, col, uiPanel)
		// demand tick
		dx := ix + 16 + int(math.Min(c.Demand/maxMW, 1)*float64(bwid-1))
		if c.On && c.Demand > c.Supply*1.02 {
			txt(ov, dx, row, "┃", uiBad, uiPanel)
		}
		rtxt(ov, ix+iw, row, fmt.Sprintf("%s/%s", fmtMWs(c.Supply), fmtMWs(c.Demand)), uiValue, uiPanel)
		row++
	}
	if row < iy+ih {
		row++
		txt(ov, ix, row, fmt.Sprintf("BUS LOAD %s of %s available", fmtMW(ys.Use), fmtMW(ys.ReactorMax+ys.Spec.BattMW*b2f(ys.BattOn && ys.Batt > 0))), uiTitle, uiPanel)
	}

	// graphs
	gy := y + topH
	gh := h - topH
	ix, iy, iw, ih = box(ov, x, gy, w*60/100, gh, "GENERATION vs LOAD")
	graph(ov, ix, iy, iw, ih, "MW", []plotSeries{{S: &ys.Hist.Gen, Col: uiCyan, Name: "generation"}, {S: &ys.Hist.Use, Col: uiAccent, Name: "load"}}, 0, math.NaN())
	ix, iy, iw, ih = box(ov, x+w*60/100, gy, w-w*60/100, gh, "BATTERY CHARGE")
	graph(ov, ix, iy, iw, ih, "%", []plotSeries{{S: &ys.Hist.Batt, Col: uiGood, Name: "charge"}}, 0, 100)
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func fmtMWs(mw float64) string {
	if mw >= 10 {
		return fmt.Sprintf("%.0f", mw)
	}
	return fmt.Sprintf("%.1f", mw)
}

// dial draws a 270° arc gauge filling the canvas.
func dial(cv *Canvas, f, set float64, showSet bool, ramp func(float64) [3]uint8) {
	pw, ph := float64(cv.PW()), float64(cv.PH())
	cx, cy := pw/2, ph*0.55
	r := math.Min(pw/2, ph*0.5) - 1
	a0, a1 := 135.0*deg, 405.0*deg
	for py := 0; py < cv.PH(); py++ {
		for px := 0; px < cv.PW(); px++ {
			dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
			d := math.Hypot(dx, dy)
			if d > r || d < r*0.68 {
				continue
			}
			a := math.Atan2(dy, dx)
			for a < a0 {
				a += 2 * math.Pi
			}
			if a > a1 {
				continue
			}
			t := (a - a0) / (a1 - a0)
			col := ramp(t)
			if t > f {
				col = scaleC(col, 0.18)
			}
			cv.Set(px, py, col)
		}
	}
	// ticks
	for i := 0; i <= 10; i++ {
		t := float64(i) / 10
		a := a0 + (a1-a0)*t
		cv.Line(cx+math.Cos(a)*r*0.6, cy+math.Sin(a)*r*0.6, cx+math.Cos(a)*r*0.66, cy+math.Sin(a)*r*0.66, uiLabel)
	}
	if showSet {
		a := a0 + (a1-a0)*clamp(set, 0, 1)
		cv.Line(cx+math.Cos(a)*r*0.62, cy+math.Sin(a)*r*0.62, cx+math.Cos(a)*(r+1), cy+math.Sin(a)*(r+1), uiValue)
	}
	// needle
	a := a0 + (a1-a0)*clamp(f, 0, 1)
	cv.Line(cx, cy, cx+math.Cos(a)*r*0.62, cy+math.Sin(a)*r*0.62, uiAccent)
	cv.Disc(cx, cy, 1.5, uiAccent)
}

// battery draws a vertical battery with charge level and a flow animation.
func battery(cv *Canvas, f, flow, now float64) {
	pw, ph := cv.PW(), cv.PH()
	x0, x1 := 1, pw-2
	y0, y1 := 3, ph-1
	cv.Rect(pw/2-2, 1, pw/2+1, 2, uiLabel)
	cv.Rect(x0, y0, x1, y1, uiLabel)
	cv.Rect(x0+1, y0+1, x1-1, y1-1, [3]uint8{6, 12, 18})
	lvl := int(float64(y1-1-(y0+1)) * clamp(f, 0, 1))
	col := levelColor(f)
	for yy := y1 - 1; yy > y1-1-lvl; yy-- {
		for xx := x0 + 1; xx <= x1-1; xx++ {
			c := col
			if (yy-(y1-1))%3 == 0 {
				c = scaleC(col, 0.7)
			}
			cv.Set(xx, yy, c)
		}
	}
	// flow animation
	if math.Abs(flow) > 0.01 {
		k := int(now*8) % 6
		for yy := y0 + 2; yy < y1-1; yy += 6 {
			py := yy + k
			if flow < 0 {
				py = yy + 5 - k
			}
			cv.Set((x0+x1)/2, py, uiValue)
		}
	}
}

// ---------------------------------------------------------------------------
// PROPULSION

func (g *Game) pagePropulsion(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	topH := clampI(h*58/100, 14, 22)
	// thruster diagram
	dw := w * 36 / 100
	ix, iy, iw, ih := box(ov, x, y, dw, topH, "THRUSTER ARRAY")
	g.drawThrusters(ix, iy, iw, ih)
	// thruster table
	tw := w * 28 / 100
	ix, iy, iw, ih = box(ov, x+dw, y, tw, topH, "NOZZLE OUTPUT")
	row := iy
	for _, t := range ys.Thrusters {
		if row >= iy+ih {
			break
		}
		col := heatColor(t.Out * 0.75)
		txt(ov, ix, row, padR(t.Name, 9), uiLabel, uiPanel)
		bwid := iw - 9 - 13
		hbar(ov, ix+9, row, bwid, t.Out, col, uiPanel)
		rtxt(ov, ix+iw, row, fmt.Sprintf("%3.0f%% %s", t.Out*100, fmtKNs(t.Out*t.MaxKN)), uiValue, uiPanel)
		row++
	}
	// propellant
	ix, iy, iw, ih = box(ov, x+dw+tw, y, w-dw-tw, topH, "PROPELLANT · H₂")
	cv := NewCanvas(ix, iy, 7, ih, uiPanel)
	tank(cv, ys.H2/ys.Spec.H2Cap, g.now)
	cv.Blit(ov)
	tx := ix + 8
	tw2 := iw - 8
	row = iy
	kv := func(k, v string, col [3]uint8) {
		if row < iy+ih {
			kvRow(ov, tx, row, tw2, k, v, uiLabel, col)
			row++
		}
	}
	hf := ys.H2 / ys.Spec.H2Cap
	kv("Mass", fmtKg(ys.H2), levelColor(hf))
	kv("Capacity", fmtKg(ys.Spec.H2Cap), uiValue)
	kv("Level", fmt.Sprintf("%.1f%%", hf*100), levelColor(hf))
	kv("Flow", fmt.Sprintf("%.2f kg/s", ys.H2Flow), uiValue)
	isp := ys.IspNow(s.Boosting)
	kv("Isp", fmt.Sprintf("%s s", commas(isp)), uiValue)
	kv("Exhaust vel.", fmt.Sprintf("%.0f km/s", isp*g0/1000), uiValue)
	kv("Ship mass", fmt.Sprintf("%.1f t", s.MassT()), uiValue)
	kv("Δv left", fmt.Sprintf("%.1f km/s", s.DeltaV()), uiAccent)
	fullF := s.Spec.Mass * s.Spec.AccFwd * 1000 * ys.ModeThrust() * ys.Limiter // N
	mdot := fullF / (isp * g0)
	kv("Full burn", fmtDur(ys.H2/math.Max(mdot, 1e-9)), uiValue)
	if ys.H2Flow > 1e-4 {
		kv("At this rate", fmtDur(ys.H2/ys.H2Flow), uiWarn)
	}
	row++
	kv("Thrust", fmtKN(ys.ThrustKN), uiValue)
	kv("Accel.", fmt.Sprintf("%.2f g", s.Gs), uiValue)
	gl := s.localG()
	if gl > 0.05 {
		kv("TWR", fmt.Sprintf("%.2f", s.Spec.AccUp*ys.RCSFactor*ys.Limiter*s.Spec.Mass/s.MassT()/gl), uiValue)
	}
	kv("Drive perf.", pct(ys.EngFactor), levelColor(ys.EngFactor))
	kv("RCS perf.", pct(ys.RCSFactor), levelColor(ys.RCSFactor))

	gy := y + topH
	gh := h - topH
	ix, iy, iw, ih = box(ov, x, gy, w/2, gh, "TOTAL THRUST")
	graph(ov, ix, iy, iw, ih, "kN", []plotSeries{{S: &ys.Hist.Thrust, Col: uiViolet, Name: "thrust"}}, 0, math.NaN())
	ix, iy, iw, ih = box(ov, x+w/2, gy, w-w/2, gh, "ACCELERATION & PROPELLANT")
	graph(ov, ix, iy, iw, ih, "g / %", []plotSeries{{S: &ys.Hist.Accel, Col: uiAccent, Name: "accel g"}, {S: &ys.Hist.H2, Col: uiCyan, Name: "H₂ %", Scale: 0.05}}, 0, math.NaN())
}

func fmtKNs(kn float64) string {
	if kn >= 1000 {
		return fmt.Sprintf("%5.2fMN", kn/1000)
	}
	return fmt.Sprintf("%4.0fkN", kn)
}

// drawThrusters draws top and side views with live plumes.
func (g *Game) drawThrusters(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	topW := w * 62 / 100
	cv := NewCanvas(x, y, topW, h, uiPanel)
	tf := meshTopView(cv, s.Mesh, 0.74)
	for _, t := range ys.Thrusters {
		if t.Side {
			continue
		}
		px, py := tf(t.X, t.Y)
		if t.Main {
			// use the true nozzle position of the mesh
			px, py = tf(t.X, -0.95)
		}
		nozzle := uiLabel
		cv.Rect(int(px)-1, int(py)-1, int(px)+1, int(py)+1, nozzle)
		if t.Out > 0.01 {
			dx, dy := t.DX, -t.DY
			L := 3 + 12*t.Out
			for k := 0.0; k < L; k++ {
				f := 1 - k/L
				c := mixC([3]uint8{255, 255, 255}, [3]uint8{90, 140, 255}, k/L)
				cv.Blend(int(px+dx*(k+2)), int(py+dy*(k+2)), c, f)
				if t.Main {
					cv.Blend(int(px+dx*(k+2))+1, int(py+dy*(k+2)), c, f*0.6)
					cv.Blend(int(px+dx*(k+2))-1, int(py+dy*(k+2)), c, f*0.6)
				}
			}
		}
	}
	cv.Blit(ov)
	txt(ov, x, y, "TOP", uiDim, uiPanel)
	// side view
	sx := x + topW + 1
	sw := w - topW - 1
	sv := NewCanvas(sx, y, sw, h, uiPanel)
	pw, ph := float64(sv.PW()), float64(sv.PH())
	// silhouette from the mesh: Y -> vertical (nose up), Z -> horizontal
	m := s.Mesh
	minY, maxY, minZ, maxZ := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, t := range m.Tris {
		for _, v := range []Vec3{t.A, t.B, t.C} {
			minY, maxY = math.Min(minY, v.Y), math.Max(maxY, v.Y)
			minZ, maxZ = math.Min(minZ, v.Z), math.Max(maxZ, v.Z)
		}
	}
	hl := math.Max(-minY, maxY)
	hz := math.Max(math.Max(-minZ, maxZ), hl*0.12)
	sc := math.Min(ph*0.62/2/hl, pw*0.5/2/hz)
	cx, cy := pw/2, ph/2
	for _, t := range m.Tris {
		n := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Norm()
		col := scaleC([3]uint8{60, 92, 112}, 0.4+0.6*math.Abs(n.X))
		sv.Tri(cx+t.A.Z*sc, cy-t.A.Y*sc, cx+t.B.Z*sc, cy-t.B.Y*sc, cx+t.C.Z*sc, cy-t.C.Y*sc, col)
	}
	for _, t := range ys.Thrusters {
		if !t.Side {
			continue
		}
		py := cy - t.Y*hl*sc
		side := -1.0 // ventral nozzles on the left (down), dorsal on the right (up)
		if t.DY > 0 {
			side = 1
		}
		px := cx + side*hz*sc*0.8
		sv.Rect(int(px)-1, int(py)-1, int(px)+1, int(py)+1, uiLabel)
		if t.Out > 0.01 {
			L := 2 + 8*t.Out
			for k := 0.0; k < L; k++ {
				c := mixC([3]uint8{255, 255, 255}, [3]uint8{90, 140, 255}, k/L)
				sv.Blend(int(px+side*(k+2)), int(py), c, 1-k/L)
			}
		}
	}
	sv.Blit(ov)
	txt(ov, sx, y, "SIDE", uiDim, uiPanel)
	txt(ov, sx, y+h-1, "dorsal▸", uiDim, uiPanel)
}

// tank draws a capsule propellant tank with a sloshing liquid level.
func tank(cv *Canvas, f, now float64) {
	pw, ph := cv.PW(), cv.PH()
	cx := float64(pw) / 2
	r := float64(pw)/2 - 1
	top, bot := r+1, float64(ph)-r-2
	inside := func(px, py float64) bool {
		switch {
		case py < top:
			return math.Hypot(px-cx, py-top) <= r
		case py > bot:
			return math.Hypot(px-cx, py-bot) <= r
		}
		return math.Abs(px-cx) <= r
	}
	ytop, ybot := top-r, bot+r
	level := ybot - (ybot-ytop)*clamp(f, 0, 1)
	for py := 0; py < ph; py++ {
		for px := 0; px < pw; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			if !inside(fx, fy) {
				continue
			}
			edge := !inside(fx-1, fy) || !inside(fx+1, fy) || !inside(fx, fy-1) || !inside(fx, fy+1)
			if edge {
				cv.Set(px, py, uiLabel)
				continue
			}
			wave := math.Sin(fx*0.9+now*3) * 0.6
			if fy > level+wave {
				c := mixC([3]uint8{40, 120, 200}, [3]uint8{20, 60, 120}, (fy-level)/(ybot-ytop+1))
				cv.Set(px, py, c)
			} else {
				cv.Set(px, py, [3]uint8{8, 16, 24})
			}
		}
	}
}

// ---------------------------------------------------------------------------
// THERMAL

func (g *Game) pageThermal(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	topH := clampI(h*52/100, 13, 18)
	bw := w * 62 / 100
	ix, iy, iw, ih := box(ov, x, y, bw, topH, "COMPONENT TEMPERATURES")
	row := iy
	txt(ov, ix, row, padR("COMPONENT", 15), uiDim, uiPanel)
	rtxt(ov, ix+iw, row, "TEMP   LIMIT", uiDim, uiPanel)
	row++
	for i := 0; i < numTemps; i++ {
		if row >= iy+ih {
			break
		}
		t := ys.Temp[i]
		lo := 0.0
		hi := tempCritical[i] * 1.15
		col := tempCol(ys, i)
		txt(ov, ix, row, padR(tempNames[i], 15), uiLabel, uiPanel)
		bw2 := iw - 15 - 14
		// thermometer: gradient segments with caution/critical marks
		for k := 0; k < bw2; k++ {
			tt := lo + (hi-lo)*(float64(k)+0.5)/float64(bw2)
			c := heatColor(tt / tempCritical[i])
			ch := "▮"
			if tt > t {
				c = scaleC(c, 0.17)
			}
			if math.Abs(tt-tempCaution[i]) < (hi-lo)/float64(bw2)/2 {
				ch = "┃"
				c = uiWarn
			}
			if math.Abs(tt-tempCritical[i]) < (hi-lo)/float64(bw2)/2 {
				ch = "┃"
				c = uiBad
			}
			txt(ov, ix+15+k, row, ch, c, uiPanel)
		}
		rtxt(ov, ix+iw, row, fmt.Sprintf("%4.0fK %5.0fK", t, tempCritical[i]), col, uiPanel)
		row++
	}
	// heat balance
	ix, iy, iw, ih = box(ov, x+bw, y, w-bw, topH, "HEAT BALANCE")
	row = iy
	kv := func(k, v string, col [3]uint8) {
		if row < iy+ih {
			kvRow(ov, ix, row, iw, k, v, uiLabel, col)
			row++
		}
	}
	waste := ys.ReactorOut*0.55 + ys.ThrustKN*0.0002 + ys.Use*0.15
	coolers := 0
	for _, c := range ys.Coolers {
		if c {
			coolers++
		}
	}
	rej := (float64(coolers)*ys.CoolSet*ys.Cons[PCoolers].Ratio()*b2f(true)*(1+0.25*b2f(ys.Radiator)) + 0.25) * ys.Spec.ReactorMW * 0.3
	kv("Heat generated", fmtMW(waste), uiWarn)
	kv("Rejection capacity", fmtMW(rej), uiCyan)
	bal := rej - waste
	bc := uiGood
	if bal < 0 {
		bc = uiBad
	}
	kv("Margin", fmtMW(bal), bc)
	row++
	kv("Coolers online", fmt.Sprintf("%d / 2", coolers), map[bool][3]uint8{true: uiGood, false: uiWarn}[coolers == 2])
	kv("Pump power", pct(ys.CoolSet), uiValue)
	kv("Radiators", map[bool]string{true: "DEPLOYED", false: "STOWED"}[ys.Radiator], uiValue)
	kv("Environment", fmtK(ys.envTemp), uiValue)
	ir := (ys.Temp[THull]/300)*(ys.Temp[THull]/300)*(ys.Temp[THull]/300)*(ys.Temp[THull]/300)*0.3 + rej/ys.Spec.ReactorMW*b2f(ys.Radiator)*0.7 + ys.ThrustKN/math.Max(ys.Spec.ReactorMW*60, 1)
	kv("IR signature", fmt.Sprintf("%.0f%%", clamp(ir, 0, 9.99)*100/2), uiValue)
	// cooling loop diagram
	if row+3 < iy+ih {
		row++
		g.coolingLoop(ix, row, iw, iy+ih-row)
	}
	gy := y + topH
	ix, iy, iw, ih = box(ov, x, gy, w, h-topH, "TEMPERATURE HISTORY")
	graph(ov, ix, iy, iw, ih, "K", []plotSeries{
		{S: &ys.Hist.Temp[TEngines], Col: uiBad, Name: "engines"},
		{S: &ys.Hist.Temp[TReactor], Col: uiWarn, Name: "reactor"},
		{S: &ys.Hist.Temp[TRCS], Col: uiViolet, Name: "RCS"},
		{S: &ys.Hist.Temp[TQuantum], Col: uiCyan, Name: "quantum"},
		{S: &ys.Hist.Temp[THull], Col: uiLabel, Name: "hull"},
	}, math.NaN(), math.NaN())
}

// coolingLoop draws an animated coolant loop: hot side -> coolers -> radiators.
func (g *Game) coolingLoop(x, y, w, h int) {
	ov := g.Ov
	ys := g.Ship.Subs
	if h < 2 || w < 20 {
		return
	}
	flow := 0.0
	for _, c := range ys.Coolers {
		if c {
			flow += ys.CoolSet * ys.Cons[PCoolers].Ratio()
		}
	}
	k := int(g.now * (2 + 4*flow))
	pipe := func(xx, yy int, hot bool, i int) {
		c := uiCyan
		if hot {
			c = uiWarn
		}
		ch := "═"
		if flow > 0 && (i+k)%4 == 0 {
			ch = "●"
		}
		txt(ov, xx, yy, ch, c, uiPanel)
	}
	l := w - 2
	txt(ov, x, y, "▣", uiWarn, uiPanel)
	for i := 1; i < l; i++ {
		pipe(x+i, y, true, -i)
	}
	txt(ov, x+l, y, "▣", uiCyan, uiPanel)
	if h > 1 {
		for i := 1; i < l; i++ {
			pipe(x+i, y+1, false, i)
		}
		txt(ov, x, y+1, "◀", uiCyan, uiPanel)
	}
	lab := " HOT → COOLERS → RADIATORS "
	if len(lab) < l {
		txt(ov, x+(w-len(lab))/2, y, lab, uiLabel, uiPanel)
	}
}

// ---------------------------------------------------------------------------
// QUANTUM

func (g *Game) pageQuantum(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	topH := clampI(h*50/100, 12, 16)
	dw := w * 30 / 100
	ix, iy, iw, ih := box(ov, x, y, dw, topH, "DRIVE STATUS")
	cv := NewCanvas(ix, iy, iw, ih-3, uiPanel)
	f := 0.0
	label := "STANDBY"
	col := uiGood
	switch s.QS {
	case QSpool:
		f = clamp(g.Effects.Spool, 0, 1)
		label = fmt.Sprintf("SPOOLING %3.0f%%", f*100)
		col = uiWarn
	case QTravel:
		f = clamp(s.QV/math.Max(s.QVmax, 1e-9), 0, 1)
		label = "IN TRANSIT " + fmtSpeed(s.QV)
		col = uiCyan
	}
	if !ys.Cons[PQuantum].On {
		label, col = "BREAKER OPEN", uiBad
	}
	dial(cv, f, 0, false, func(t float64) [3]uint8 { return mixC(uiCyan, uiViolet, t) })
	cv.Blit(ov)
	txt(ov, ix+(iw-len([]rune(label)))/2, iy+ih-3, label, col, uiPanel)
	txt(ov, ix, iy+ih-2, "Drive temp", uiLabel, uiPanel)
	rtxt(ov, ix+iw, iy+ih-2, fmtK(ys.Temp[TQuantum]), tempCol(ys, TQuantum), uiPanel)
	txt(ov, ix, iy+ih-1, "Power", uiLabel, uiPanel)
	rtxt(ov, ix+iw, iy+ih-1, fmtMW(ys.Cons[PQuantum].Supply)+" "+pct(ys.QDFactor), uiValue, uiPanel)

	// route
	rw := w - dw
	ix, iy, iw, ih = box(ov, x+dw, y, rw, topH, "ROUTE PLANNER")
	row := iy
	kv := func(k, v string, c [3]uint8) {
		if row < iy+ih {
			kvRow(ov, ix, row, iw, k, v, uiLabel, c)
			row++
		}
	}
	segBarRow := func(label string, fNow, fAfter float64) {
		if row >= iy+ih {
			return
		}
		txt(ov, ix, row, label, uiLabel, uiPanel)
		bw := iw - 24
		for i := 0; i < bw; i++ {
			t := (float64(i) + 0.5) / float64(bw)
			c := uiGood
			switch {
			case t > fNow:
				c = scaleC(uiGood, 0.15)
			case t > fAfter:
				c = uiWarn
			}
			txt(ov, ix+14+i, row, "▮", c, uiPanel)
		}
		rtxt(ov, ix+iw, row, fmt.Sprintf("%3.0f%%→%3.0f%%", fNow*100, math.Max(fAfter, 0)*100), uiValue, uiPanel)
		row++
	}
	t := g.Target
	if t == nil {
		kv("Destination", "none — select with ←→ or N", uiWarn)
	} else {
		jump := t.Sys != s.Sys
		dest := g.targetPos(t, s)
		dist := dest.Sub(s.Pos()).Len()
		if jump {
			dist = t.Abs().Sub(s.Sys.Pos.Add(s.Pos())).Len()
		}
		kv("Destination", t.Name+" ("+t.Kind.String()+")", uiAccent)
		if jump {
			kv("System", t.Sys.Name, uiValue)
		}
		kv("Distance", fmtDist(dist), uiValue)
		kv("Light time", fmtDur(dist/CLight), uiValue)
		cost := fuelCost(s, dist, jump)
		v := s.Spec.QSpeed * CLight * ys.QSpeedSet
		mode := "Quantum cruise"
		if jump {
			v = math.Max(dist/18, s.Spec.QSpeed*CLight)
			mode = "FOLD JUMP"
		}
		kv("Mode", mode, map[bool][3]uint8{true: uiViolet, false: uiCyan}[jump])
		eta := dist/v + 1.5*v/(v/3)/2
		if jump {
			eta = 18 + 6
		}
		kv("Cruise speed", fmtSpeed(v), uiValue)
		kv("ETA", fmtDur(eta), uiValue)
		cc := uiGood
		if cost > s.Fuel {
			cc = uiBad
		}
		kv("Fuel required", fmt.Sprintf("%.2f%%", cost), cc)
		segBarRow("Quantum fuel", s.Fuel/100, (s.Fuel-cost)/100)
		ok := cost <= s.Fuel && ys.Cons[PQuantum].On
		reason := "READY TO ENGAGE (B)"
		switch {
		case !ys.Cons[PQuantum].On:
			reason = "DRIVE BREAKER OPEN"
		case cost > s.Fuel:
			reason = "INSUFFICIENT FUEL"
		case s.Landed:
			reason, ok = "LIFT OFF FIRST", false
		case s.Ref.Atmo != nil && s.Ref.Kind != KStar && s.Altitude() < s.Ref.Atmo.H*0.6 && t.Kind != KCity:
			reason, ok = "INSIDE ATMOSPHERE", false
		}
		if s.QS != QIdle {
			reason, ok = qsName(s), true
		}
		row++
		kv("Status", reason, map[bool][3]uint8{true: uiGood, false: uiBad}[ok])
		ae := s.alignError(g) / deg
		kv("Alignment error", fmt.Sprintf("%.1f°", ae), map[bool][3]uint8{true: uiGood, false: uiWarn}[ae < 2])
	}

	// star chart
	gy := y + topH
	ix, iy, iw, ih = box(ov, x, gy, w, h-topH, "FOLD RANGE · LOCAL STARS (ECLIPTIC PROJECTION)")
	g.starChart(ix, iy, iw, ih)
}

func (g *Game) starChart(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	cur := s.Sys
	rangeLY := s.Spec.JumpRange * s.Fuel / 100
	// scale: fit the farthest system within 2x range, at least 12 ly
	far := 0.0
	for _, o := range g.U.Systems {
		d := o.Pos.Sub(cur.Pos).Len() / LY
		if d < 60 {
			far = math.Max(far, d)
		}
	}
	span := math.Max(math.Min(far*1.1, math.Max(rangeLY*1.15, 14)), 6)
	cv := NewCanvas(x, y, w, h, uiPanel)
	pw, ph := float64(cv.PW()), float64(cv.PH())
	cx, cy := pw/2, ph/2
	sc := math.Min(pw/2, ph/2) / span
	// distance rings
	for _, r := range []float64{1, 2, 5, 10, 20, 50, 100} {
		if r > span {
			break
		}
		cv.Ring(cx, cy, r*sc, mixC(uiPanel, uiFrame, 0.6))
	}
	// jump range
	if rangeLY*sc > 2 {
		n := int(rangeLY*sc*8) + 30
		for i := 0; i < n; i++ {
			if (i/3)%2 == 0 {
				a := float64(i) / float64(n) * 2 * math.Pi
				cv.Set(int(cx+math.Cos(a)*rangeLY*sc), int(cy+math.Sin(a)*rangeLY*sc), uiViolet)
			}
		}
	}
	type lab struct {
		x, y int
		s    string
		c    [3]uint8
	}
	var labs []lab
	for _, o := range g.U.Systems {
		rel := o.Pos.Sub(cur.Pos).Mul(1 / LY)
		px, py := cx+rel.X*sc, cy-rel.Y*sc
		if px < 0 || py < 0 || px >= pw || py >= ph {
			continue
		}
		col := Blackbody(o.Star.Temp)
		c8 := [3]uint8{uint8(clamp(float64(col.R), 0, 1) * 255), uint8(clamp(float64(col.G), 0, 1) * 255), uint8(clamp(float64(col.B), 0, 1) * 255)}
		cv.Glow(px, py, 3, c8, 0.6)
		cv.Set(int(px), int(py), [3]uint8{255, 255, 255})
		d := rel.Len()
		lc := uiLabel
		if o == cur {
			lc = uiGood
		} else if d <= rangeLY {
			lc = uiValue
		} else {
			lc = uiDim
		}
		if g.Target != nil && g.Target.Sys == o && o != cur {
			lc = uiAccent
		}
		name := o.Name
		if o != cur {
			name += fmt.Sprintf(" %.1f", d)
		} else {
			name = "◉ " + name + " (here)"
		}
		labs = append(labs, lab{x + int(px) + 1, y + int(py)/2, name, lc})
	}
	cv.Blit(ov)
	// place labels right of the star, else left of it, else drop them
	occ := map[[2]int]bool{}
	free := func(lx, ly, n int) bool {
		if lx < x || lx+n > x+w || ly < y || ly >= y+h-1 {
			return false
		}
		for i := -1; i <= n; i++ {
			if occ[[2]int{lx + i, ly}] {
				return false
			}
		}
		return true
	}
	pri := func(l lab) int {
		if l.c == uiGood || l.c == uiAccent {
			return 1
		}
		return 0
	}
	sort.SliceStable(labs, func(i, j int) bool { return pri(labs[i]) > pri(labs[j]) })
	for _, l := range labs {
		n := len([]rune(l.s))
		lx := l.x
		if !free(lx, l.y, n) {
			lx = l.x - n - 2
			if !free(lx, l.y, n) {
				continue
			}
		}
		for i := 0; i < n; i++ {
			occ[[2]int{lx + i, l.y}] = true
		}
		txt(ov, lx, l.y, l.s, l.c, uiPanel)
	}
	txt(ov, x, y+h-1, fmt.Sprintf("╌ fold range %.1f ly at %.0f%% fuel   rings: 1·2·5·10·20·50 ly", rangeLY, s.Fuel), uiViolet, uiPanel)
}

// ---------------------------------------------------------------------------
// NAVIGATION

type orbitEl struct {
	a, e, inc, raan, argp, nu, p       float64
	period, pe, ap, tPe, tAp           float64
	vCirc, vEsc, speed, radius, energy float64
	P, Q, H                            Vec3
	ok                                 bool
}

func elements(ref *Body, r, v Vec3) orbitEl {
	var o orbitEl
	mu := ref.GM
	if mu <= 0 || r.Len() == 0 {
		return o
	}
	o.ok = true
	rl := r.Len()
	o.radius = rl
	o.speed = v.Len()
	h := r.Cross(v)
	hm := h.Len()
	o.H = h
	ev := v.Cross(h).Mul(1 / mu).Sub(r.Mul(1 / rl))
	o.e = ev.Len()
	o.energy = v.Len2()/2 - mu/rl
	if math.Abs(o.energy) > 1e-12 {
		o.a = -mu / (2 * o.energy)
	} else {
		o.a = math.Inf(1)
	}
	o.p = hm * hm / mu
	z := ref.AZ
	if ref.Kind == KStar || z.Len2() == 0 {
		z = V(0, 0, 1)
	}
	x := ref.AX
	yv := ref.AY
	if ref.Kind == KStar || x.Len2() == 0 {
		x, yv = V(1, 0, 0), V(0, 1, 0)
	}
	if hm > 0 {
		o.inc = math.Acos(clamp(h.Dot(z)/hm, -1, 1))
	}
	n := z.Cross(h)
	if n.Len2() > 1e-12 {
		o.raan = math.Atan2(n.Dot(yv), n.Dot(x))
		if o.e > 1e-6 {
			o.argp = math.Acos(clamp(n.Norm().Dot(ev.Norm()), -1, 1))
			if ev.Dot(z) < 0 {
				o.argp = 2*math.Pi - o.argp
			}
		}
	}
	if o.e > 1e-6 {
		o.P = ev.Norm()
	} else {
		o.P = r.Norm()
	}
	if hm > 0 {
		o.Q = h.Cross(o.P).Norm()
	} else {
		o.Q = V(0, 0, 1).Cross(o.P).Norm()
	}
	o.nu = math.Atan2(r.Dot(o.Q), r.Dot(o.P))
	R := ref.Radius
	o.pe = o.p/(1+o.e) - R
	if o.e < 1 {
		o.ap = o.p/(1-o.e) - R
		o.period = 2 * math.Pi * math.Sqrt(o.a*o.a*o.a/mu)
		E := 2 * math.Atan(math.Sqrt((1-o.e)/(1+o.e))*math.Tan(o.nu/2))
		M := E - o.e*math.Sin(E)
		nn := math.Sqrt(mu / (o.a * o.a * o.a))
		o.tPe = math.Mod(2*math.Pi-M, 2*math.Pi) / nn
		o.tAp = math.Mod(math.Pi-M+4*math.Pi, 2*math.Pi) / nn
	} else {
		o.ap = math.Inf(1)
		o.period = math.Inf(1)
		F := 2 * math.Atanh(clamp(math.Sqrt((o.e-1)/(o.e+1))*math.Tan(o.nu/2), -0.999999, 0.999999))
		M := o.e*math.Sinh(F) - F
		nn := math.Sqrt(mu / math.Pow(-o.a, 3))
		o.tPe = -M / nn
		o.tAp = math.Inf(1)
	}
	o.vCirc = math.Sqrt(mu / rl)
	o.vEsc = math.Sqrt(2 * mu / rl)
	return o
}

func (g *Game) pageNav(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ys := s.Subs
	el := elements(s.Ref, s.Rel, s.RelVel)
	topH := clampI(h*58/100, 14, 24)
	ow := w * 50 / 100
	ix, iy, iw, ih := box(ov, x, y, ow, topH, "ORBIT · "+strings.ToUpper(s.Ref.Name)+" (ORBIT PLANE)")
	g.orbitDiagram(ix, iy, iw, ih, el)
	nbw := w - ow
	ix, iy, iw, ih = box(ov, x+ow, y, nbw, topH, "ATTITUDE · NAVBALL")
	g.navball(ix, iy, iw, ih)

	// elements
	bh := h - topH
	ew := w * 36 / 100
	ix, iy, iw, ih = box(ov, x, y+topH, ew, bh, "ORBITAL ELEMENTS")
	row := iy
	kv := func(k, v string, c [3]uint8) {
		if row < iy+ih {
			kvRow(ov, ix, row, iw, k, v, uiLabel, c)
			row++
		}
	}
	alt := func(v float64) string {
		if math.IsInf(v, 0) {
			return "escape"
		}
		return fmtDist(v)
	}
	if s.Landed {
		kv("Status", "LANDED on "+s.Ref.Name, uiGood)
	}
	peC := uiValue
	if el.pe < 0 && s.Ref.Kind != KStar {
		peC = uiBad
	} else if s.Ref.Atmo != nil && el.pe < s.Ref.Atmo.H*0.7 {
		peC = uiWarn
	}
	kv("Periapsis alt.", alt(el.pe), peC)
	kv("Apoapsis alt.", alt(el.ap), uiValue)
	kv("Eccentricity", fmt.Sprintf("%.4f", el.e), map[bool][3]uint8{true: uiWarn, false: uiValue}[el.e >= 1])
	kv("Inclination", fmt.Sprintf("%.2f°", el.inc/deg), uiValue)
	kv("Semi-major axis", alt(el.a), uiValue)
	kv("Period", fmtDur(el.period), uiValue)
	kv("To Pe / Ap", fmtDur(el.tPe)+" / "+fmtDur(el.tAp), uiValue)
	kv("Orbital speed", fmtSpeed(el.speed), uiValue)
	kv("V circ / esc", fmtSpeed(el.vCirc)+" / "+fmtSpeed(el.vEsc), uiValue)

	// maneuver & target
	ix, iy, iw, ih = box(ov, x+ew, y+topH, w-ew, bh, "MANEUVER · TARGET")
	row = iy
	half := iw/2 - 1
	// circularize
	rh := s.Rel.Norm()
	vt := s.RelVel.Sub(rh.Mul(s.RelVel.Dot(rh)))
	if vt.Len2() < 1e-12 {
		vt = circularVel(s.Ref, s.Rel)
	}
	dvC := vt.Norm().Mul(el.vCirc).Sub(s.RelVel).Len()
	accN := s.Spec.AccFwd * ys.ModeThrust() * ys.Limiter * s.Spec.Mass / s.MassT() / 1000
	burn := func(dv float64) string {
		if accN <= 0 {
			return "—"
		}
		return fmtDur(dv / accN)
	}
	mkv := func(col int, k, v string, c [3]uint8) {
		xx := ix + col*(half+2)
		kvRow(ov, xx, row, half, k, v, uiLabel, c)
	}
	mkv(0, "Δv circularize", fmtSpeed(dvC), uiAccent)
	mkv(1, "Burn time", burn(dvC), uiValue)
	row++
	mkv(0, "Δv to escape", fmtSpeed(math.Max(0, el.vEsc-el.speed)), uiValue)
	mkv(1, "Δv available", fmt.Sprintf("%.1f km/s", s.DeltaV()), uiValue)
	row++
	mkv(0, "Hold", holdNames[ys.Hold], uiAccent)
	mkv(1, "Altitude", fmtDist(s.Altitude()), uiValue)
	row += 2
	t := g.Target
	if t == nil {
		txt(ov, ix, row, "No target — select on the left or press N", uiDim, uiPanel)
		return
	}
	txt(ov, ix, row, "TARGET  "+t.Name, uiAccent, uiPanel)
	rtxt(ov, ix+iw, row, t.Kind.String(), uiDim, uiPanel)
	row++
	tp := g.targetPos(t, s)
	rel := tp.Sub(s.Pos())
	dist := rel.Len()
	var rv Vec3
	if t.Sys == s.Sys {
		rv = t.Vel.Sub(s.Vel())
	} else {
		rel = t.Abs().Sub(s.Sys.Pos.Add(s.Pos()))
		dist = rel.Len()
	}
	closing := 0.0
	if dist > 0 {
		closing = -rv.Dot(rel) / dist
	}
	d := rel.Norm()
	bx, by, bz := d.Dot(s.Q.Right()), d.Dot(s.Q.Fwd()), d.Dot(s.Q.Up())
	brg := math.Atan2(bx, by) / deg
	elv := math.Asin(clamp(bz, -1, 1)) / deg
	mkv(0, "Distance", fmtDist(dist), uiValue)
	mkv(1, "Light time", fmtDur(dist/CLight), uiValue)
	row++
	mkv(0, "Closing", fmtSpeed(closing), map[bool][3]uint8{true: uiGood, false: uiWarn}[closing >= 0])
	mkv(1, "Rel. velocity", fmtSpeed(rv.Len()), uiValue)
	row++
	mkv(0, "Bearing", fmt.Sprintf("%+.1f°", brg), uiValue)
	mkv(1, "Elevation", fmt.Sprintf("%+.1f°", elv), uiValue)
	row++
	eta := "—"
	if closing > 1e-6 {
		eta = fmtDur(dist / closing)
	}
	mkv(0, "ETA (current)", eta, uiValue)
	mkv(1, "Δv match vel.", fmtSpeed(rv.Len()), uiValue)
	row++
	if row < iy+ih {
		mkv(0, "Match burn", burn(rv.Len()), uiValue)
		if t.Kind != KCity && t.GM > 0 {
			mkv(1, "Target g", fmt.Sprintf("%.2f g", t.GM/(t.Radius*t.Radius)*1000/g0), uiValue)
		}
	}
}

// orbitDiagram plots the osculating orbit in its own plane.
func (g *Game) orbitDiagram(x, y, w, h int, el orbitEl) {
	ov := g.Ov
	s := g.Ship
	ref := s.Ref
	b := NewBraille(x, y, w, h-1)
	dw, dh := float64(b.DW()), float64(b.DH())
	if !el.ok {
		return
	}
	// extent
	ext := el.radius * 1.3
	if el.e < 1 && !math.IsInf(el.ap, 0) {
		ext = math.Max(ext, (el.ap+ref.Radius)*1.1)
	} else {
		ext = math.Max(ext, el.radius*2.2)
	}
	ext = math.Max(ext, ref.Radius*1.25)
	if ref.SOI > 0 && !math.IsInf(ref.SOI, 0) {
		ext = math.Min(ext, ref.SOI*1.05)
	}
	// centre the ellipse: offset by -a*e along P for bound orbits
	off := 0.0
	if el.e < 1 && !math.IsInf(el.ap, 0) && (el.ap+ref.Radius)*1.1 > el.radius*1.3 {
		off = -el.a * el.e * 0.5
	}
	// terminal cells are ~2:1, braille dots are 2x4 per cell: dots are square-ish
	sc := math.Min(dw/2, dh/2) / ext
	cx, cy := dw/2-off*sc, dh/2
	pt := func(xx, yy float64) (float64, float64) { return cx + xx*sc, cy - yy*sc }
	// body
	px, py := pt(0, 0)
	b.Circle(px, py, ref.Radius*sc, ref.Radius*sc, uiCyan, 0)
	if ref.Atmo != nil && ref.Kind != KStar {
		ra := (ref.Radius + ref.Atmo.H*0.7) * sc
		b.Circle(px, py, ra, ra, scaleC(uiCyan, 0.5), 2)
	}
	if ref.SOI > 0 && ref.SOI*sc < dw {
		b.Circle(px, py, ref.SOI*sc, ref.SOI*sc, uiDim, 3)
	}
	// orbit
	var lx, ly float64
	first := true
	nuMax := math.Pi
	if el.e >= 1 {
		nuMax = math.Acos(-1/el.e) * 0.98
	}
	for i := 0; i <= 720; i++ {
		nu := -nuMax + 2*nuMax*float64(i)/720
		r := el.p / (1 + el.e*math.Cos(nu))
		if r < 0 || r > ext*3 {
			first = true
			continue
		}
		qx, qy := pt(r*math.Cos(nu), r*math.Sin(nu))
		inside := r < ref.Radius
		col := uiAccent
		if inside {
			col = uiBad
		}
		if !first {
			b.Line(lx, ly, qx, qy, col)
		}
		lx, ly, first = qx, qy, false
	}
	b.Blit(ov, uiPanel)
	cell := func(xx, yy float64) (int, int) { return x + int(xx)/2, y + int(yy)/4 }
	mark := func(nu float64, ch string, col [3]uint8, label string) {
		r := el.p / (1 + el.e*math.Cos(nu))
		if r <= 0 || r > ext*1.5 {
			return
		}
		qx, qy := pt(r*math.Cos(nu), r*math.Sin(nu))
		cx2, cy2 := cell(qx, qy)
		if cx2 < x || cy2 < y || cx2 >= x+w || cy2 >= y+h-1 {
			return
		}
		txt(ov, cx2, cy2, ch, col, uiPanel)
		if label != "" {
			txt(ov, cx2+1, cy2, label, col, uiPanel)
		}
	}
	if el.e > 0.002 {
		mark(0, "◆", uiGood, "Pe")
		if el.e < 1 {
			mark(math.Pi, "◆", uiViolet, "Ap")
		}
	}
	mark(el.nu, "▲", uiValue, " YOU")
	// target in the same SOI
	if t := g.Target; t != nil && t.Sys == s.Sys && t != ref && t.Kind != KCity {
		tr := t.Pos.Sub(ref.Pos)
		if tr.Len() < ext*1.5 {
			qx, qy := pt(tr.Dot(el.P), tr.Dot(el.Q))
			cx2, cy2 := cell(qx, qy)
			if cx2 >= x && cy2 >= y && cx2 < x+w && cy2 < y+h-1 {
				txt(ov, cx2, cy2, "✛", uiAccent, uiPanel)
				txt(ov, cx2+1, cy2, t.Name, uiAccent, uiPanel)
			}
		}
	}
	txt(ov, x, y+h-1, fmt.Sprintf("scale %s across · ━ orbit  ◆ apsides  ▲ ship", fmtDist(ext*2)), uiDim, uiPanel)
}

// navball renders an attitude sphere: sky above the local horizon, ground below,
// with prograde/retrograde/normal/radial/target markers.
func (g *Game) navball(x, y, w, h int) {
	ov := g.Ov
	s := g.Ship
	ref := s.Ref
	infoW := 22
	bw := w - infoW
	cv := NewCanvas(x, y, bw, h, uiPanel)
	pw, ph := float64(cv.PW()), float64(cv.PH())
	R := math.Min(pw, ph)/2 - 1
	cx, cy := pw/2, ph/2
	up := s.Rel.Norm()
	north := ref.AZ
	if ref.Kind == KStar || north.Len2() == 0 {
		north = V(0, 0, 1)
	}
	north = north.Sub(up.Mul(north.Dot(up)))
	if north.Len2() < 1e-9 {
		north = ref.AX.Sub(up.Mul(ref.AX.Dot(up)))
	}
	north = north.Norm()
	east := north.Cross(up).Norm()
	sky := [3]uint8{40, 110, 190}
	ground := [3]uint8{130, 85, 45}
	for py := 0; py < cv.PH(); py++ {
		for px := 0; px < cv.PW(); px++ {
			nx := (float64(px) + 0.5 - cx) / R
			ny := -(float64(py) + 0.5 - cy) / R
			d2 := nx*nx + ny*ny
			if d2 > 1 {
				continue
			}
			nz := math.Sqrt(1 - d2)
			world := s.Q.Rotate(Vec3{nx, nz, ny})
			el := math.Asin(clamp(world.Dot(up), -1, 1))
			hdg := math.Atan2(world.Dot(east), world.Dot(north))
			c := sky
			if el < 0 {
				c = ground
			}
			c = mixC(c, scaleC(c, 1.5), 1-math.Abs(el)/(math.Pi/2))
			// grid
			eld := el / deg
			if math.Abs(math.Mod(eld+900, 30)) < 1.2 || math.Abs(math.Mod(eld+900, 30)-30) < 1.2 {
				c = mixC(c, [3]uint8{230, 235, 240}, 0.45)
			}
			hd := hdg / deg
			if math.Abs(eld) < 80 && (math.Abs(math.Mod(hd+720, 45)) < 1.5 || math.Abs(math.Mod(hd+720, 45)-45) < 1.5) {
				c = mixC(c, [3]uint8{230, 235, 240}, 0.3)
			}
			if math.Abs(eld) < 1.0 {
				c = [3]uint8{250, 250, 250}
			}
			c = scaleC(c, 0.45+0.55*nz)
			cv.Set(px, py, c)
		}
	}
	cv.Ring(cx, cy, R+0.5, uiFrame)
	cv.Blit(ov)
	type mk struct {
		v   Vec3
		ch  string
		col [3]uint8
	}
	var marks []mk
	if s.RelVel.Len2() > 1e-12 {
		pv := s.RelVel.Norm()
		marks = append(marks, mk{pv, "⊕", [3]uint8{255, 230, 60}}, mk{pv.Neg(), "⊗", [3]uint8{255, 230, 60}})
	}
	n := s.Rel.Cross(s.RelVel)
	if n.Len2() > 1e-12 {
		n = n.Norm()
		marks = append(marks, mk{n, "▲", uiViolet}, mk{n.Neg(), "▼", uiViolet})
	}
	marks = append(marks, mk{up, "◎", uiCyan}, mk{up.Neg(), "◉", uiCyan})
	if t := g.Target; t != nil {
		tv := g.targetPos(t, s).Sub(s.Pos())
		if t.Sys != s.Sys {
			tv = t.Abs().Sub(s.Sys.Pos.Add(s.Pos()))
		}
		if tv.Len2() > 0 {
			marks = append(marks, mk{tv.Norm(), "◆", [3]uint8{255, 100, 220}})
		}
	}
	for _, m := range marks {
		bx, by, bz := m.v.Dot(s.Q.Right()), m.v.Dot(s.Q.Fwd()), m.v.Dot(s.Q.Up())
		if by < 0 {
			continue
		}
		px, py := cx+bx*R, cy-bz*R
		cxl, cyl := x+int(px), y+int(py)/2
		bg := cv.Get(int(px), (cyl-y)*2+1)
		txt(ov, cxl, cyl, m.ch, m.col, bg)
	}
	// nose marker
	ccx, ccy := x+int(cx), y+int(cy)/2
	bg := cv.Get(int(cx), (ccy-y)*2+1)
	txt(ov, ccx-1, ccy, "━", uiAccent, bg)
	txt(ov, ccx, ccy, "◆", uiAccent, bg)
	txt(ov, ccx+1, ccy, "━", uiAccent, bg)
	// attitude readout
	f := s.Q.Fwd()
	pitch := math.Asin(clamp(f.Dot(up), -1, 1)) / deg
	hdg := math.Mod(math.Atan2(f.Dot(east), f.Dot(north))/deg+360, 360)
	// roll: angle of the ship's up around the nose relative to the vertical plane
	hzRight := f.Cross(up)
	roll := 0.0
	if hzRight.Len2() > 1e-9 {
		hzRight = hzRight.Norm()
		roll = math.Atan2(-s.Q.Up().Dot(hzRight), s.Q.Up().Dot(up.Sub(f.Mul(f.Dot(up))).Norm())) / deg
	}
	ix := x + bw + 1
	row := y
	kv := func(k, v string, c [3]uint8) {
		if row < y+h {
			kvRow(ov, ix, row, x+w-ix, k, v, uiLabel, c)
			row++
		}
	}
	kv("HEADING", fmt.Sprintf("%05.1f°", hdg), uiValue)
	kv("PITCH", fmt.Sprintf("%+05.1f°", pitch), uiValue)
	kv("ROLL", fmt.Sprintf("%+05.1f°", roll), uiValue)
	vs := s.RelVel.Sub(s.airVel()).Dot(up) * 1000
	kv("VERT. SPEED", fmt.Sprintf("%+.0f m/s", vs), uiValue)
	gs := s.RelVel.Sub(s.airVel())
	gs = gs.Sub(up.Mul(gs.Dot(up)))
	kv("GND SPEED", fmtSpeed(gs.Len()), uiValue)
	kv("ALTITUDE", fmtDist(s.Altitude()), uiValue)
	row++
	legend := []struct {
		ch, name string
		c        [3]uint8
	}{
		{"⊕", "prograde", [3]uint8{255, 230, 60}}, {"⊗", "retrograde", [3]uint8{255, 230, 60}},
		{"▲", "normal", uiViolet}, {"◎", "radial out", uiCyan}, {"◆", "target", [3]uint8{255, 100, 220}},
	}
	for _, l := range legend {
		if row >= y+h {
			break
		}
		txt(ov, ix, row, l.ch, l.c, uiPanel)
		txt(ov, ix+2, row, l.name, uiDim, uiPanel)
		row++
	}
}

func pick(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}
