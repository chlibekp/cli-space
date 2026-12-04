//go:build (darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window)

package main

// A native window that shows exactly what the terminal would: the same grid
// of character cells, with block glyphs drawn as exact sub-cell pixels and
// text drawn with an embedded monospace font (DejaVu Sans Mono). It uses
// Ebitengine (cgo on macOS, none on Windows).
//
// The window's own loop runs at the display rate and only gathers input and
// shows finished frames; the game runs and renders on its own goroutine, so
// slow frames never make the window miss key presses.

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const windowSupported = true

func windowHint() string { return "" }

const (
	defCellPt = 16 // default cell height in points (width is half)
	minCellPt = 8
	maxCellPt = 48
)

// winFrame is a finished frame handed from the game goroutine to the window.
type winFrame struct {
	pix      []byte // sub-cell pixel layer, 2x12 per cell
	lw, lh   int
	verts    []ebiten.Vertex
	atlas    []byte // set when the glyph atlas changed
	aw, ah   int
	cw, ch   int
	ox, oy   int
	cols     int
	rows     int
	consumed bool
	// native pixel mode: the tone-mapped scene image
	native   bool
	scene    []byte
	scW, scH int
	// GPU frames: the CPU's part of the picture and what the GPU adds
	gpu bool
	gf  gpuFrame
}

// winInput is what the window collected since the game's last frame.
type winInput struct {
	events     []Event
	letters    map[string]bool // letter keys physically down
	focusLost  bool
	cw, ch     int
	sw, sh     int
	msg        string
	wantCellPt int
}

type winApp struct {
	g        *Game
	frameDur float64

	mu       sync.Mutex
	in       winInput
	ready    *winFrame
	bufs     [3]*winFrame
	quit     atomic.Bool
	winBeat  func() // hang watchdog, window side
	winShown atomic.Bool
	mouseOn  atomic.Bool
	footOn   atomic.Bool // walking: capture the cursor for mouse look
	captured bool
	shiftOn  bool

	// window side
	cellPt  int
	scale   float64
	sw, sh  int
	layer   *ebiten.Image
	sceneI  *ebiten.Image
	up      upscaler
	gs      gpuState
	gpuOut  *ebiten.Image // the GPU's picture of the current frame
	atlasI  *ebiten.Image
	cur     *winFrame
	idx     []uint16
	keyDown map[ebiten.Key]float64
	lastMX  int
	lastMY  int
	t0      time.Time
	cols    int
	rows    int

	// game side
	font     *opentype.Font
	face     font.Face
	cw, ch   int
	atlasPix []byte
	atlasW   int
	atlasH   int
	atlasNew bool
	slots    map[rune]int
	nSlots   int
}

func runWindow(g *Game, fps float64) error {
	f, err := opentype.Parse(monoTTF)
	if err != nil {
		return err
	}
	a := &winApp{g: g, frameDur: 1 / fps, cellPt: defCellPt, font: f, keyDown: map[ebiten.Key]float64{}, lastMX: -1, t0: time.Now()}
	a.bufs = [3]*winFrame{{}, {}, {}}
	ebiten.SetWindowTitle("CLI SPACE")
	ebiten.SetWindowSize(1280, 800)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetTPS(ebiten.SyncWithFPS)
	ebiten.SetVsyncEnabled(true)
	g.startAudio(g.MuteStart)
	defer g.stopAudio()
	go a.gameLoop()
	err = ebiten.RunGame(a)
	a.quit.Store(true)
	if errors.Is(err, ebiten.Termination) {
		err = nil
	}
	return err
}

func (a *winApp) Layout(ow, oh int) (int, int) {
	s := ebiten.Monitor().DeviceScaleFactor()
	if s <= 0 {
		s = 1
	}
	a.scale = s
	a.sw, a.sh = int(math.Round(float64(ow)*s)), int(math.Round(float64(oh)*s))
	return a.sw, a.sh
}

func (a *winApp) Update() error {
	// hang watchdog: the window counts as stuck only if it was last seen
	// focused (a hidden or minimised window may legitimately stop updating)
	a.winShown.Store(ebiten.IsFocused() && !ebiten.IsWindowMinimized())
	if a.winBeat == nil {
		a.winBeat = hangDog.beat("window", a.winShown.Load)
	}
	a.winBeat()
	if a.quit.Load() {
		return ebiten.Termination
	}
	if a.sw == 0 {
		return nil
	}
	ch := max(int(math.Round(float64(a.cellPt)*a.scale/2))*2, 6)
	cw := ch / 2
	evs, letters, focusLost, msg := a.input(cw, ch)
	a.mu.Lock()
	a.in.events = append(a.in.events, evs...)
	if letters != nil {
		a.in.letters = letters
	}
	a.in.focusLost = a.in.focusLost || focusLost
	a.in.cw, a.in.ch, a.in.sw, a.in.sh = cw, ch, a.sw, a.sh
	if msg != "" {
		a.in.msg = msg
	}
	a.mu.Unlock()
	return nil
}

func (a *winApp) Draw(screen *ebiten.Image) {
	a.mu.Lock()
	f := a.ready
	if f != nil && !f.consumed {
		if a.layer == nil || a.layer.Bounds().Dx() != f.lw || a.layer.Bounds().Dy() != f.lh {
			if a.layer != nil {
				a.layer.Deallocate()
			}
			a.layer = ebiten.NewImage(f.lw, f.lh)
		}
		a.layer.WritePixels(f.pix)
		if f.native && f.gpu {
			gw, gh := a.gs.size(a.sw, a.sh)
			a.gpuOut = a.gs.render(&f.gf, gw, gh)
		} else if f.native {
			if a.sceneI == nil || a.sceneI.Bounds().Dx() != f.scW || a.sceneI.Bounds().Dy() != f.scH {
				if a.sceneI != nil {
					a.sceneI.Deallocate()
				}
				a.sceneI = ebiten.NewImage(f.scW, f.scH)
			}
			a.sceneI.WritePixels(f.scene)
		}
		if f.atlas != nil {
			if a.atlasI == nil || a.atlasI.Bounds().Dx() != f.aw || a.atlasI.Bounds().Dy() != f.ah {
				if a.atlasI != nil {
					a.atlasI.Deallocate()
				}
				a.atlasI = ebiten.NewImage(f.aw, f.ah)
			}
			a.atlasI.WritePixels(f.atlas)
			f.atlas = nil
		}
		f.consumed = true
		a.cur = f
		a.cols, a.rows = f.cols, f.rows
	}
	f = a.cur
	if f == nil || a.layer == nil {
		a.mu.Unlock()
		return
	}
	a.gs.init()
	if f.native {
		img := a.sceneI
		if f.gpu {
			img = a.gpuOut
			a.gs.adapt()
		}
		if img != nil {
			iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
			k := float64(a.sw) / float64(iw)
			grain := 0.0
			if Post.On {
				grain = 0.05 * (1 - min(1, float64(iw*iw)/(1400*1400)))
			}
			// the GPU picture is already near screen size: less sharpening
			sharp, edge := clamp((k-1)*0.25, 0, 0.35), smoothstep(1.2, 2.2, k)
			if f.gpu {
				sharp, edge = sharp*0.5, edge*0.5
			}
			if k < 1.05 || !a.up.draw(screen, img, sharp, edge, grain) {
				op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
				op.GeoM.Scale(float64(a.sw)/float64(iw), float64(a.sh)/float64(ih))
				screen.DrawImage(img, op)
			}
		}
	}
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterNearest}
	op.GeoM.Scale(float64(f.cw)/2, float64(f.ch)/12)
	op.GeoM.Translate(float64(f.ox), float64(f.oy))
	screen.DrawImage(a.layer, op)
	if a.atlasI != nil {
		const maxQ = 16000
		nq := len(f.verts) / 4
		if len(a.idx) < min(nq, maxQ)*6 {
			a.idx = make([]uint16, min(nq, maxQ)*6)
			for q := 0; q < len(a.idx)/6; q++ {
				b := uint16(q * 4)
				copy(a.idx[q*6:], []uint16{b, b + 1, b + 2, b + 1, b + 3, b + 2})
			}
		}
		for q0 := 0; q0 < nq; q0 += maxQ {
			q1 := min(q0+maxQ, nq)
			screen.DrawTriangles(f.verts[q0*4:q1*4], a.idx[:(q1-q0)*6], a.atlasI, &ebiten.DrawTrianglesOptions{Filter: ebiten.FilterNearest})
		}
	}
	a.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Game goroutine

func (a *winApp) gameLoop() {
	g := a.g
	start := time.Now()
	last := start
	beat := hangDog.beat("game loop", nil)
	for !a.quit.Load() {
		beat()
		frameStart := time.Now()
		a.mu.Lock()
		in := a.in
		a.in.events = nil
		a.in.focusLost = false
		a.in.msg = ""
		a.mu.Unlock()
		if in.sw == 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		g.now = frameStart.Sub(start).Seconds()
		a.setupCells(in)
		for _, ev := range in.events {
			g.HandleEvent(ev)
		}
		if in.msg != "" {
			g.Msg(in.msg)
		}
		// held letters whose key is no longer down (missed release, focus loss)
		for k, v := range g.held {
			if math.IsInf(v, 1) && (in.focusLost || (len(k) == 1 && in.letters != nil && !in.letters[k])) {
				g.HandleEvent(Event{Key: k, Release: true, Kitty: true})
			}
		}
		if g.Quit {
			a.quit.Store(true)
			return
		}
		dt := clamp(frameStart.Sub(last).Seconds(), 1e-3, 0.1)
		last = frameStart
		g.R.GPU = g.T.Native && a.gs.ready.Load() && !a.gs.bad
		g.step(dt, a.frameDur)
		a.mouseOn.Store(g.T.Mouse)
		a.footOn.Store(g.Foot != nil && g.Foot.Menu == 0 && !g.NavOpen && !g.HelpOpen)
		if g.T.Native {
			a.buildNative()
		} else {
			a.build(g.T.Cells(g.R.FB, g.R.W, g.R.H, g.Ov))
		}
		el := time.Since(frameStart).Seconds()
		g.balanceQuality(el, a.frameDur, dt)
		if el < a.frameDur {
			time.Sleep(time.Duration((a.frameDur - el) * float64(time.Second)))
		}
	}
}

// setupCells sizes the cell grid and the font for the window.
func (a *winApp) setupCells(in winInput) {
	if in.ch != a.ch || a.face == nil {
		a.ch, a.cw = in.ch, in.cw
		face, err := opentype.NewFace(a.font, &opentype.FaceOptions{Size: float64(a.ch) * 0.8, DPI: 72, Hinting: font.HintingFull})
		if err == nil {
			a.face = face
		}
		a.resetAtlas()
	}
	cols, rows := max(in.sw/a.cw, 20), max(in.sh/a.ch, 10)
	t := a.g.T
	t.Cols, t.Rows = cols, rows
	if t.Native {
		g := a.g
		if g.RScale == 0 {
			// start near 0.35 megapixels; balanceQuality adjusts from there
			g.RScale = clamp(math.Sqrt(float64(in.sw*in.sh)/350000), 1, maxRScale)
		}
		t.PW = max(int(float64(in.sw)/g.RScale), 32)
		t.PH = max(int(float64(in.sh)/g.RScale), 32)
	}
}

// buildNative hands the window a frame in native pixel mode: the tone-mapped
// scene plus the HUD layer and text quads.
func (a *winApp) buildNative() {
	g := a.g
	t := g.T
	cols, rows := t.Cols, t.Rows
	ov := g.Ov
	if ov == nil || ov.W != cols || ov.H != rows {
		return
	}
	a.mu.Lock()
	var f *winFrame
	for _, b := range a.bufs {
		if b != a.ready && b != a.cur {
			f = b
			break
		}
	}
	sw, sh := a.in.sw, a.in.sh
	a.mu.Unlock()
	f.native = true
	f.scW, f.scH = g.R.W, g.R.H
	f.gpu = g.R.gpuOn
	if f.gpu {
		gpuFill(g.R, &f.gf)
	} else {
		if len(f.scene) != f.scW*f.scH*4 {
			f.scene = make([]byte, f.scW*f.scH*4)
		}
		tonemapRGBA(g.R.FB, g.R.W, g.R.H, f.scene)
	}
	lw, lh := cols*2, rows*12
	if len(f.pix) != lw*lh*4 {
		f.pix = make([]byte, lw*lh*4)
	}
	overlayLayer(ov, f.pix)
	f.lw, f.lh, f.cols, f.rows = lw, lh, cols, rows
	f.cw, f.ch = a.cw, a.ch
	f.ox, f.oy = (sw-cols*a.cw)/2, (sh-rows*a.ch)/2
	f.verts = f.verts[:0]
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			c := &ov.Cells[y*cols+x]
			if isTextGlyph(c.Ch) {
				f.verts = a.addGlyph(f.verts, c.Ch, x, y, f.ox, f.oy, c.FG)
			}
		}
	}
	a.publish(f)
}

// build turns the cell grid into the pixel layer and glyph quads, and hands
// the frame to the window.
func (a *winApp) build(cells []OutCell) {
	t := a.g.T
	cols, rows := t.Cols, t.Rows
	if len(cells) < cols*rows {
		return
	}
	// write into a buffer the window is neither showing nor about to show
	a.mu.Lock()
	var f *winFrame
	for _, b := range a.bufs {
		if b != a.ready && b != a.cur {
			f = b
			break
		}
	}
	a.mu.Unlock()
	lw, lh := cols*2, rows*12
	if len(f.pix) != lw*lh*4 {
		f.pix = make([]byte, lw*lh*4)
	}
	f.lw, f.lh, f.cols, f.rows = lw, lh, cols, rows
	f.cw, f.ch = a.cw, a.ch
	a.mu.Lock()
	sw, sh := a.in.sw, a.in.sh
	a.mu.Unlock()
	f.ox, f.oy = (sw-cols*a.cw)/2, (sh-rows*a.ch)/2
	f.verts = f.verts[:0]
	pix := f.pix
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			c := &cells[y*cols+x]
			m, isBlock := blockGrid[c.Ch]
			if !isBlock {
				m = 0
			}
			for r := 0; r < 12; r++ {
				o := ((y*12+r)*lw + x*2) * 4
				for k := 0; k < 2; k++ {
					col := c.BG
					if m&(1<<(r*2+k)) != 0 {
						col = c.FG
					}
					p := pix[o+k*4 : o+k*4+4 : o+k*4+4]
					p[0], p[1], p[2], p[3] = col[0], col[1], col[2], 255
				}
			}
			if !isBlock && c.Ch != ' ' && c.Ch != 0 {
				f.verts = a.addGlyph(f.verts, c.Ch, x, y, f.ox, f.oy, c.FG)
			}
		}
	}
	f.native = false
	a.publish(f)
}

// publish makes a finished frame the next one the window shows.
func (a *winApp) publish(f *winFrame) {
	a.mu.Lock()
	if a.atlasNew {
		f.atlas = append(f.atlas[:0], a.atlasPix...)
		f.aw, f.ah = a.atlasW, a.atlasH
		a.atlasNew = false
	} else if a.ready != nil && a.ready != f && a.ready.atlas != nil && !a.ready.consumed {
		// the previous frame's atlas update was never shown: carry it over
		f.atlas = append(f.atlas[:0], a.ready.atlas...)
		f.aw, f.ah = a.ready.aw, a.ready.ah
	} else {
		f.atlas = nil
	}
	f.consumed = false
	a.ready = f
	a.mu.Unlock()
}

func (a *winApp) addGlyph(vs []ebiten.Vertex, r rune, x, y, ox, oy int, fg [3]uint8) []ebiten.Vertex {
	slot := a.glyph(r)
	if slot < 0 {
		return vs
	}
	per := a.atlasW / a.cw
	sx, sy := float32((slot%per)*a.cw), float32((slot/per)*a.ch)
	dx, dy := float32(ox+x*a.cw), float32(oy+y*a.ch)
	w, h := float32(a.cw), float32(a.ch)
	cr, cg, cb := float32(fg[0])/255, float32(fg[1])/255, float32(fg[2])/255
	v := func(px, py, tx, ty float32) ebiten.Vertex {
		return ebiten.Vertex{DstX: px, DstY: py, SrcX: tx, SrcY: ty, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: 1}
	}
	return append(vs, v(dx, dy, sx, sy), v(dx+w, dy, sx+w, sy), v(dx, dy+h, sx, sy+h), v(dx+w, dy+h, sx+w, sy+h))
}

func (a *winApp) resetAtlas() {
	a.atlasW, a.atlasH = 64*a.cw, 32*a.ch
	a.atlasPix = make([]byte, a.atlasW*a.atlasH*4)
	a.slots = map[rune]int{}
	a.nSlots = 64 * 32
	a.mu.Lock()
	a.atlasNew = true
	a.mu.Unlock()
}

// glyph returns the atlas slot of a character, drawing it on first use.
func (a *winApp) glyph(r rune) int {
	if s, ok := a.slots[r]; ok {
		return s
	}
	if len(a.slots) >= a.nSlots {
		return -1
	}
	s := len(a.slots)
	a.slots[r] = s
	img := image.NewAlpha(image.Rect(0, 0, a.cw, a.ch))
	if !drawSpecial(img, r) && a.face != nil {
		m := a.face.Metrics()
		asc, desc := m.Ascent.Round(), m.Descent.Round()
		adv, _ := a.face.GlyphAdvance(r)
		x := (a.cw - adv.Round()) / 2
		base := (a.ch-(asc+desc))/2 + asc
		d := font.Drawer{Dst: img, Src: image.White, Face: a.face, Dot: fixed.P(x, base)}
		d.DrawString(string(r))
	}
	per := a.atlasW / a.cw
	ox, oy := (s%per)*a.cw, (s/per)*a.ch
	for y := 0; y < a.ch; y++ {
		for x := 0; x < a.cw; x++ {
			v := img.Pix[y*img.Stride+x]
			o := ((oy+y)*a.atlasW + ox + x) * 4
			a.atlasPix[o], a.atlasPix[o+1], a.atlasPix[o+2], a.atlasPix[o+3] = v, v, v, v
		}
	}
	a.mu.Lock()
	a.atlasNew = true
	a.mu.Unlock()
	return s
}

// ---------------------------------------------------------------------------
// Input: key presses become the same events the terminal produces with the
// kitty keyboard protocol (press and release), so held flight keys work.

var specialKeys = map[ebiten.Key]string{
	ebiten.KeyArrowUp: "up", ebiten.KeyArrowDown: "down", ebiten.KeyArrowLeft: "left", ebiten.KeyArrowRight: "right",
	ebiten.KeyEnter: "enter", ebiten.KeyNumpadEnter: "enter", ebiten.KeyEscape: "esc", ebiten.KeyTab: "tab",
	ebiten.KeyBackspace: "backspace", ebiten.KeySpace: "space", ebiten.KeyPageUp: "pgup", ebiten.KeyPageDown: "pgdn",
	ebiten.KeyHome: "home", ebiten.KeyEnd: "end", ebiten.KeyDelete: "delete", ebiten.KeyInsert: "insert",
	ebiten.KeyF1: "f1", ebiten.KeyF2: "f2", ebiten.KeyF3: "f3", ebiten.KeyF4: "f4", ebiten.KeyF5: "f5", ebiten.KeyF6: "f6",
	ebiten.KeyF7: "f7", ebiten.KeyF8: "f8", ebiten.KeyF9: "f9", ebiten.KeyF10: "f10", ebiten.KeyF12: "f12",
}

func letterName(k ebiten.Key) string {
	n := strings.ToLower(ebiten.KeyName(k))
	if len(n) != 1 {
		n = string(rune('a' + int(k-ebiten.KeyA)))
	}
	return n
}

// input collects this tick's input on the window goroutine.
func (a *winApp) input(cw, ch int) (evs []Event, letters map[string]bool, focusLost bool, msg string) {
	now := time.Since(a.t0).Seconds()
	shift := ebiten.IsKeyPressed(ebiten.KeyShift)
	ctrl := ebiten.IsKeyPressed(ebiten.KeyControl)
	meta := ebiten.IsKeyPressed(ebiten.KeyMeta)
	alt := ebiten.IsKeyPressed(ebiten.KeyAlt)
	jp := inpututil.IsKeyJustPressed

	// window keys
	zoom := func(d int) string {
		a.cellPt = clampI(a.cellPt+d, minCellPt, maxCellPt)
		return fmt.Sprintf("Cell size %d pt (Ctrl/Cmd + - 0 to change)", a.cellPt)
	}
	switch {
	case jp(ebiten.KeyF11), alt && jp(ebiten.KeyEnter), meta && ctrl && jp(ebiten.KeyF):
		ebiten.SetFullscreen(!ebiten.IsFullscreen())
		return
	case (ctrl || meta) && (jp(ebiten.KeyEqual) || jp(ebiten.KeyNumpadAdd)):
		return nil, nil, false, zoom(2)
	case (ctrl || meta) && (jp(ebiten.KeyMinus) || jp(ebiten.KeyNumpadSubtract)):
		return nil, nil, false, zoom(-2)
	case (ctrl || meta) && jp(ebiten.Key0):
		return nil, nil, false, zoom(defCellPt - a.cellPt)
	case meta && (jp(ebiten.KeyQ) || jp(ebiten.KeyW)):
		a.quit.Store(true)
		return
	case ctrl && jp(ebiten.KeyC):
		return []Event{{Key: "c", Ctrl: true}}, nil, false, ""
	}
	if !ebiten.IsFocused() {
		return nil, nil, true, ""
	}

	// named keys, with key repeat
	for k, name := range specialKeys {
		switch {
		case jp(k):
			a.keyDown[k] = now
			evs = append(evs, Event{Key: name, Kitty: true, Shift: shift})
		case inpututil.IsKeyJustReleased(k):
			delete(a.keyDown, k)
			evs = append(evs, Event{Key: name, Release: true, Kitty: true})
		case ebiten.IsKeyPressed(k):
			if t0, ok := a.keyDown[k]; ok && now-t0 > 0.4 {
				a.keyDown[k] = now - 0.4 + 0.05
				evs = append(evs, Event{Key: name, Kitty: true, Repeat: true, Shift: shift})
			}
		}
	}

	// typed characters (layout aware); the OS provides key repeat
	if !ctrl && !meta {
		for _, r := range ebiten.AppendInputChars(nil) {
			if r == ' ' || !unicode.IsPrint(r) {
				continue
			}
			evs = append(evs, Event{Key: string(r), Kitty: true, Shift: unicode.IsUpper(r)})
		}
	}

	// letter keys: releases, and which are down right now
	letters = map[string]bool{}
	for k := ebiten.KeyA; k <= ebiten.KeyZ; k++ {
		n := letterName(k)
		if inpututil.IsKeyJustReleased(k) {
			evs = append(evs, Event{Key: n, Release: true, Kitty: true})
		}
		if ebiten.IsKeyPressed(k) || inpututil.IsKeyJustPressed(k) {
			letters[n] = true
		}
	}

	// Shift is a held key (run while walking, boost in flight)
	if shift != a.shiftOn {
		a.shiftOn = shift
		evs = append(evs, Event{Key: "shift", Kitty: true, Release: !shift})
	}

	// mouse look while walking: capture the cursor and send its motion
	if a.footOn.Load() {
		mx, my := ebiten.CursorPosition()
		if !a.captured {
			ebiten.SetCursorMode(ebiten.CursorModeCaptured)
			a.captured = true
		} else if dx, dy := mx-a.lastMX, my-a.lastMY; dx != 0 || dy != 0 {
			evs = append(evs, Event{Look: true, DX: float64(dx), DY: float64(dy)})
		}
		a.lastMX, a.lastMY = mx, my
		return
	}
	if a.captured {
		ebiten.SetCursorMode(ebiten.CursorModeVisible)
		a.captured = false
		a.lastMX, a.lastMY = -1, -1
	}

	// mouse (only while mouse flight is on, as in the terminal)
	if a.mouseOn.Load() {
		mx, my := ebiten.CursorPosition()
		a.mu.Lock()
		f := a.cur
		a.mu.Unlock()
		if f != nil {
			cx, cy := (mx-f.ox)/cw, (my-f.oy)/ch
			if cx != a.lastMX || cy != a.lastMY {
				a.lastMX, a.lastMY = cx, cy
				evs = append(evs, Event{Mouse: true, MX: cx, MY: cy, MMotion: true})
			}
			if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) {
				evs = append(evs, Event{Mouse: true, MX: cx, MY: cy, MDown: true})
			}
		}
	}
	return
}
