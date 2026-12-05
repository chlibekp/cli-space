package main

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"
)

type msg struct {
	text string
	t    float64
}

type NPC struct {
	Name     string
	Mesh     *Mesh
	Anchor   *Body
	R, W, Ph float64
	Axis     Quat
	Len      float64
}

type navItem struct {
	b      *Body
	label  string
	depth  int
	header bool
}

const (
	CamCockpit = iota
	CamChase
	CamOrbit
	numCams
)

var camNames = []string{"Cockpit", "Chase", "Orbit"}

var warpLevels = []float64{1, 10, 100, 1000, 1e4, 1e5, 1e6}
var fovLevels = []float64{15, 30, 50, 75, 100}

type Effects struct {
	Spool float64
}

type Game struct {
	U       *Universe
	R       *Renderer
	T       *Term
	Ship    *Ship
	SimT    float64
	WarpIdx int
	Paused  bool
	Target  *Body
	Cam     int
	camQ    Quat
	camOrb  float64
	FOVIdx  int
	Msgs    []msg
	Effects Effects
	Ov      *Overlay
	now     float64
	held    map[string]float64
	kitty   bool

	MouseFlight bool
	MX, MY      int

	NavOpen   bool
	NavSel    int
	NavFilter string
	navItems  []navItem
	HelpOpen  bool
	MapOpen   bool
	MapZoom   float64
	MapCenter int
	Con       Console
	Land      landInfo
	Snd       audioState
	MuteStart bool

	RScale    float64 // native pixel mode: screen pixels per rendered pixel
	fps       float64
	workEMA   float64 // smoothed time spent per frame (s)
	slowFor   float64 // seconds spent well over the frame budget
	slowNoted bool
	quitArmed float64
	Quit      bool
	NPCs      []*NPC

	Foot        *Foot // walking around (nil while at the controls)
	Fleet       []*Ship
	Stations    map[*Body]*StationInfo
	runToggle   bool
	frameDt     float64
	startDocked bool
	lookDX      float64
	lookDY      float64

	Title         bool
	TitleShip     int
	TitleLoc      int
	lastRealT     time.Time
	mapScale      float64
	mapCenterName string
}

func (g *Game) Msg(s string) {
	g.Msgs = append(g.Msgs, msg{s, g.now})
	if len(g.Msgs) > 6 {
		g.Msgs = g.Msgs[len(g.Msgs)-6:]
	}
}

func (g *Game) Warp() float64 { return warpLevels[g.WarpIdx] }

func NewGame(u *Universe) *Game {
	g := &Game{U: u, R: NewRenderer(u), held: map[string]float64{}, FOVIdx: 3, Cam: CamChase, MapZoom: 1}
	g.SimT = simTimeFromUnix(time.Now())
	g.camQ = QIdent()
	g.makeNPCs()
	return g
}

// sunlitStations re-phases the (fictional) stations so that they are over the day
// side of their planet when the session starts.
func (g *Game) sunlitStations() {
	g.U.Update(g.SimT)
	for _, b := range g.U.Bodies {
		if b.Kind != KStation || b.Parent == nil {
			continue
		}
		L := b.Sys.Star.Pos.Sub(b.Parent.Pos).Norm()
		best, bestV := 0.0, -10.0
		for ph := 0.0; ph < 360; ph += 2 {
			b.Orbit.Phase = ph
			d := b.relPos(g.SimT).Norm()
			v := -math.Abs(d.Dot(L) - math.Cos(55*deg))
			if d.Dot(L) > 0 && v > bestV {
				best, bestV = ph, v
			}
		}
		b.Orbit.Phase = best
	}
	g.U.Update(g.SimT)
}

func (g *Game) makeNPCs() {
	names := []string{"MSV Tern", "Corvane Lark", "BMI Ox-7", "Halvorsen Wren", "Pilgrim", "Kittiwake", "Long Haul 12", "Mercy Run", "Sparrowhawk", "Driftwood"}
	k := 0
	add := func(anchor string, n int) {
		a := g.U.Find(anchor)
		if a == nil {
			return
		}
		for i := 0; i < n; i++ {
			spec := ShipSpecs[k%len(ShipSpecs)]
			ax := QAxisAngle(V(math.Sin(float64(k)), math.Cos(float64(k)*1.7), 0.5), float64(k)*0.9+0.3)
			r := 1.5 + float64((k*7)%5)*0.9
			g.NPCs = append(g.NPCs, &NPC{Name: names[k%len(names)], Mesh: spec.MakeMesh(), Anchor: a, R: r,
				W: (0.09 / r) * (1 + 0.3*float64(k%3)) * float64(1-2*(k%2)), Ph: float64(k) * 1.3, Axis: ax, Len: spec.Length})
			k++
		}
	}
	add("Meridian Station", 5)
	add("Ares Gate", 3)
	add("Selene Relay", 2)
	add("Cassini Deep", 2)
}

func (n *NPC) state(t float64) (Vec3, Quat) {
	th := n.Ph + n.W*t
	p := n.Axis.Rotate(V(n.R*math.Cos(th), n.R*math.Sin(th), 0))
	tan := n.Axis.Rotate(V(-math.Sin(th), math.Cos(th), 0)).Mul(math.Copysign(1, n.W))
	up := n.Axis.Rotate(V(0, 0, 1))
	return n.Anchor.Pos.Add(p), QLookAt(tan, up)
}

// ---------------------------------------------------------------------------
// Start locations

type StartLoc struct {
	Name, Desc string
}

var StartLocs = []StartLoc{
	{"Meridian Station, docked", "On foot in the concourse, your fleet at the gates"},
	{"Meridian Station", "Low Earth orbit, 420 km"},
	{"Selene Relay", "Polar lunar orbit"},
	{"Ares Gate", "Low Mars orbit"},
	{"Cassini Deep", "Outside Saturn's rings"},
	{"London Heathrow", "Landed on Earth"},
	{"Proxima b", "4.25 light years from home"},
	{"TRAPPIST-1e", "40 light years from home"},
}

func (g *Game) Spawn(specIdx, loc int) {
	s := NewShip(ShipSpecs[specIdx])
	g.Ship = s
	u := g.U
	u.Update(g.SimT)
	placeNear := func(name string, back, up float64) {
		st := u.Find(name)
		p := st.Parent
		s.Sys = st.Sys
		s.Ref = p
		rel := st.Pos.Sub(p.Pos)
		vel := st.Vel.Sub(p.Vel)
		radial := rel.Norm()
		along := vel.Norm()
		s.Rel = rel.Add(along.Mul(-back)).Add(radial.Mul(up))
		s.RelVel = vel
		s.Frame = vel
		s.Q = QLookAt(st.Pos.Sub(p.Pos.Add(s.Rel)), radial)
		g.Target = st
	}
	g.startDocked = loc == 0
	if loc == 0 {
		placeNear("Meridian Station", 3.2, 0.5)
	}
	switch loc - 1 {
	case 0:
		placeNear("Meridian Station", 3.2+s.Spec.Length/1000*4, 0.5)
	case 1:
		placeNear("Selene Relay", 2.5+s.Spec.Length/1000*4, 0.4)
	case 2:
		placeNear("Ares Gate", 3+s.Spec.Length/1000*4, 0.5)
	case 3:
		placeNear("Cassini Deep", 3.5+s.Spec.Length/1000*4, 0.6)
	case 4:
		e := u.Find("Earth")
		s.Sys, s.Ref = e.Sys, e
		s.landLoc = latLonVec(51.47, -0.45).Mul(e.Radius * (1 - e.Flat*math.Pow(math.Sin(51.47*deg), 2)))
		s.Rel = e.LocalToWorld(s.landLoc)
		s.Landed = true
		// heading west along the runway
		up := s.Rel.Norm()
		west := e.AZ.Cross(up).Norm().Neg()
		q := QLookAt(west, up)
		bq := QFromBasis(e.AX, e.AY, e.AZ)
		s.landQ = bq.Conj().Mul(q).Norm()
		s.Q = q
		s.settleLanded() // on the ground, not the ellipsoid
		g.Target = u.Find("Meridian Station")
	case 5, 6:
		name := "Proxima b"
		if loc == 7 {
			name = "TRAPPIST-1e"
		}
		p := u.Find(name)
		s.Sys, s.Ref = p.Sys, p
		L := p.Sys.Star.Pos.Sub(p.Pos).Norm()
		side := L.Cross(V(0, 0, 1)).Norm()
		s.Rel = side.Mul(p.Radius * 2.2).Add(L.Mul(p.Radius * 0.6))
		s.Frame = circularVel(p, s.Rel)
		s.RelVel = s.Frame
		s.Q = QLookAt(p.Pos.Sub(p.Pos.Add(s.Rel)).Add(L.Mul(p.Radius*0.9)), V(0, 0, 1))
		g.Target = p
	}
	if s.Sys == nil {
		s.Sys, s.Ref = u.Sol, u.Sol.Star
		s.Rel = V(AU, 0, 0)
	}
	g.camQ = s.Q
	g.Snd.landed, g.Snd.qs = s.Landed, s.QS // no touchdown sound on spawn
	g.Foot = nil
	g.setupFleet(s)
	if g.startDocked && s.Docked != nil {
		// on foot in the concourse, by the gate where the chosen ship waits
		si := s.Docked
		p := si.Ports[s.DockPort]
		in := si.Int
		f := &Foot{Host: in, St: si, look: -1}
		x := p.Base - p.Out.X*3.5
		f.Pos = V(x, p.Pos.Y, p.Pos.Z-1.1)
		f.Yaw = math.Copysign(math.Pi/2, p.Out.X)
		g.Foot = f
		g.Cam = CamCockpit
		g.Msg(fmt.Sprintf("Welcome to %s. Your %s waits at gate %s. Press H for help.", si.Body.Name, s.Spec.Name, p.Name))
		return
	}
	g.Msg(fmt.Sprintf("%s ready. Press H for help.", s.Spec.Name))
}

// ---------------------------------------------------------------------------
// Input handling

var flightKeys = map[string]bool{"shift": true, "w": true, "s": true, "a": true, "d": true, "r": true, "f": true, "q": true, "e": true,
	"x": true, "up": true, "down": true, "left": true, "right": true, "i": true, "k": true, "j": true, "l": true, "space": true}

func (g *Game) held_(k string) bool { return g.held[k] > g.now }

func (g *Game) HandleEvent(ev Event) {
	if ev.Key == "kitty-ok" {
		g.kitty = true
		return
	}
	if ev.Look {
		if g.Foot != nil {
			g.Foot.Yaw += ev.DX * 0.0024
			g.Foot.Pitch = clamp(g.Foot.Pitch-ev.DY*0.0024, -1.45, 1.45)
		}
		return
	}
	if ev.Mouse {
		g.MX, g.MY = ev.MX, ev.MY
		if ev.MDown && !ev.MMotion && ev.MBtn == 0 && !g.Title {
			g.MouseFlight = !g.MouseFlight
			if g.MouseFlight {
				g.Msg("Mouse flight ON (click to release)")
			} else {
				g.Msg("Mouse flight OFF")
			}
		}
		return
	}
	k := ev.Key
	lk := strings.ToLower(k)
	if ev.Kitty {
		g.kitty = true
	}
	if ev.Release {
		g.held[lk] = 0
		return
	}
	if g.T.Native && (lk == "f7" || lk == "f8" || lk == "f9") {
		if lk == "f9" {
			Post.NoHUD = !Post.NoHUD
			return
		}
		if lk == "f7" {
			Post.Letterbox = !Post.Letterbox
			g.Msg(map[bool]string{true: "Cinema letterbox 2.39:1 on (F7)", false: "Letterbox off"}[Post.Letterbox])
		} else {
			Post.On = !Post.On
			g.Msg(map[bool]string{true: "Film look on: grade, streaks, grain, vignette (F8)", false: "Film look off (F8)"}[Post.On])
		}
		return
	}
	if ev.Ctrl && lk == "c" {
		g.Quit = true
		return
	}
	if g.Title {
		g.titleKey(k)
		return
	}
	if g.NavOpen {
		g.navKey(ev)
		return
	}
	if g.Con.Open && g.consoleKey(ev) {
		return
	}
	if g.Foot != nil && !ev.Repeat && !g.HelpOpen && !g.MapOpen && !g.Con.Open && g.Foot.Menu != 0 {
		g.fleetKey(k)
		return
	}
	if flightKeys[lk] && !(g.MapOpen && (lk == "up" || lk == "down")) {
		if ev.Kitty {
			g.held[lk] = math.Inf(1)
		} else {
			if g.held[lk] > g.now-0.05 {
				g.held[lk] = g.now + 0.11
			} else {
				g.held[lk] = g.now + 0.22
			}
		}
	}
	if ev.Repeat {
		return
	}
	g.quitArmedCheck(k)
	if g.Foot != nil && g.footKeyDown(ev) {
		return
	}
	switch k {
	case "esc":
		if g.HelpOpen || g.MapOpen {
			g.HelpOpen, g.MapOpen = false, false
			return
		}
		if g.now-g.quitArmed < 2.5 {
			g.Quit = true
			return
		}
		g.quitArmed = g.now
		g.Msg("Press Esc again to quit")
	case ";", "f5":
		g.toggleMute()
		return
	case "z", "Z", "f4":
		g.Sfx(sfxOpen, 1)
		g.Con.Open = true
		g.HelpOpen, g.MapOpen = false, false
	case "b", "B":
		g.EngageQuantum()
	case "t":
		g.targetCrosshair()
	case "T":
		g.cycleTarget(1)
	case "n", "N", "f2":
		g.openNav()
	case "tab":
		g.MapOpen = !g.MapOpen
		g.HelpOpen = false
	case "h", "H", "f1", "?":
		g.HelpOpen = !g.HelpOpen
		g.MapOpen = false
	case "c", "C":
		if g.Foot != nil {
			return
		}
		g.Cam = (g.Cam + 1) % numCams
		g.Msg("Camera: " + camNames[g.Cam])
	case "v", "V":
		g.Ship.NavMode = !g.Ship.NavMode
		if g.Ship.NavMode {
			g.Msg(fmt.Sprintf("NAV mode — top speed %.0f m/s", g.Ship.Spec.NAV))
		} else {
			g.Msg(fmt.Sprintf("SCM mode — top speed %.0f m/s", g.Ship.Spec.SCM))
		}
	case "u", "U":
		g.Ship.Coupled = !g.Ship.Coupled
		if g.Ship.Coupled {
			g.Msg("Flight assist: COUPLED")
		} else {
			g.Msg("Flight assist: DECOUPLED (Newtonian)")
		}
	case "g":
		// near a station: docking; elsewhere (or with the landing computer
		// on): the landing computer
		s := g.Ship
		if s.AutoLand.On() || s.Docked == nil && s.DockReq == nil && g.nearestStation(s, 12) == nil {
			g.ToggleLander()
		} else {
			g.RequestDock()
		}
	case "G":
		g.ToggleLander()
	case "f3":
		if g.T.Native {
			g.Msg("Render modes apply to character cells: press / first")
			return
		}
		g.T.Mode = (g.T.Mode + 1) % numModes
		g.Msg("Render mode: " + modeNames[g.T.Mode])
	case "/", "f6":
		g.cyclePx()
	case "m", "M":
		g.MouseFlight = !g.MouseFlight
		g.T.SetMouse(g.MouseFlight)
		if g.MouseFlight {
			g.Msg("Mouse flight ON — steer with the mouse pointer")
		} else {
			g.Msg("Mouse flight OFF")
		}
	case "o", "O":
		if g.Target != nil {
			g.Ship.AutoAlign = !g.Ship.AutoAlign
			if g.Ship.AutoAlign {
				g.Msg("Auto-aligning to " + g.Target.Name)
			}
		}
	case "p", "P":
		g.Paused = !g.Paused
	case "]", ".", ">":
		g.Ship.AutoLand.manualWarp = true
		if g.WarpIdx < len(warpLevels)-1 {
			g.WarpIdx++
		}
		g.Msg(fmt.Sprintf("Time ×%s", fmtWarp(g.Warp())))
	case "[", ",", "<":
		g.Ship.AutoLand.manualWarp = true
		if g.WarpIdx > 0 {
			g.WarpIdx--
		}
		g.Msg(fmt.Sprintf("Time ×%s", fmtWarp(g.Warp())))
	case "\\", "0":
		g.Ship.AutoLand.manualWarp = true
		g.WarpIdx = 0
		g.Msg("Time ×1 (real time)")
	case "+", "=":
		if g.MapOpen {
			g.MapZoom /= 2.5
		} else if g.FOVIdx > 0 {
			g.FOVIdx--
		}
	case "-", "_":
		if g.MapOpen {
			g.MapZoom *= 2.5
		} else if g.FOVIdx < len(fovLevels)-1 {
			g.FOVIdx++
		}
	case "y", "Y":
		if g.MapOpen {
			g.MapCenter = (g.MapCenter + 1) % 3
		} else if g.Foot == nil {
			g.LeaveSeat()
		}
	}
	if g.MapOpen {
		switch k {
		case "up":
			g.MapZoom /= 2.5
		case "down":
			g.MapZoom *= 2.5
		}
	}
}

func (g *Game) quitArmedCheck(k string) {
	if k != "esc" {
		g.quitArmed = -10
	}
}

func fmtWarp(w float64) string {
	if w >= 1e6 {
		return fmt.Sprintf("%.0fM", w/1e6)
	}
	if w >= 1000 {
		return fmt.Sprintf("%.0fk", w/1000)
	}
	return fmt.Sprintf("%.0f", w)
}

func (g *Game) input() Input {
	var in Input
	h := g.held_
	if h("up") || h("i") {
		in.Pitch -= 1
	}
	if h("down") || h("k") {
		in.Pitch += 1
	}
	if h("left") || h("j") {
		in.Yaw -= 1
	}
	if h("right") || h("l") {
		in.Yaw += 1
	}
	if h("q") {
		in.Roll -= 1
	}
	if h("e") {
		in.Roll += 1
	}
	if h("a") {
		in.StrafeX -= 1
	}
	if h("d") {
		in.StrafeX += 1
	}
	if h("r") {
		in.StrafeZ += 1
	}
	if h("f") {
		in.StrafeZ -= 1
	}
	in.ThrUp = h("w")
	in.ThrDown = h("s")
	in.Boost = h("space")
	in.Brake = h("x")
	if g.MouseFlight && g.T != nil {
		cx, cy := float64(g.T.Cols)/2, float64(g.T.Rows)/2
		dx := (float64(g.MX) - cx) / (float64(g.T.Cols) * 0.35)
		dy := (float64(g.MY) - cy) / (float64(g.T.Rows) * 0.35)
		dz := func(v float64) float64 {
			if math.Abs(v) < 0.06 {
				return 0
			}
			return clamp((math.Abs(v)-0.06)/0.94, 0, 1) * math.Copysign(1, v)
		}
		in.Yaw = clamp(in.Yaw+dz(dx), -1, 1)
		in.Pitch = clamp(in.Pitch-dz(dy), -1, 1)
	}
	return in
}

// ---------------------------------------------------------------------------
// Targeting

func (g *Game) targetCrosshair() {
	best := (*Body)(nil)
	bd := math.Inf(1)
	cx, cy := g.R.cx, g.R.cy
	for b, pi := range g.R.Proj {
		if !pi.Front {
			continue
		}
		dx, dy := pi.X-cx, (pi.Y-cy)*g.R.Aspect
		d := math.Hypot(dx, dy) - pi.RadPx
		if d < bd {
			bd, best = d, b
		}
	}
	if best != nil && bd < float64(g.R.W)*0.25 {
		g.Target = best
		g.Msg("Target: " + best.Name)
	} else {
		g.Msg("Nothing near the crosshair")
	}
}

func (g *Game) cycleTarget(dir int) {
	var list []*Body
	for _, b := range g.Ship.Sys.Bodies {
		if b.Kind != KCity {
			list = append(list, b)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		p := g.Ship.Pos()
		return list[i].Pos.Sub(p).Len() < list[j].Pos.Sub(p).Len()
	})
	idx := -1
	for i, b := range list {
		if b == g.Target {
			idx = i
		}
	}
	idx = (idx + dir + len(list)) % len(list)
	g.Target = list[idx]
	g.Msg("Target: " + g.Target.Name)
}

// ---------------------------------------------------------------------------
// Nav computer

func (g *Game) openNav() {
	g.NavOpen = true
	g.NavFilter = ""
	g.buildNav()
	g.NavSel = 0
	for i, it := range g.navItems {
		if it.b == g.Target {
			g.NavSel = i
		}
	}
}

func (g *Game) buildNav() {
	g.navItems = g.navItems[:0]
	f := strings.ToLower(g.NavFilter)
	match := func(b *Body) bool {
		return f == "" || strings.Contains(strings.ToLower(b.Name), f) || strings.Contains(strings.ToLower(b.Desc), f)
	}
	var walk func(b *Body, depth int)
	walk = func(b *Body, depth int) {
		if b.Kind == KCity {
			return
		}
		if match(b) {
			g.navItems = append(g.navItems, navItem{b: b, depth: depth})
		}
		for _, c := range b.Children {
			if c.Kind == KStar && c.Parent == b {
				walk(c, depth)
				continue
			}
			walk(c, depth+1)
		}
	}
	// current system first
	cur := g.Ship.Sys
	g.navItems = append(g.navItems, navItem{label: "── " + cur.Name + " system", header: true})
	walk(cur.Star, 0)
	if cur == g.U.Sol {
		var cs []*Body
		for _, b := range cur.Bodies {
			if b.Kind == KCity && match(b) {
				cs = append(cs, b)
			}
		}
		sort.Slice(cs, func(i, j int) bool { return cs[i].Pop > cs[j].Pop })
		if len(cs) > 0 {
			g.navItems = append(g.navItems, navItem{label: "── Earth cities (surface)", header: true})
			for _, c := range cs {
				g.navItems = append(g.navItems, navItem{b: c, depth: 1})
			}
		}
	}
	g.navItems = append(g.navItems, navItem{label: "── Star systems", header: true})
	sys := append([]*System{}, g.U.Systems...)
	ship := g.Ship.Sys.Pos
	sort.Slice(sys, func(i, j int) bool { return sys[i].Pos.Sub(ship).Len() < sys[j].Pos.Sub(ship).Len() })
	for _, s := range sys {
		if s == cur {
			continue
		}
		var sub []navItem
		var walk2 func(b *Body, depth int)
		walk2 = func(b *Body, depth int) {
			if b.Kind == KCity {
				return
			}
			if match(b) || strings.Contains(strings.ToLower(s.Name), f) {
				sub = append(sub, navItem{b: b, depth: depth})
			}
			for _, c := range b.Children {
				walk2(c, depth+1)
			}
		}
		walk2(s.Star, 1)
		g.navItems = append(g.navItems, sub...)
	}
	// drop trailing empty headers
	var out []navItem
	for i, it := range g.navItems {
		if it.header && (i+1 >= len(g.navItems) || g.navItems[i+1].header) {
			continue
		}
		out = append(out, it)
	}
	g.navItems = out
	if g.NavSel >= len(g.navItems) {
		g.NavSel = len(g.navItems) - 1
	}
	if g.NavSel < 0 {
		g.NavSel = 0
	}
	g.skipHeader(1)
}

func (g *Game) skipHeader(dir int) {
	for n := 0; n < len(g.navItems); n++ {
		if g.NavSel >= 0 && g.NavSel < len(g.navItems) && !g.navItems[g.NavSel].header {
			return
		}
		g.NavSel += dir
		if g.NavSel >= len(g.navItems) {
			g.NavSel = 0
		}
		if g.NavSel < 0 {
			g.NavSel = len(g.navItems) - 1
		}
	}
}

func (g *Game) navKey(ev Event) {
	if ev.Repeat && ev.Kitty && !(ev.Key == "up" || ev.Key == "down" || ev.Key == "backspace") {
		return
	}
	switch ev.Key {
	case "esc", "f2":
		g.NavOpen = false
	case "up":
		g.NavSel--
		if g.NavSel < 0 {
			g.NavSel = len(g.navItems) - 1
		}
		g.skipHeader(-1)
	case "down":
		g.NavSel++
		if g.NavSel >= len(g.navItems) {
			g.NavSel = 0
		}
		g.skipHeader(1)
	case "pgup":
		g.NavSel = max(0, g.NavSel-10)
		g.skipHeader(-1)
	case "pgdn":
		g.NavSel = min(len(g.navItems)-1, g.NavSel+10)
		g.skipHeader(1)
	case "enter", "tab":
		if g.NavSel >= 0 && g.NavSel < len(g.navItems) && g.navItems[g.NavSel].b != nil {
			g.Target = g.navItems[g.NavSel].b
			g.NavOpen = false
			g.Msg("Target set: " + g.Target.Name + " — press B to engage quantum drive")
		}
	case "backspace":
		if len(g.NavFilter) > 0 {
			g.NavFilter = g.NavFilter[:len(g.NavFilter)-1]
			g.buildNav()
		}
	case "space":
		g.NavFilter += " "
		g.buildNav()
	default:
		if len([]rune(ev.Key)) == 1 && !ev.Ctrl {
			g.NavFilter += ev.Key
			g.NavSel = 0
			g.buildNav()
		}
	}
}

// ---------------------------------------------------------------------------
// Frame update

func (g *Game) Update(dt float64) {
	g.landerWarp()
	simDt := dt * g.Warp()
	if g.Paused {
		simDt = 0
	}
	// slow time warp down automatically near a surface
	s := g.Ship
	if !g.Paused && g.WarpIdx > 0 && !s.Landed && s.QS == QIdle && s.Ref.Kind != KStar && s.Ref.Kind != KStation && !s.AutoLand.flying() {
		alt := s.AGL()
		if alt < 200 && g.Warp() > 10 {
			g.WarpIdx = 1
			g.Msg("Time warp limited near the surface")
			simDt = dt * g.Warp()
		}
	}
	g.SimT += simDt
	g.U.Update(g.SimT)
	g.frameDt = dt
	in := g.input()
	if g.Paused || g.Foot != nil || (s.ints != nil && s.ints.PowerOff) {
		in = Input{}
	}
	g.updateShipFX(dt)
	if g.Foot != nil {
		g.updateFoot(dt)
	} else if s.Docked != nil || (s.ints != nil && len(s.ints.Doors) > 0) {
		// doors of the ship you are sitting in still close behind you
		in2 := s.Interior()
		g.doorsFor(in2, V(1e5, 1e5, 1e5), dt)
	}
	switch {
	case s.Docked != nil:
		g.updateDocked(s)
	case s.AutoDock:
		g.updateDocking(s, in, dt)
		s.updateSystems(g, dt, simDt)
	default:
		g.updateLander(in, simDt)
		if s.AutoLand.flying() {
			in = Input{}
		}
		s.Update(g, in, dt, simDt)
		g.updateDocking(s, in, dt)
	}
	g.updateFleet(dt, simDt)
}

// camera returns the camera position (system-local) and orientation.
func (g *Game) camera(dt float64) (Vec3, Quat) {
	s := g.Ship
	L := s.Spec.Length / 1000
	switch g.Cam {
	case CamCockpit:
		g.camQ = s.Q
		return s.Pos().Add(s.Q.Rotate(V(0, L*0.32, L*0.06))), s.Q
	case CamOrbit:
		g.camOrb += dt * 0.15
		a := g.camOrb
		off := s.Q.Rotate(V(math.Sin(a)*L*2.2, -math.Cos(a)*L*2.2, L*0.7))
		p := s.Pos().Add(off)
		q := QLookAt(off.Neg(), s.Q.Up())
		g.camQ = q
		return p, q
	default:
		k := 1 - math.Exp(-dt/0.12)
		if s.QS == QTravel {
			k = 1
		}
		g.camQ = QSlerp(g.camQ, s.Q, k)
		q := g.camQ.Mul(QAxisAngle(V(1, 0, 0), -6*deg))
		off := g.camQ.Rotate(V(0, -L*2.3, L*0.5))
		return s.Pos().Add(off), q
	}
}

func (g *Game) RenderFrame(dt float64) {
	r := g.R
	s := g.Ship
	if g.Foot != nil && !g.Con.Open && !g.MapOpen {
		g.renderFoot(dt)
		return
	}
	if g.Cam == CamCockpit && s.Spec.Layout != nil && !g.Con.Open && !g.MapOpen {
		// the real cockpit or bridge around you
		in := s.Interior()
		lq := QAxisAngle(V(0, 0, 1), -in.Pilot.Yaw)
		g.camQ = s.Q
		var skip *Mesh = s.Mesh
		g.renderIndoor(in, s.Pos(), s.Q, in.Pilot.Eye, lq, skip, s)
		if s.Heat > 0.03 {
			g.reentryGlow(s.Heat)
		}
		return
	}
	pos, q := g.camera(dt)
	r.Sys = s.Sys
	r.CamPos = pos
	r.CamQ = q
	r.T = g.SimT
	r.FOV = fovLevels[g.FOVIdx] * deg
	r.StarDim = daylightStarDim(s.Ref, pos, s.Sys.Star)
	r.Meshes = r.Meshes[:0]
	r.Player = PlayerInfo{On: true, M: s.Mesh, Pos: s.Pos().Sub(pos), Q: s.Q}
	if s.Subs.Cons[PLights].Ratio() > 0.5 && s.Ref.Surf == SEarth {
		r.Player.Lamp = smoothstep(2.5, 1.2, s.AGL())
	}
	lit := 1.0
	if g.Cam != CamCockpit {
		lit = r.sunVisibility(s.Pos())
		glow := max(0, s.Thrust.Y)*0.7 + math.Abs(s.Thrust.X)*0.1 + math.Abs(s.Thrust.Z)*0.1
		if s.Boosting {
			glow += 0.4
		}
		if s.QS == QTravel {
			glow = 1.2
		}
		if s.Landed {
			glow = 0
		}
		lightsOff := s.Subs.Cons[PLights].Ratio() < 0.5
		r.Meshes = append(r.Meshes, MeshInst{M: s.Mesh, Pos: s.Pos().Sub(pos), Q: s.Q, Scale: 0.001, Glow: glow, Lit: lit, NoLights: lightsOff})
	}
	g.addNPCMeshes(pos)
	for _, fs := range g.Fleet {
		if fs == s || fs.Sys != s.Sys || fs.Ref == nil {
			continue
		}
		v := fs.Pos().Sub(pos)
		if v.Len() > 300 {
			continue
		}
		r.Meshes = append(r.Meshes, MeshInst{M: fs.Mesh, Pos: v, Q: fs.Q, Scale: 0.001, Lit: r.sunVisibility(fs.Pos())})
	}
	// quantum effect
	r.QTEffect = 0
	r.JumpTint = 0
	if s.QS == QTravel {
		f := clamp(s.QV/s.QVmax, 0, 1)
		r.QTEffect = 0.25 + 0.55*f
		if s.QJump {
			r.QTEffect = 0.4 + 0.6*f
			r.JumpTint = f
		}
	} else if s.QS == QSpool {
		r.QTEffect = 0.08 * g.Effects.Spool
	}
	if g.Con.Open {
		for i := range r.FB {
			r.FB[i] = Col{}
		}
		return
	}
	if g.MapOpen {
		g.renderMap()
		return
	}
	r.Render()
	if s.Heat > 0.03 {
		g.reentryGlow(s.Heat)
	}
}

// reentryGlow tints the view with plasma glow during atmospheric entry.
func (g *Game) reentryGlow(heat float64) {
	r := g.R
	h := clamp(heat, 0, 1.5)
	flick := 0.85 + 0.15*math.Sin(g.now*37)*math.Sin(g.now*23)
	c := RGB(1.0, 0.45, 0.12).Mul(h * flick)
	if r.gpuOn {
		r.G.glow = c
		return
	}
	for y := 0; y < r.H; y++ {
		for x := 0; x < r.W; x++ {
			dx := (float64(x) - r.cx) / r.cx
			dy := (float64(y) - r.cy) / r.cy
			e := dx*dx + dy*dy
			r.FB[y*r.W+x] = r.FB[y*r.W+x].Add(c.Mul(0.05 + 0.6*e*e))
		}
	}
}

func (g *Game) Run(fps float64) {
	t := g.T
	g.startAudio(g.MuteStart)
	defer g.stopAudio()
	ch := make(chan []byte, 64)
	t.StartReader(ch)
	// ask whether the kitty keyboard protocol is active
	os.Stdout.WriteString("\x1b[?u")
	var pending []byte
	var pendingSince time.Time
	start := time.Now()
	last := start
	frameDur := time.Duration(float64(time.Second) / fps)
	beat := hangDog.beat("game loop", nil)
	for !g.Quit {
		beat()
		frameStart := time.Now()
		g.now = frameStart.Sub(start).Seconds()
		// input
	drain:
		for {
			select {
			case b, ok := <-ch:
				if !ok {
					g.Quit = true
					break drain
				}
				if len(pending) == 0 {
					pendingSince = time.Now()
				}
				pending = append(pending, b...)
			default:
				break drain
			}
		}
		if len(pending) > 0 {
			flush := time.Since(pendingSince) > 40*time.Millisecond
			evs, n := ParseInput(pending, flush)
			pending = pending[n:]
			for _, ev := range evs {
				g.HandleEvent(ev)
			}
		}
		dt := frameStart.Sub(last).Seconds()
		last = frameStart
		if dt > 0.1 {
			dt = 0.1
		}
		if dt <= 0 {
			dt = 1e-3
		}
		if t.UpdateSize() {
			os.Stdout.WriteString("\x1b[2J")
		}
		g.step(dt, frameDur.Seconds())
		out := t.Frame(g.R.FB, g.R.W, g.R.H, g.Ov)
		os.Stdout.Write(out)
		el := time.Since(frameStart)
		g.balanceQuality(el.Seconds(), frameDur.Seconds(), dt)
		if el < frameDur {
			time.Sleep(frameDur - el)
		}
	}
}

// step advances the game by dt and draws the frame into the renderer's
// framebuffer and the overlay (shared by the terminal and window front ends).
func (g *Game) step(dt, frameDur float64) {
	if g.fps == 0 {
		g.fps = 1 / frameDur
	}
	g.fps = g.fps*0.9 + 0.1/max(dt, frameDur*0.5)
	g.layout()
	if g.Title {
		g.U.Update(g.SimT)
		g.renderTitle(dt)
		if g.Snd.ok {
			g.Snd.synth.Set(SoundParams{Hum: 0.5})
		}
		return
	}
	g.Update(dt)
	g.RenderFrame(dt)
	if g.Con.Open {
		g.drawConsole()
		g.Land = g.landingInfo()
	} else {
		g.drawHUD()
	}
	g.updateAudio(dt)
}

// balanceQuality switches adaptive sampling on when frames take longer than
// the budget and off again when there is headroom, and suggests fewer pixels
// per cell if the frame rate stays low.
// maxRScale is the coarsest native render scale (screen pixels per rendered
// pixel) dynamic resolution may fall back to. On a Retina display the start
// scale alone is above 3, so the limit must leave room to go lower still
// (a fanless laptop that throttles needs it); beyond 4 the picture turns to
// blocks however it is scaled up, so frame rate gives way instead.
const maxRScale = 4.0

func (g *Game) balanceQuality(work, budget, dt float64) {
	if g.workEMA == 0 {
		g.workEMA = work
	}
	g.workEMA = g.workEMA*0.9 + work*0.1
	r := g.R
	if g.T != nil && g.T.Native && g.RScale > 0 {
		// dynamic resolution: trade pixels for frame rate
		// first adaptive sampling, then fewer pixels
		switch {
		case !r.Adaptive && g.workEMA > budget*0.95:
			r.Adaptive = true
		case g.workEMA > budget*1.1 && g.RScale < maxRScale:
			g.RScale = min(g.RScale*1.03, maxRScale)
		case g.workEMA < budget*0.6 && g.RScale > 1:
			g.RScale = max(g.RScale/1.02, 1)
		case r.Adaptive && g.RScale <= 1 && g.workEMA < budget*0.4:
			r.Adaptive = false
		}
		return
	}
	switch {
	case !r.Adaptive && g.workEMA > budget*0.95:
		r.Adaptive = true
	case r.Adaptive && g.workEMA < budget*0.45:
		r.Adaptive = false
	}
	if g.workEMA > budget*2.2 && g.T.Px > PxHalf && !g.Title {
		g.slowFor += dt
		if g.slowFor > 4 && !g.slowNoted {
			g.slowNoted = true
			g.Msg("Rendering is slow at this window size — press / for fewer pixels per cell")
		}
	} else {
		g.slowFor = 0
	}
}

func (g *Game) layout() {
	t := g.T
	if t.Native {
		g.R.Resize(max(t.PW, 16), max(t.PH, 16), float64(t.Rows*max(t.PW, 16))/float64(t.Cols*max(t.PH, 16))*cellAspect)
	} else {
		sx, sy := t.PixelDims()
		g.R.Resize(t.Cols*sx, t.Rows*sy, cellAspect*float64(sx)/float64(sy))
	}
	if g.Ov == nil || g.Ov.W != t.Cols || g.Ov.H != t.Rows {
		g.Ov = NewOverlay(t.Cols, t.Rows)
	}
	g.Ov.Clear()
}

// ---------------------------------------------------------------------------
// Title screen

func (g *Game) titleKey(k string) {
	switch k {
	case "left", "a":
		g.TitleShip = (g.TitleShip + len(ShipSpecs) - 1) % len(ShipSpecs)
	case "right", "d":
		g.TitleShip = (g.TitleShip + 1) % len(ShipSpecs)
	case "up", "w":
		g.TitleLoc = (g.TitleLoc + len(StartLocs) - 1) % len(StartLocs)
	case "down", "s":
		g.TitleLoc = (g.TitleLoc + 1) % len(StartLocs)
	case "enter", "space":
		g.Title = false
		g.Spawn(g.TitleShip, g.TitleLoc)
	case "esc", "q", "Q":
		g.Quit = true
	case "g", "G":
		g.T.Mode = (g.T.Mode + 1) % numModes
	case "/", "f6":
		g.cyclePx()
	}
}

// cyclePx steps through the pixel densities.
func (g *Game) cyclePx() {
	t := g.T
	if t.Mode == ModeASCII || t.Mode == ModeMono {
		t.Mode = ModeTrue
	}
	if t.CanNative {
		// window: native pixels -> 2x3 -> 2x4 -> 1x2 -> 2x2 -> native
		switch {
		case t.Native:
			t.Native = false
			t.Px = PxSext
		case t.Px == PxQuad:
			t.Native = true
			g.Msg("Pixels: native (full resolution)")
			return
		default:
			t.Px = (t.Px + 1) % numPx
		}
		sx, sy := t.PixelDims()
		g.Msg(fmt.Sprintf("Pixels: character cells, %s (%d per cell)", pxNames[t.Px], sx*sy))
		return
	}
	t.Px = (t.Px + 1) % numPx
	sx, sy := t.PixelDims()
	msg := fmt.Sprintf("Pixels: %s (%d per cell)", pxNames[t.Px], sx*sy)
	if t.Px >= PxSext {
		msg += " — press / again if you see boxes or ?"
	}
	g.Msg(msg)
}

func (g *Game) titleScene() (Vec3, Quat) {
	st := g.U.Find("Meridian Station")
	e := st.Parent
	rel := st.Pos.Sub(e.Pos)
	up := rel.Norm()
	along := st.Vel.Sub(e.Vel).Norm()
	cam := st.Pos.Add(along.Mul(-6)).Add(up.Mul(1.2))
	// look toward the horizon, slightly down
	fwd := along.Mul(1).Add(up.Mul(-0.35)).Norm()
	return cam, QLookAt(fwd, up)
}

func (g *Game) renderTitle(dt float64) {
	r := g.R
	pos, q := g.titleScene()
	r.Sys = g.U.Sol
	r.CamPos = pos
	r.CamQ = q
	r.T = g.SimT
	r.FOV = 70 * deg
	r.StarDim = 1
	r.QTEffect = 0
	r.Meshes = r.Meshes[:0]
	spec := ShipSpecs[g.TitleShip]
	m := titleMeshes[g.TitleShip]
	if m == nil {
		m = spec.MakeMesh()
		titleMeshes[g.TitleShip] = m
	}
	g.camOrb += dt * 0.5
	dist := spec.Length / 1000 * 2.3
	shipPos := q.Fwd().Mul(dist).Add(q.Up().Mul(-dist * 0.08)).Add(q.Right().Mul(dist * 0.42))
	sq := q.Mul(QAxisAngle(V(0, 0, 1), g.camOrb)).Mul(QAxisAngle(V(1, 0, 0), 0.25))
	r.Meshes = append(r.Meshes, MeshInst{M: m, Pos: shipPos, Q: sq, Scale: 0.001, Glow: 0.6, Lit: r.sunVisibility(pos)})
	r.Render()
	g.drawTitleUI()
}

var titleMeshes = map[int]*Mesh{}

// daylightStarDim hides the stars behind a sunlit sky when the camera is inside
// an atmosphere on the day side.
func daylightStarDim(ref *Body, cam Vec3, star *Body) float64 {
	if ref == nil || ref.Atmo == nil {
		return 1
	}
	a := ref.Atmo
	v := cam.Sub(ref.Pos)
	alt := v.Len() - ref.Radius
	if alt > a.H {
		return 1
	}
	tau := (a.BetaR.Y*a.HR*math.Exp(-max(alt, 0)/a.HR) + a.BetaM*a.HM*math.Exp(-max(alt, 0)/a.HM))
	sunUp := star.Pos.Sub(cam).Norm().Dot(v.Norm())
	day := smoothstep(-0.18, 0.05, sunUp)
	return math.Exp(-day * tau * 300)
}
