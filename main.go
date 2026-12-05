package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"time"
)

// benchRGBA is the -bench -native output buffer (the window's tone-mapped frame).
var benchRGBA []byte

func main() {
	ship := flag.Int("ship", 0, "ship index to skip the title screen with (1-6); 0 shows the title")
	start := flag.Int("start", 1, "start location (1-8) when using -ship; 1 is docked at Meridian Station")
	mode := flag.String("mode", "", "render mode: true, 256, ascii, mono (default: auto-detect)")
	pxFlag := flag.String("px", "auto", "pixels per cell: half (1x2), quad (2x2), sext (2x3), oct (2x4) or auto")
	fps := flag.Float64("fps", 30, "target frames per second")
	when := flag.String("time", "", "simulation start time (RFC3339), default: now")
	shot := flag.String("shot", "", "render a single frame to this PNG file and exit (no terminal needed)")
	sw := flag.Int("w", 160, "screenshot width in terminal columns")
	sh := flag.Int("h", 50, "screenshot height in terminal rows")
	near := flag.String("near", "", "screenshot/debug: place the ship near this body")
	alt := flag.Float64("alt", 0, "with -near: altitude above the surface in km (default: auto)")
	look := flag.String("look", "", "with -near: point the ship at this body (default: the -near body)")
	lat := flag.Float64("lat", 1000, "with -near: latitude of the sub-ship point")
	lon := flag.Float64("lon", 0, "with -near: longitude of the sub-ship point")
	cam := flag.Int("cam", 1, "camera: 0 cockpit, 1 chase, 2 orbit")
	fov := flag.Int("fov", 3, "field of view index 0-4 (15,30,50,75,100 deg)")
	target := flag.String("target", "", "initial target name")
	mapView := flag.Bool("map", false, "screenshot: show the system map")
	help := flag.Bool("keys", false, "print the controls and exit")
	bench := flag.Int("bench", 0, "with -shot: render this many frames and report timing")
	conPage := flag.Int("console", 0, "with -shot: show the systems console page 1-6")
	termOut := flag.Bool("term", false, "draw in this terminal instead of opening a window")
	mute := flag.Bool("mute", false, "start with sound muted (toggle in game with ;)")
	cells := flag.Bool("cells", false, "window: draw the picture with character cells like a terminal")
	native := flag.Bool("native", false, "with -shot: render real pixels (like the window) instead of character cells")
	pw := flag.Int("pw", 1280, "with -shot -native: image width in pixels")
	ph := flag.Int("ph", 720, "with -shot -native: image height in pixels")
	rscale := flag.Float64("rs", 1, "with -shot -native: render scale (2 = half resolution, upscaled; 0.5 = 2x supersampled)")
	footYaw := flag.Float64("yaw", 999, "with -shot on foot: view heading in degrees")
	hdg := flag.Float64("hdg", 999, "with -near: ship heading in degrees from north (and -tilt)")
	tilt := flag.Float64("tilt", 15, "with -hdg: degrees the nose points below the horizon")
	footPitch := flag.Float64("pitch", 0, "with -shot on foot: view pitch in degrees")
	footAt := flag.String("at", "", "on foot: feet position x,y,z in metres (host local; with -outside x,y in ship metres)")
	aboard := flag.String("aboard", "", "with -shot: put the player on foot aboard this fleet ship (name)")
	simS := flag.Float64("sim", 0, "with -shot: simulate this many seconds of flight first (throttle up, then coast)")
	cine := flag.Bool("cine", false, "start with the 2.39:1 cinema letterbox (F7 in game)")
	noFX := flag.Bool("nofx", false, "turn off the film look: grade, streaks, grain, vignette (F8 in game)")
	noHUD := flag.Bool("nohud", false, "photo mode: hide the HUD (F9 in game)")
	outside := flag.Bool("outside", false, "with -ship: land the ship where it is and start outside it (-at x,y: a spot in ship metres)")
	shipFX := flag.String("shipfx", "", "with -aboard: ship state for screenshots: alert, dim, poweroff")
	flag.Parse()
	Post.NoHUD = *noHUD
	Post.Letterbox, Post.On = *cine, !*noFX

	px, okPx := parsePx(*pxFlag)
	if !okPx {
		fmt.Fprintln(os.Stderr, "bad -px: use half, quad, sext, oct or auto")
		os.Exit(1)
	}

	if *help {
		for _, l := range helpLines {
			fmt.Println(l)
		}
		return
	}

	if err := loadTextures(); err != nil {
		fmt.Fprintln(os.Stderr, "failed to load textures:", err)
		os.Exit(1)
	}
	u := NewUniverse()
	g := NewGame(u)
	if *near != "" && u.Find(*near) == nil {
		fmt.Fprintln(os.Stderr, "unknown body:", *near)
		os.Exit(1)
	}
	if *when != "" {
		t, err := time.Parse(time.RFC3339, *when)
		if err != nil {
			fmt.Fprintln(os.Stderr, "bad -time:", err)
			os.Exit(1)
		}
		g.SimT = simTimeFromUnix(t)
	}
	g.sunlitStations()
	g.FOVIdx = clampI(*fov, 0, len(fovLevels)-1)
	g.Cam = clampI(*cam, 0, numCams-1)

	setup := func() {
		if *ship > 0 {
			si := clampI(*ship-1, 0, len(ShipSpecs)-1)
			g.Spawn(si, clampI(*start-1, 0, len(StartLocs)-1))
			if *near != "" {
				g.placeNear(*near, *alt, *look, *lat, *lon)
				if *hdg < 900 {
					g.Ship.Q = g.Ship.heading(g.Ship.Ref, *hdg, *tilt)
					g.camQ = g.Ship.Q
				}
			}
			if *target != "" {
				if b := u.Find(*target); b != nil {
					g.Target = b
				}
			}
			if *outside && *shot == "" {
				g.debugOutside(*footAt)
			}
		} else {
			g.Title = true
		}
	}

	pickMode := func() int {
		switch strings.ToLower(*mode) {
		case "true", "truecolor", "24bit":
			return ModeTrue
		case "256":
			return Mode256
		case "ascii":
			return ModeASCII
		case "mono":
			return ModeMono
		}
		ct := strings.ToLower(os.Getenv("COLORTERM"))
		if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
			return ModeTrue
		}
		if os.Getenv("TERM_PROGRAM") == "Apple_Terminal" {
			return Mode256
		}
		return ModeTrue
	}

	if *shot != "" {
		osmSync = true
		terrainSync = true
		g.T = &Term{Cols: *sw, Rows: *sh, Mode: pickMode(), Px: px}
		if *native {
			g.T.Native = true
			g.T.Cols, g.T.Rows = *pw/8, *ph/16
			g.T.PW, g.T.PH = int(float64(*pw) / *rscale), int(float64(*ph) / *rscale)
		}
		setup()
		if shotHook != nil {
			shotHook(g)
		}
		if *aboard != "" {
			g.debugBoard(*aboard)
			if g.Foot != nil {
				in := g.Foot.Host
				in.Alert = strings.Contains(*shipFX, "alert")
				in.PowerOff = strings.Contains(*shipFX, "poweroff")
				if strings.Contains(*shipFX, "dim") {
					in.LightMode = 1
				}
			}
		}
		if *footYaw < 900 && g.Foot != nil {
			g.Foot.Yaw = *footYaw * deg
		}
		if *footAt != "" && g.Foot != nil {
			var x, y, z float64
			fmt.Sscanf(*footAt, "%f,%f,%f", &x, &y, &z)
			g.Foot.Pos = V(x, y, z)
		}
		if *footPitch != 0 && g.Foot != nil {
			g.Foot.Pitch = *footPitch * deg
		}
		if *outside {
			g.debugOutside(*footAt)
			if g.Foot != nil {
				if *footYaw < 900 {
					g.Foot.Yaw = *footYaw * deg
				}
				g.Foot.Pitch = *footPitch * deg
			}
		}
		g.bakeAllSync()
		g.updateShipFX(0)
		// CLISPACE_DEBUG=gpusim: time the CPU's share of a window frame
		// whose Earth is drawn on the GPU (the GPU part is left out)
		g.R.GPU = dbgFlags["gpusim"]
		g.MapOpen = *mapView
		g.layout()
		g.U.Update(g.SimT)
		if g.Title {
			g.renderTitle(0.03)
		} else {
			g.Ship.updateRef(g)
			for i := 0; i < 30; i++ { // settle the chase camera
				g.camera(0.1)
			}
			for t := 0.0; t < *simS; t += 0.05 {
				in := Input{}
				ph := t / *simS
				switch {
				case ph < 0.3:
					in.ThrUp = true
					in.Boost = ph > 0.15
				case ph < 0.45:
					in.Yaw = 1
					in.StrafeZ = 1
				case ph < 0.6:
					in.ThrDown = true
				}
				g.now += 0.05
				g.SimT += 0.05
				g.U.Update(g.SimT)
				g.Ship.Update(g, in, 0.05, 0.05)
			}
			if *conPage > 0 {
				g.Con.Open = true
				g.Con.Page = clampI(*conPage-1, 0, numPages-1)
			}
			if g.Foot != nil && g.Foot.Out != nil {
				// a first frame makes the near-ground context; then settle
				// the feet onto what it shows (roofs, 3D ground)
				g.RenderFrame(0.03)
				for i := 0; i < 20; i++ {
					g.updateFoot(0.03)
				}
			}
			g.RenderFrame(0.03)
			if g.Con.Open {
				g.drawConsole()
			} else {
				g.drawHUD()
			}
			if *bench > 0 {
				if pf := os.Getenv("CLISPACE_PROF"); pf != "" {
					f, _ := os.Create(pf)
					pprof.StartCPUProfile(f)
					defer pprof.StopCPUProfile()
				}
				t0 := time.Now()
				for i := 0; i < *bench; i++ {
					g.SimT += 0.033
					g.U.Update(g.SimT)
					g.Ship.Update(g, Input{}, 0.033, 0.033)
					g.layout()
					g.RenderFrame(0.033)
					g.drawHUD()
					if g.T.Native {
						if len(benchRGBA) != g.R.W*g.R.H*4 {
							benchRGBA = make([]byte, g.R.W*g.R.H*4)
						}
						tonemapRGBA(g.R.FB, g.R.W, g.R.H, benchRGBA)
					} else {
						g.T.Frame(g.R.FB, g.R.W, g.R.H, g.Ov)
					}
				}
				el := time.Since(t0)
				fmt.Fprintf(os.Stderr, "%d frames, %.1f ms/frame (%.0f fps)\n", *bench, float64(el.Milliseconds())/float64(*bench), float64(*bench)/el.Seconds())
			}
		}
		if *native {
			img := composeShot(g.R, g.Ov, *pw, *ph)
			f, err := os.Create(*shot)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			png.Encode(f, img)
			f.Close()
			return
		}
		if err := writePNG(*shot, g.R); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		// HUD text dump
		for y := 0; y < g.Ov.H; y++ {
			var b strings.Builder
			for x := 0; x < g.Ov.W; x++ {
				c := g.Ov.Cells[y*g.Ov.W+x].Ch
				if c == 0 {
					c = ' '
				}
				b.WriteRune(c)
			}
			fmt.Println(strings.TrimRight(b.String(), " "))
		}
		ansi := g.T.Frame(g.R.FB, g.R.W, g.R.H, g.Ov)
		os.WriteFile(strings.TrimSuffix(*shot, ".png")+".ans", ansi, 0o644)
		return
	}

	if windowSupported && !*termOut {
		// a window: same picture, drawn natively. Without -px the window
		// uses sextants, which it can always draw.
		wpx := px
		if *pxFlag == "auto" {
			wpx = PxSext
		}
		wmode := ModeTrue
		if *mode != "" {
			wmode = pickMode()
		}
		g.T = &Term{Cols: 160, Rows: 50, Mode: wmode, Px: wpx}
		g.T.Native = !*cells && *pxFlag == "auto" && *mode == ""
		g.T.CanNative = true
		setup()
		g.MuteStart = *mute
		if err := runWindow(g, *fps); err != nil {
			fmt.Fprintln(os.Stderr, "window:", err)
			fmt.Fprintln(os.Stderr, "try ./cli-space -term to play in the terminal")
			os.Exit(1)
		}
		return
	}

	if h := windowHint(); h != "" && !*termOut {
		fmt.Fprintln(os.Stderr, h)
		time.Sleep(1500 * time.Millisecond)
	}

	t, err := OpenTerm()
	if err != nil {
		fmt.Fprintln(os.Stderr, "this program needs an interactive terminal:", err)
		os.Exit(1)
	}
	t.Mode = pickMode()
	t.Px = px
	g.T = t
	defer func() {
		if r := recover(); r != nil {
			t.Close()
			fmt.Fprintln(os.Stderr, "panic:", r)
			fmt.Fprintln(os.Stderr, string(debug.Stack()))
			os.Exit(2)
		}
		t.Close()
	}()
	setup()
	g.MuteStart = *mute
	if h := windowHint(); h != "" && !*termOut {
		g.Msg(h)
	}
	g.Run(*fps)
}

// shotHook, when set (by debug code), runs after the game is set up for -shot.
var shotHook func(g *Game)

// placeNear positions the ship above body `name` for debugging and screenshots.
func (g *Game) placeNear(name string, alt float64, look string, lat, lon float64) {
	b := g.U.Find(name)
	if b == nil {
		fmt.Fprintln(os.Stderr, "unknown body:", name)
		os.Exit(1)
	}
	s := g.Ship
	s.Landed = false
	s.QS = QIdle
	s.Sys = b.Sys
	ref := b
	if b.Kind == KCity || b.Kind == KStation {
		ref = b.Parent
	}
	s.Ref = ref
	if alt <= 0 {
		alt = b.Radius * 1.5
		if b.Kind == KStation {
			alt = 2
		}
	}
	var dir Vec3
	switch {
	case b.Kind == KCity:
		dir = b.Pos.Sub(ref.Pos).Norm()
	case lat < 999:
		dir = ref.LocalToWorld(latLonVec(lat, lon))
	default:
		// day side, 40 degrees from the sub-solar point
		L := b.Sys.Star.Pos.Sub(b.Pos).Norm()
		if b.Kind == KStar {
			L = V(1, 0, 0)
		}
		side := L.Cross(V(0, 0, 1)).Norm()
		dir = L.Mul(math.Cos(40 * deg)).Add(side.Mul(math.Sin(40 * deg))).Norm()
	}
	if b.Kind == KStation {
		s.Rel = b.Pos.Sub(ref.Pos).Add(dir.Mul(alt))
		s.RelVel = b.Vel.Sub(ref.Vel)
		s.Frame = s.RelVel
	} else {
		s.Rel = b.Pos.Sub(ref.Pos).Add(dir.Mul(ref.Radius + alt))
		if b.Kind == KCity {
			s.Rel = dir.Mul(b.Pos.Sub(ref.Pos).Len() + alt)
		}
		if b.Kind != KCity && lat < 999 && ref.Surf != 0 {
			s.Rel = dir.Mul(ref.GroundRadius(dir) + alt)
		}
		s.Frame = s.defaultFrame()
		s.RelVel = s.Frame
	}
	lt := b
	if look != "" {
		if l := g.U.Find(look); l != nil {
			lt = l
		}
	}
	to := g.targetPos(lt, s).Sub(s.Pos())
	if lt == b && b.Kind != KStation {
		// look at the horizon/limb rather than straight down when low
		up := s.Rel.Norm()
		horiz := up.Cross(V(0, 0, 1)).Norm()
		if alt < ref.Radius*0.3 {
			to = horiz.Add(up.Mul(-0.25 - 0.6*alt/ref.Radius))
		}
	}
	upHint := s.Rel.Norm()
	if math.Abs(to.Norm().Dot(upHint)) > 0.9 {
		upHint = ref.AZ
		if upHint.Len2() == 0 {
			upHint = V(0, 0, 1)
		}
	}
	s.Q = QLookAt(to, upHint)
	if (b.Kind == KCity || lat < 999 && alt < 30) && look == "" {
		s.Q = s.levelOff(ref, 15)
	}
	g.camQ = s.Q
	g.Target = lt
}

func writePNG(path string, r *Renderer) error {
	img := image.NewRGBA(image.Rect(0, 0, r.W, int(float64(r.H)*r.Aspect)))
	for y := 0; y < img.Bounds().Dy(); y++ {
		sy := int(float64(y) / r.Aspect)
		for x := 0; x < r.W; x++ {
			c := Tonemap(r.FB[sy*r.W+x])
			img.Set(x, y, color.RGBA{c[0], c[1], c[2], 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
