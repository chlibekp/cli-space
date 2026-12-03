package main

import (
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// Render modes
const (
	ModeTrue  = iota // 24-bit colour, half-block pixels (2 per cell)
	Mode256          // xterm-256 colour, half-block pixels
	ModeASCII        // coloured ASCII brightness ramp (1 pixel per cell)
	ModeMono         // monochrome ASCII
	numModes
)

var modeNames = []string{"truecolor ▀", "256-color ▀", "ASCII color", "ASCII mono"}

type Term struct {
	in, out *os.File
	old     *term.State
	Cols    int
	Rows    int
	Mode    int
	Px      int // sub-cell pixel layout (PxHalf, PxQuad, ...)
	fits    []cellFit
	cells   []OutCell
	out8    []byte
	Mouse   bool
	raw     bool

	// Native: the picture is drawn with real pixels (window or PNG), not
	// character cells. PW x PH is the size of the rendered image; the
	// overlay keeps its Cols x Rows text grid and is drawn on top.
	Native    bool
	CanNative bool // the front end can show native pixels (window)
	PW, PH    int
}

func OpenTerm() (*Term, error) {
	t := &Term{in: os.Stdin, out: os.Stdout}
	st, err := term.MakeRaw(int(t.in.Fd()))
	if err != nil {
		return nil, err
	}
	t.old = st
	t.raw = true
	// alternate screen, hide cursor, kitty keyboard protocol (press/repeat/release events)
	t.out.WriteString("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[>11u")
	t.UpdateSize()
	return t, nil
}

func (t *Term) SetMouse(on bool) {
	t.Mouse = on
	if t.out == nil { // window mode
		return
	}
	if on {
		t.out.WriteString("\x1b[?1003h\x1b[?1006h")
	} else {
		t.out.WriteString("\x1b[?1003l\x1b[?1006l")
	}
	t.Mouse = on
}

func (t *Term) Close() {
	if !t.raw {
		return
	}
	t.out.WriteString("\x1b[<u\x1b[?1003l\x1b[?1006l\x1b[0m\x1b[2J\x1b[?25h\x1b[?1049l")
	term.Restore(int(t.in.Fd()), t.old)
	t.raw = false
}

func (t *Term) UpdateSize() bool {
	w, h, err := term.GetSize(int(t.out.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		w, h = 120, 40
	}
	ch := w != t.Cols || h != t.Rows
	t.Cols, t.Rows = w, h
	return ch
}

// ---------------------------------------------------------------------------
// Input

type Event struct {
	Key     string // "w", "W", "up", "enter", "esc", "f1", ...
	Release bool
	Repeat  bool
	Kitty   bool // came via the kitty protocol (release events available)
	Shift   bool
	Ctrl    bool
	Mouse   bool
	MX, MY  int
	MBtn    int
	MDown   bool
	MMotion bool
	Look    bool // relative mouse motion (mouse look), in pixels
	DX, DY  float64
}

func (t *Term) StartReader(ch chan<- []byte) {
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := t.in.Read(buf)
			if err != nil {
				close(ch)
				return
			}
			b := make([]byte, n)
			copy(b, buf[:n])
			ch <- b
		}
	}()
}

var csiTilde = map[int]string{2: "insert", 3: "delete", 5: "pgup", 6: "pgdn", 7: "home", 8: "end", 1: "home", 4: "end",
	11: "f1", 12: "f2", 13: "f3", 14: "f4", 15: "f5", 17: "f6", 18: "f7", 19: "f8", 20: "f9", 21: "f10", 23: "f11", 24: "f12"}

func kittyName(code int) string {
	switch code {
	case 13:
		return "enter"
	case 27:
		return "esc"
	case 9:
		return "tab"
	case 127, 8:
		return "backspace"
	case 32:
		return "space"
	case 57399, 57400, 57401, 57402, 57403, 57404, 57405, 57406, 57407, 57408: // keypad digits
		return string(rune('0' + code - 57399))
	case 57409:
		return "."
	case 57413:
		return "+"
	case 57412:
		return "-"
	case 57414:
		return "enter"
	}
	if code >= 57344 {
		return "" // modifiers and other functional keys
	}
	return string(rune(code))
}

// ParseInput decodes as many complete events as possible from buf.
// It returns the events and the number of bytes consumed.
func ParseInput(buf []byte, flush bool) ([]Event, int) {
	var evs []Event
	i := 0
	for i < len(buf) {
		c := buf[i]
		if c == 0x1b {
			if i+1 >= len(buf) {
				if flush {
					evs = append(evs, Event{Key: "esc"})
					i++
					continue
				}
				break
			}
			n := buf[i+1]
			if n == '[' {
				// CSI: find final byte
				j := i + 2
				for j < len(buf) && (buf[j] < 0x40 || buf[j] > 0x7e) {
					j++
				}
				if j >= len(buf) {
					if flush {
						i = len(buf)
					}
					break
				}
				ev, ok := parseCSI(string(buf[i+2:j]), buf[j])
				if ok {
					evs = append(evs, ev)
				}
				i = j + 1
				continue
			}
			if n == 'O' {
				if i+2 >= len(buf) {
					if flush {
						i = len(buf)
					}
					break
				}
				k := map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left", 'P': "f1", 'Q': "f2", 'R': "f3", 'S': "f4", 'H': "home", 'F': "end"}[buf[i+2]]
				if k != "" {
					evs = append(evs, Event{Key: k})
				}
				i += 3
				continue
			}
			if n == 0x1b {
				evs = append(evs, Event{Key: "esc"})
				i++
				continue
			}
			// alt+key: treat as key
			i++
			continue
		}
		switch {
		case c == 3:
			evs = append(evs, Event{Key: "c", Ctrl: true})
		case c == '\r' || c == '\n':
			evs = append(evs, Event{Key: "enter"})
		case c == '\t':
			evs = append(evs, Event{Key: "tab"})
		case c == 127 || c == 8:
			evs = append(evs, Event{Key: "backspace"})
		case c == ' ':
			evs = append(evs, Event{Key: "space"})
		case c < 32:
			evs = append(evs, Event{Key: string(rune('a' + c - 1)), Ctrl: true})
		default:
			r, sz := utf8.DecodeRune(buf[i:])
			if r == utf8.RuneError && !flush && !utf8.FullRune(buf[i:]) {
				return evs, i
			}
			k := string(r)
			evs = append(evs, Event{Key: k, Shift: strings.ToLower(k) != k})
			i += sz
			continue
		}
		i++
	}
	return evs, i
}

func atoiDef(s string, d int) int {
	v, err := strconv.Atoi(s)
	if err != nil {
		return d
	}
	return v
}

func parseCSI(params string, final byte) (Event, bool) {
	if strings.HasPrefix(params, "<") && (final == 'M' || final == 'm') {
		p := strings.Split(params[1:], ";")
		if len(p) != 3 {
			return Event{}, false
		}
		b := atoiDef(p[0], 0)
		return Event{Mouse: true, MBtn: b & 3, MMotion: b&32 != 0, MDown: final == 'M', MX: atoiDef(p[1], 1) - 1, MY: atoiDef(p[2], 1) - 1, Key: "mouse"}, true
	}
	if strings.HasPrefix(params, "?") {
		if final == 'u' {
			return Event{Key: "kitty-ok"}, true
		}
		return Event{}, false
	}
	fields := strings.Split(params, ";")
	mods, evType := 1, 1
	if len(fields) > 1 {
		mp := strings.Split(fields[1], ":")
		mods = atoiDef(mp[0], 1)
		if len(mp) > 1 {
			evType = atoiDef(mp[1], 1)
		}
	}
	ev := Event{Release: evType == 3, Repeat: evType == 2, Shift: (mods-1)&1 != 0, Ctrl: (mods-1)&4 != 0}
	if len(fields) > 1 && strings.Contains(fields[1], ":") {
		ev.Kitty = true
	}
	switch final {
	case 'u':
		ev.Kitty = true
		kp := strings.Split(fields[0], ":")
		code := atoiDef(kp[0], 0)
		name := kittyName(code)
		if name == "" {
			return Event{}, false
		}
		if ev.Shift && len(name) == 1 {
			if len(kp) > 1 && kp[1] != "" {
				if sc := atoiDef(kp[1], 0); sc > 0 {
					name = string(rune(sc))
				}
			} else {
				name = strings.ToUpper(name)
			}
		}
		ev.Key = name
		return ev, true
	case 'A':
		ev.Key = "up"
	case 'B':
		ev.Key = "down"
	case 'C':
		ev.Key = "right"
	case 'D':
		ev.Key = "left"
	case 'H':
		ev.Key = "home"
	case 'F':
		ev.Key = "end"
	case 'P':
		ev.Key = "f1"
	case 'Q':
		ev.Key = "f2"
	case 'R':
		ev.Key = "f3"
	case 'S':
		ev.Key = "f4"
	case 'Z':
		ev.Key = "tab"
		ev.Shift = true
	case '~':
		k, ok := csiTilde[atoiDef(fields[0], 0)]
		if !ok {
			return Event{}, false
		}
		ev.Key = k
	default:
		return Event{}, false
	}
	return ev, true
}

// ---------------------------------------------------------------------------
// Output

type Cell struct {
	Ch    rune
	FG    [3]uint8
	BG    [3]uint8
	HasBG bool
}

type Overlay struct {
	W, H  int
	Cells []Cell
}

func NewOverlay(w, h int) *Overlay {
	return &Overlay{W: w, H: h, Cells: make([]Cell, w*h)}
}

func (o *Overlay) Clear() {
	for i := range o.Cells {
		o.Cells[i] = Cell{}
	}
}

func (o *Overlay) Set(x, y int, ch rune, fg [3]uint8) {
	if x < 0 || y < 0 || x >= o.W || y >= o.H {
		return
	}
	c := &o.Cells[y*o.W+x]
	c.Ch = ch
	c.FG = fg
}

func (o *Overlay) SetBG(x, y int, bg [3]uint8) {
	if x < 0 || y < 0 || x >= o.W || y >= o.H {
		return
	}
	c := &o.Cells[y*o.W+x]
	c.BG = bg
	c.HasBG = true
	if c.Ch == 0 {
		c.Ch = ' '
	}
}

func (o *Overlay) Text(x, y int, s string, fg [3]uint8) int {
	for _, r := range s {
		o.Set(x, y, r, fg)
		x++
	}
	return x
}

func (o *Overlay) Used(x, y int) bool {
	if x < 0 || y < 0 || x >= o.W || y >= o.H {
		return true
	}
	return o.Cells[y*o.W+x].Ch != 0
}

func (o *Overlay) Fill(x0, y0, x1, y1 int, bg [3]uint8) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			o.SetBG(x, y, bg)
		}
	}
}

// tonemap: ACES filmic + sRGB
var gammaLUT [4097]uint8

func init() {
	for i := range gammaLUT {
		v := float64(i) / 4096
		var s float64
		if v <= 0.0031308 {
			s = v * 12.92
		} else {
			s = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		gammaLUT[i] = uint8(clamp(s*255+0.5, 0, 255))
	}
}

func aces(x float32) float32 {
	if x <= 0 {
		return 0
	}
	v := (x * (2.51*x + 0.03)) / (x*(2.43*x+0.59) + 0.14)
	if v > 1 {
		return 1
	}
	return v
}

func Tonemap(c Col) [3]uint8 {
	return [3]uint8{gammaLUT[int(aces(c.R)*4096)], gammaLUT[int(aces(c.G)*4096)], gammaLUT[int(aces(c.B)*4096)]}
}

const asciiRamp = " .,:;-=+*oxO#%@"

func rgbTo256(c [3]uint8) int {
	r, g, b := int(c[0]), int(c[1]), int(c[2])
	// greys
	if absI(r-g) < 10 && absI(g-b) < 10 {
		avg := (r + g + b) / 3
		if avg < 8 {
			return 16
		}
		if avg > 238 {
			return 231
		}
		return 232 + (avg-8)*24/231
	}
	q := func(v int) int {
		if v < 48 {
			return 0
		}
		if v < 115 {
			return 1
		}
		return (v - 35) / 40
	}
	return 16 + 36*q(r) + 6*q(g) + q(b)
}

var bayer4 = [16]int{0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5}

// dither8 applies a 4x4 ordered dither before quantising to the 256-colour cube,
// which turns harsh banding in dark gradients into a fine texture.
func dither8(c [3]uint8, x, y int) [3]uint8 {
	d := (bayer4[(y&3)*4+(x&3)] - 8) * 2 // about +-16
	for i := range c {
		v := int(c[i])
		if v > 4 {
			v += d
		}
		if v < 0 {
			v = 0
		} else if v > 255 {
			v = 255
		}
		c[i] = uint8(v)
	}
	return c
}

func absI(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// OutCell is one terminal cell as it will be shown: a character with its
// foreground and background colour. In 256-colour mode FG8/BG8 hold the
// palette indices (FG/BG hold their RGB values); in mono mode no colours are
// sent and FG/BG are the usual terminal defaults.
type OutCell struct {
	Ch       rune
	FG, BG   [3]uint8
	FG8, BG8 int16
}

var monoFG = [3]uint8{204, 204, 204}

// palette256 returns the RGB value xterm uses for a 256-colour index (16-255).
func palette256(i int) [3]uint8 {
	if i >= 232 {
		g := uint8(8 + (i-232)*10)
		return [3]uint8{g, g, g}
	}
	i -= 16
	v := [6]uint8{0, 95, 135, 175, 215, 255}
	return [3]uint8{v[i/36], v[(i/6)%6], v[i%6]}
}

// Cells turns the framebuffer plus overlay into the grid of cells to show.
func (t *Term) Cells(fb []Col, w, h int, ov *Overlay) []OutCell {
	rows, cols := t.Rows, t.Cols
	if cap(t.cells) < rows*cols {
		t.cells = make([]OutCell, rows*cols)
	}
	cells := t.cells[:rows*cols]
	half := t.Mode == ModeTrue || t.Mode == Mode256
	var fits []cellFit
	if half && t.Px != PxHalf {
		sx, sy := t.PixelDims()
		fits = t.fitCells(fb, w, h, sx, sy)
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			oc := &cells[y*cols+x]
			var cell *Cell
			if ov != nil && y < ov.H && x < ov.W {
				c := &ov.Cells[y*ov.W+x]
				if c.Ch != 0 {
					cell = c
				}
			}
			switch {
			case fits != nil:
				f := &fits[y*cols+x]
				if cell != nil {
					bg := cell.BG
					if !cell.HasBG {
						m := f.bg
						if !f.plain {
							m = [3]uint8{uint8((int(f.fg[0]) + int(f.bg[0])) / 2), uint8((int(f.fg[1]) + int(f.bg[1])) / 2), uint8((int(f.fg[2]) + int(f.bg[2])) / 2)}
						}
						bg = [3]uint8{m[0] / 2, m[1] / 2, m[2] / 2}
					}
					*oc = OutCell{Ch: cell.Ch, FG: cell.FG, BG: bg}
					break
				}
				fg, bg := f.fg, f.bg
				if t.Mode == Mode256 {
					fg = dither8(fg, x, y)
					bg = dither8(bg, x+1, y)
				}
				if f.plain || (t.Mode == Mode256 && rgbTo256(fg) == rgbTo256(bg)) {
					*oc = OutCell{Ch: ' ', BG: bg}
					break
				}
				*oc = OutCell{Ch: f.g.r, FG: fg, BG: bg}
			case half:
				var top, bot [3]uint8
				if x < w && 2*y+1 < h {
					top = Tonemap(fb[2*y*w+x])
					bot = Tonemap(fb[(2*y+1)*w+x])
					if t.Mode == Mode256 {
						top = dither8(top, x, 2*y)
						bot = dither8(bot, x, 2*y+1)
					}
				}
				if cell != nil {
					bg := cell.BG
					if !cell.HasBG {
						bg = [3]uint8{uint8((int(top[0]) + int(bot[0])) / 4), uint8((int(top[1]) + int(bot[1])) / 4), uint8((int(top[2]) + int(bot[2])) / 4)}
					}
					*oc = OutCell{Ch: cell.Ch, FG: cell.FG, BG: bg}
					break
				}
				if top == bot {
					*oc = OutCell{Ch: ' ', BG: bot}
					break
				}
				*oc = OutCell{Ch: '▀', FG: top, BG: bot}
			default:
				var px Col
				if x < w && y < h {
					px = fb[y*w+x]
				}
				if cell != nil {
					var bg [3]uint8
					if cell.HasBG && t.Mode == ModeASCII {
						bg = cell.BG
					}
					*oc = OutCell{Ch: cell.Ch, FG: cell.FG, BG: bg}
					break
				}
				c := Tonemap(px)
				l := (0.2126*float64(c[0]) + 0.7152*float64(c[1]) + 0.0722*float64(c[2])) / 255
				idx := int(math.Pow(l, 0.85) * float64(len(asciiRamp)-1))
				ch := rune(asciiRamp[clampI(idx, 0, len(asciiRamp)-1)])
				*oc = OutCell{Ch: ch}
				if ch != ' ' {
					m := math.Max(float64(c[0]), math.Max(float64(c[1]), float64(c[2])))
					k := 255 / math.Max(m, 1)
					k = math.Min(k, 2.5)
					oc.FG = [3]uint8{uint8(math.Min(255, float64(c[0])*k)), uint8(math.Min(255, float64(c[1])*k)), uint8(math.Min(255, float64(c[2])*k))}
				}
			}
			switch t.Mode {
			case Mode256:
				oc.FG8, oc.BG8 = int16(rgbTo256(oc.FG)), int16(rgbTo256(oc.BG))
				oc.FG, oc.BG = palette256(int(oc.FG8)), palette256(int(oc.BG8))
			case ModeMono:
				oc.FG, oc.BG = monoFG, [3]uint8{}
			}
		}
	}
	return cells
}

// Frame encodes the framebuffer plus overlay into terminal escape sequences.
func (t *Term) Frame(fb []Col, w, h int, ov *Overlay) []byte {
	cells := t.Cells(fb, w, h, ov)
	out := t.out8[:0]
	out = append(out, "\x1b[?2026h\x1b[H"...)
	var lastFG, lastBG [3]uint8
	var lastFG8, lastBG8 int16 = -1, -1
	haveFG, haveBG := false, false
	rgb := func(pre string, c [3]uint8) {
		out = append(out, pre...)
		out = strconv.AppendInt(out, int64(c[0]), 10)
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(c[1]), 10)
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(c[2]), 10)
		out = append(out, 'm')
	}
	idx := func(pre string, i int16) {
		out = append(out, pre...)
		out = strconv.AppendInt(out, int64(i), 10)
		out = append(out, 'm')
	}
	for y := 0; y < t.Rows; y++ {
		out = append(out, "\x1b["...)
		out = strconv.AppendInt(out, int64(y+1), 10)
		out = append(out, ";1H"...)
		for x := 0; x < t.Cols; x++ {
			c := &cells[y*t.Cols+x]
			switch t.Mode {
			case Mode256:
				if c.BG8 != lastBG8 {
					lastBG8 = c.BG8
					idx("\x1b[48;5;", c.BG8)
				}
				if c.Ch != ' ' && c.FG8 != lastFG8 {
					lastFG8 = c.FG8
					idx("\x1b[38;5;", c.FG8)
				}
			case ModeMono:
			default:
				if !haveBG || c.BG != lastBG {
					lastBG, haveBG = c.BG, true
					rgb("\x1b[48;2;", c.BG)
				}
				if c.Ch != ' ' && (!haveFG || c.FG != lastFG) {
					lastFG, haveFG = c.FG, true
					rgb("\x1b[38;2;", c.FG)
				}
			}
			out = utf8.AppendRune(out, c.Ch)
		}
	}
	out = append(out, "\x1b[0m\x1b[?2026l"...)
	t.out8 = out
	return out
}

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
