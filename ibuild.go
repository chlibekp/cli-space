package main

// Building blocks for interiors: rooms with walls, doorways, windows, trims,
// ceiling lights, and props (consoles, seats, bunks, crates, plants...).

import (
	"image"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const wallT = 0.2

type IB struct {
	in *Interior
}

func newIB(name string) *IB {
	return &IB{in: &Interior{Name: name, Amb: RGB(0.05, 0.055, 0.065)}}
}

func (b *IB) add(lo, hi Vec3, m Mat, c Col) int {
	lo, hi = vmin(lo, hi), vmax(lo, hi)
	b.in.Boxes = append(b.in.Boxes, IBox{Min: lo, Max: hi, Mat: m, Col: c, Door: -1, Decal: -1, Link: -1})
	return len(b.in.Boxes) - 1
}

// addSplit adds a box cut into pieces no longer than 8 m along X and Y, so
// lightmaps keep their resolution.
func (b *IB) addSplit(lo, hi Vec3, m Mat, c Col) {
	lo, hi = vmin(lo, hi), vmax(lo, hi)
	nx := max(1, int(math.Ceil((hi.X-lo.X)/8)))
	ny := max(1, int(math.Ceil((hi.Y-lo.Y)/8)))
	nz := max(1, int(math.Ceil((hi.Z-lo.Z)/8)))
	for i := 0; i < nx; i++ {
		for j := 0; j < ny; j++ {
			for k := 0; k < nz; k++ {
				a := V(lo.X+(hi.X-lo.X)*float64(i)/float64(nx), lo.Y+(hi.Y-lo.Y)*float64(j)/float64(ny), lo.Z+(hi.Z-lo.Z)*float64(k)/float64(nz))
				z := V(lo.X+(hi.X-lo.X)*float64(i+1)/float64(nx), lo.Y+(hi.Y-lo.Y)*float64(j+1)/float64(ny), lo.Z+(hi.Z-lo.Z)*float64(k+1)/float64(nz))
				b.add(a, z, m, c)
			}
		}
	}
}

func (b *IB) last() *IBox { return &b.in.Boxes[len(b.in.Boxes)-1] }

func (b *IB) emissive(lo, hi Vec3, m Mat, emit Col) int {
	i := b.add(lo, hi, m, RGB(0.6, 0.6, 0.6))
	b.in.Boxes[i].Emit = emit
	b.in.Boxes[i].Flags |= FNoShadow
	return i
}

func (b *IB) light(p Vec3, c Col, rng, size float64) {
	b.in.Lights = append(b.in.Lights, ILight{Pos: p, Col: c, Range: rng, Size: size})
}

// lamp is a ceiling light strip with its light just below.
func (b *IB) lamp(lo, hi Vec3, c Col, inten, rng float64) {
	i := b.emissive(lo, hi, MatLight, c.Mul(inten*0.35))
	b.in.Boxes[i].Flags |= FNoCollide
	cen := lo.Add(hi).Mul(0.5)
	size := math.Max(hi.X-lo.X, hi.Y-lo.Y)
	if size > 3 {
		// long strips: several lights along the strip
		n := int(math.Ceil(size / 3))
		for k := 0; k < n; k++ {
			f := (float64(k) + 0.5) / float64(n)
			p := V(mix(lo.X, hi.X, f), mix(lo.Y, hi.Y, f), lo.Z-0.25)
			if hi.X-lo.X < hi.Y-lo.Y {
				p.X = cen.X
			} else {
				p.Y = cen.Y
			}
			b.light(p, c.Mul(inten/float64(n)*math.Min(size/3, float64(n))), rng, 0.3)
		}
		return
	}
	b.light(V(cen.X, cen.Y, lo.Z-0.25), c.Mul(inten), rng, 0.25)
}

func (b *IB) zone(name string, lo, hi Vec3) {
	b.in.Zones = append(b.in.Zones, Zone{name, vmin(lo, hi).Sub(V(0.1, 0.1, 0.5)), vmax(lo, hi).Add(V(0.1, 0.1, 0.5))})
}

func (b *IB) item(kind int, p Vec3, rad float64, label string, arg int) {
	b.in.Items = append(b.in.Items, Item{Kind: kind, Pos: p, Rad: rad, Label: label, Arg: arg})
}

func (b *IB) door(lo, hi Vec3, axis int, dir float64, name string, col Col) *Door {
	i := b.add(lo, hi, MatPanel, col)
	d := &Door{Box: i, Axis: axis, Dir: dir, Auto: true, Name: name, Port: -1}
	b.in.Boxes[i].Door = int16(len(b.in.Doors))
	b.in.Doors = append(b.in.Doors, d)
	return d
}

func (b *IB) glass(lo, hi Vec3) {
	i := b.add(lo, hi, MatGlass, RGB(1, 1, 1))
	b.in.Boxes[i].Flags |= FSeeThrough | FNoShadow
}

func (b *IB) portal(lo, hi Vec3) int {
	i := b.add(lo, hi, MatPortal, RGB(0, 0, 0))
	bx := &b.in.Boxes[i]
	bx.Flags |= FSeeThrough | FNoShadow | FNoCollide
	bx.Link = int16(len(b.in.Links))
	b.in.Links = append(b.in.Links, Link{})
	return int(bx.Link)
}

// ---------------------------------------------------------------------------
// Signs: text rendered into an alpha mask and shown on a box face.

var (
	signFontOnce sync.Once
	signFont     *opentype.Font
)

func textMask(s string, px int) *image.Alpha {
	signFontOnce.Do(func() {
		signFont, _ = opentype.Parse(gobold.TTF)
	})
	if signFont == nil {
		return image.NewAlpha(image.Rect(0, 0, 1, 1))
	}
	face, err := opentype.NewFace(signFont, &opentype.FaceOptions{Size: float64(px), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return image.NewAlpha(image.Rect(0, 0, 1, 1))
	}
	adv := font.MeasureString(face, s).Ceil()
	m := face.Metrics()
	h := (m.Ascent + m.Descent).Ceil()
	pad := px / 4
	img := image.NewAlpha(image.Rect(0, 0, adv+pad*2, h+pad))
	d := font.Drawer{Dst: img, Src: image.White, Face: face, Dot: fixed.P(pad, pad/2+m.Ascent.Ceil())}
	d.DrawString(s)
	return img
}

// sign places a glowing text panel on a wall surface at c, facing direction n
// (one of ±X, ±Y), letters are h metres tall.
func (b *IB) sign(c Vec3, n Vec3, text string, h float64, col Col) {
	a := textMask(strings.ToUpper(text), 48)
	asp := float64(a.Rect.Dx()) / float64(a.Rect.Dy())
	w := h * asp
	th := math.Min(0.06, h*0.4)
	var lo, hi Vec3
	var face int8
	switch {
	case n.X > 0.5:
		lo, hi, face = V(c.X, c.Y-w/2, c.Z-h/2), V(c.X+th, c.Y+w/2, c.Z+h/2), 1
	case n.X < -0.5:
		lo, hi, face = V(c.X-th, c.Y-w/2, c.Z-h/2), V(c.X, c.Y+w/2, c.Z+h/2), 0
	case n.Y > 0.5:
		lo, hi, face = V(c.X-w/2, c.Y, c.Z-h/2), V(c.X+w/2, c.Y+th, c.Z+h/2), 3
	default:
		lo, hi, face = V(c.X-w/2, c.Y-th, c.Z-h/2), V(c.X+w/2, c.Y, c.Z+h/2), 2
	}
	i := b.add(lo, hi, MatSign, RGB(0.02, 0.02, 0.025))
	bx := &b.in.Boxes[i]
	bx.Emit = col
	bx.Flags |= FNoCollide | FNoShadow
	bx.Decal = int16(len(b.in.Decals))
	bx.DecalFace = face
	b.in.Decals = append(b.in.Decals, Decal{A: a})
}

// ---------------------------------------------------------------------------
// Rooms

type Style struct {
	Floor, Wall, Ceil          Mat
	FloorCol, WallCol, CeilCol Col
	Trim, Accent               Col
	LightCol                   Col
	LightInt                   float64
	LightGap                   float64 // spacing of ceiling light strips
	Gloss                      float32
	NoCeilLights               bool
}

var (
	stShip = Style{Floor: MatFloor, Wall: MatPanel, Ceil: MatCeil,
		FloorCol: RGB(0.18, 0.19, 0.2), WallCol: RGB(0.52, 0.54, 0.56), CeilCol: RGB(0.6, 0.6, 0.62),
		Trim: RGB(0.08, 0.085, 0.09), Accent: RGB(0.08, 0.3, 0.55), LightCol: RGB(1.0, 0.97, 0.92), LightInt: 4.5, LightGap: 3.5}
	stIndustrial = Style{Floor: MatGrate, Wall: MatPanel, Ceil: MatPaint,
		FloorCol: RGB(0.32, 0.32, 0.3), WallCol: RGB(0.36, 0.37, 0.36), CeilCol: RGB(0.22, 0.22, 0.22),
		Trim: RGB(0.06, 0.06, 0.06), Accent: RGB(0.65, 0.42, 0.04), LightCol: RGB(1.0, 0.86, 0.66), LightInt: 4, LightGap: 4}
	stBridge = Style{Floor: MatCarpet, Wall: MatPanel, Ceil: MatCeil,
		FloorCol: RGB(0.07, 0.08, 0.1), WallCol: RGB(0.3, 0.32, 0.35), CeilCol: RGB(0.4, 0.42, 0.45),
		Trim: RGB(0.04, 0.045, 0.05), Accent: RGB(0.05, 0.35, 0.6), LightCol: RGB(0.75, 0.85, 1.0), LightInt: 2.4, LightGap: 4}
	stConcourse = Style{Floor: MatTile, Wall: MatPanel, Ceil: MatCeil,
		FloorCol: RGB(0.42, 0.42, 0.4), WallCol: RGB(0.66, 0.66, 0.64), CeilCol: RGB(0.7, 0.7, 0.7),
		Trim: RGB(0.12, 0.12, 0.13), Accent: RGB(0.75, 0.45, 0.08), LightCol: RGB(1.0, 0.96, 0.9), LightInt: 9, LightGap: 6, Gloss: 0.16}
	stQuarters = Style{Floor: MatCarpet, Wall: MatPanel, Ceil: MatCeil,
		FloorCol: RGB(0.25, 0.16, 0.1), WallCol: RGB(0.6, 0.56, 0.5), CeilCol: RGB(0.62, 0.6, 0.57),
		Trim: RGB(0.2, 0.13, 0.08), Accent: RGB(0.4, 0.25, 0.12), LightCol: RGB(1.0, 0.85, 0.65), LightInt: 3, LightGap: 3.5}
	stMed = Style{Floor: MatFloor, Wall: MatPanel, Ceil: MatCeil,
		FloorCol: RGB(0.55, 0.58, 0.58), WallCol: RGB(0.75, 0.78, 0.78), CeilCol: RGB(0.8, 0.8, 0.8),
		Trim: RGB(0.3, 0.32, 0.33), Accent: RGB(0.1, 0.55, 0.45), LightCol: RGB(0.95, 1.0, 1.0), LightInt: 5, LightGap: 3}
	stHangar = Style{Floor: MatFloor, Wall: MatPanel, Ceil: MatPaint,
		FloorCol: RGB(0.22, 0.23, 0.24), WallCol: RGB(0.4, 0.41, 0.42), CeilCol: RGB(0.25, 0.25, 0.26),
		Trim: RGB(0.07, 0.07, 0.07), Accent: RGB(0.7, 0.45, 0.05), LightCol: RGB(1.0, 0.95, 0.88), LightInt: 30, LightGap: 14, Gloss: 0.12}
)

const (
	OpHole = iota
	OpDoor
	OpGlass
	OpAirlock // outer airlock door (locked unless docked)
)

// Opening in a wall. Wall: 0 -X, 1 +X, 2 -Y, 3 +Y. C is the centre along the
// wall, Sill the bottom above the floor.
type Opening struct {
	Wall    int
	C, W, H float64
	Sill    float64
	Kind    int
	Name    string
}

// room builds a room whose free space is lo..hi. skip is a bitmask of walls
// not to build (1<<0 -X, 1<<1 +X, 1<<2 -Y, 1<<3 +Y, 1<<4 floor, 1<<5 ceiling).
func (b *IB) room(name string, lo, hi Vec3, st Style, skip int, ops ...Opening) {
	if name != "" {
		b.zone(name, lo, hi)
	}
	t := wallT
	if skip&(1<<4) == 0 {
		b.addSplit(V(lo.X-t, lo.Y-t, lo.Z-t), V(hi.X+t, hi.Y+t, lo.Z), st.Floor, st.FloorCol)
		if st.Gloss > 0 {
			for i := range b.in.Boxes {
				bx := &b.in.Boxes[i]
				if bx.Max.Z == lo.Z && bx.Mat == st.Floor && bx.Gloss == 0 && bx.Min.X >= lo.X-t-1e-9 && bx.Max.X <= hi.X+t+1e-9 && bx.Min.Y >= lo.Y-t-1e-9 && bx.Max.Y <= hi.Y+t+1e-9 {
					bx.Gloss = st.Gloss
				}
			}
		}
	}
	if skip&(1<<5) == 0 {
		b.addSplit(V(lo.X-t, lo.Y-t, hi.Z), V(hi.X+t, hi.Y+t, hi.Z+t), st.Ceil, st.CeilCol)
	}
	for w := 0; w < 4; w++ {
		if skip&(1<<w) != 0 {
			continue
		}
		var mine []Opening
		for _, o := range ops {
			if o.Wall == w {
				mine = append(mine, o)
			}
		}
		b.wall(w, lo, hi, st, mine)
	}
	if !st.NoCeilLights {
		b.ceilingLights(lo, hi, st)
	}
}

func (b *IB) ceilingLights(lo, hi Vec3, st Style) {
	gap := st.LightGap
	if gap <= 0 {
		gap = 4
	}
	sx, sy := hi.X-lo.X, hi.Y-lo.Y
	z := hi.Z
	if sy >= sx {
		n := max(1, int(math.Round(sx/gap)))
		for i := 0; i < n; i++ {
			x := lo.X + sx*(float64(i)+0.5)/float64(n)
			// strips broken into segments every ~6 m
			segs := max(1, int(math.Ceil(sy/6)))
			for k := 0; k < segs; k++ {
				y0 := lo.Y + sy*float64(k)/float64(segs) + 0.6
				y1 := lo.Y + sy*float64(k+1)/float64(segs) - 0.6
				if y1-y0 < 0.4 {
					y0, y1 = lo.Y+sy*float64(k)/float64(segs)+0.1, lo.Y+sy*float64(k+1)/float64(segs)-0.1
				}
				b.lamp(V(x-0.15, y0, z-0.05), V(x+0.15, y1, z), st.LightCol, st.LightInt, math.Max(8, (hi.Z-lo.Z)*3))
			}
		}
	} else {
		n := max(1, int(math.Round(sy/gap)))
		for i := 0; i < n; i++ {
			y := lo.Y + sy*(float64(i)+0.5)/float64(n)
			segs := max(1, int(math.Ceil(sx/6)))
			for k := 0; k < segs; k++ {
				x0 := lo.X + sx*float64(k)/float64(segs) + 0.6
				x1 := lo.X + sx*float64(k+1)/float64(segs) - 0.6
				if x1-x0 < 0.4 {
					x0, x1 = lo.X+sx*float64(k)/float64(segs)+0.1, lo.X+sx*float64(k+1)/float64(segs)-0.1
				}
				b.lamp(V(x0, y-0.15, z-0.05), V(x1, y+0.15, z), st.LightCol, st.LightInt, math.Max(8, (hi.Z-lo.Z)*3))
			}
		}
	}
}

// wall builds one wall with its openings, trims and door frames.
func (b *IB) wall(w int, lo, hi Vec3, st Style, ops []Opening) {
	t := wallT
	alongX := w >= 2 // ±Y walls run along X
	var s0, s1 float64
	if alongX {
		s0, s1 = lo.X-t, hi.X+t
	} else {
		s0, s1 = lo.Y-t, hi.Y+t
	}
	z0, z1 := lo.Z, hi.Z
	// thickness range across the wall
	var c0, c1 float64
	var inward float64
	switch w {
	case 0:
		c0, c1, inward = lo.X-t, lo.X, 1
	case 1:
		c0, c1, inward = hi.X, hi.X+t, -1
	case 2:
		c0, c1, inward = lo.Y-t, lo.Y, 1
	case 3:
		c0, c1, inward = hi.Y, hi.Y+t, -1
	}
	inner := c1
	if inward < 0 {
		inner = c0
	}
	mk := func(sa, sb, za, zb, ca, cb float64) (Vec3, Vec3) {
		if alongX {
			return V(sa, ca, za), V(sb, cb, zb)
		}
		return V(ca, sa, za), V(cb, sb, zb)
	}
	piece := func(sa, sb, za, zb float64, trim bool) {
		if sb-sa < 1e-3 || zb-za < 1e-3 {
			return
		}
		a, c := mk(sa, sb, za, zb, c0, c1)
		b.addSplit(a, c, st.Wall, st.WallCol)
		if trim && zb-za > 1.3 && za <= z0+1e-6 {
			// kick plate and accent stripe, slightly proud of the wall
			pa, pb := inner, inner+inward*0.025
			a, c = mk(sa, sb, z0, z0+0.14, math.Min(pa, pb), math.Max(pa, pb))
			b.add(a, c, MatPaint, st.Trim)
			b.last().Flags |= FNoCollide
			a, c = mk(sa, sb, z0+1.02, z0+1.1, math.Min(pa, pb), math.Max(pa, pb))
			b.add(a, c, MatPaint, st.Accent)
			b.last().Flags |= FNoCollide
		}
	}
	// sort openings
	for i := range ops {
		for j := i + 1; j < len(ops); j++ {
			if ops[j].C < ops[i].C {
				ops[i], ops[j] = ops[j], ops[i]
			}
		}
	}
	cur := s0
	for _, o := range ops {
		oa, ob := o.C-o.W/2, o.C+o.W/2
		piece(cur, oa, z0, z1, true)
		top := z0 + o.Sill + o.H
		piece(oa, ob, top, z1, false)
		if o.Sill > 0 {
			piece(oa, ob, z0, z0+o.Sill, false)
		}
		// frame
		fa, fb := inner-inward*0.02, inner+inward*0.05
		fa, fb = math.Min(fa, fb), math.Max(fa, fb)
		fz0 := z0 + o.Sill
		fr := 0.09
		a, c := mk(oa-fr, oa, fz0, top+fr, fa, fb)
		b.add(a, c, MatMetal, st.Trim.Mul(2))
		a, c = mk(ob, ob+fr, fz0, top+fr, fa, fb)
		b.add(a, c, MatMetal, st.Trim.Mul(2))
		a, c = mk(oa, ob, top, top+fr, fa, fb)
		b.add(a, c, MatMetal, st.Trim.Mul(2))
		switch o.Kind {
		case OpGlass:
			cm := (c0 + c1) / 2
			a, c = mk(oa, ob, fz0, top, cm-0.02, cm+0.02)
			b.glass(a, c)
			// window sill
			if o.Sill > 0.3 {
				pa, pb := inner, inner+inward*0.12
				a, c = mk(oa, ob, fz0-0.05, fz0, math.Min(pa, pb), math.Max(pa, pb))
				b.add(a, c, MatMetal, st.Trim.Mul(2.5))
			}
		case OpDoor, OpAirlock:
			cm := (c0 + c1) / 2
			a, c = mk(oa, ob, fz0, top, cm-0.05, cm+0.05)
			ax := 1
			if alongX {
				ax = 0
			}
			col := RGB(0.45, 0.47, 0.5)
			if o.Kind == OpAirlock {
				col = RGB(0.55, 0.42, 0.12)
			}
			d := b.door(a, c, ax, 1, o.Name, col)
			if o.Kind == OpAirlock {
				d.Airlock = true
				d.Auto = true
				d.Locked = true
				d.Lock = "Airlock sealed: nothing docked here"
			}
			// door status light above the frame
			la, lb := inner, inner+inward*0.04
			lc := (oa + ob) / 2
			a, c = mk(lc-0.18, lc+0.18, top+0.14, top+0.22, math.Min(la, lb), math.Max(la, lb))
			gc := RGB(0.1, 1.0, 0.35)
			if o.Kind == OpAirlock {
				gc = RGB(1.0, 0.55, 0.1)
			}
			b.emissive(a, c, MatLight, gc.Mul(0.8))
			b.last().Flags |= FNoCollide
		}
		cur = ob
	}
	piece(cur, s1, z0, z1, true)
}

// ---------------------------------------------------------------------------
// Props

func (b *IB) console(x0, y0, x1, y1, floor float64, facing Vec3, scr Col) {
	// desk body
	b.add(V(x0, y0, floor), V(x1, y1, floor+0.78), MatPaint, RGB(0.12, 0.13, 0.14))
	// top
	b.add(V(x0-0.03, y0-0.03, floor+0.78), V(x1+0.03, y1+0.03, floor+0.82), MatMetal, RGB(0.25, 0.26, 0.28))
	// flat screen on top, at the back
	switch {
	case facing.Y < -0.5: // operator stands at -Y... screen faces -Y
		b.add(V(x0+0.05, y1-0.1, floor+0.82), V(x1-0.05, y1-0.04, floor+1.35), MatPaint, RGB(0.05, 0.05, 0.06))
		i := b.add(V(x0+0.08, y1-0.11, floor+0.86), V(x1-0.08, y1-0.1, floor+1.31), MatScreen, RGB(0, 0, 0))
		b.in.Boxes[i].Emit = scr
		b.in.Boxes[i].Flags |= FNoCollide
	case facing.Y > 0.5:
		b.add(V(x0+0.05, y0+0.04, floor+0.82), V(x1-0.05, y0+0.1, floor+1.35), MatPaint, RGB(0.05, 0.05, 0.06))
		i := b.add(V(x0+0.08, y0+0.1, floor+0.86), V(x1-0.08, y0+0.11, floor+1.31), MatScreen, RGB(0, 0, 0))
		b.in.Boxes[i].Emit = scr
		b.in.Boxes[i].Flags |= FNoCollide
	case facing.X > 0.5:
		b.add(V(x0+0.04, y0+0.05, floor+0.82), V(x0+0.1, y1-0.05, floor+1.35), MatPaint, RGB(0.05, 0.05, 0.06))
		i := b.add(V(x0+0.1, y0+0.08, floor+0.86), V(x0+0.11, y1-0.08, floor+1.31), MatScreen, RGB(0, 0, 0))
		b.in.Boxes[i].Emit = scr
		b.in.Boxes[i].Flags |= FNoCollide
	default:
		b.add(V(x1-0.1, y0+0.05, floor+0.82), V(x1-0.04, y1-0.05, floor+1.35), MatPaint, RGB(0.05, 0.05, 0.06))
		i := b.add(V(x1-0.11, y0+0.08, floor+0.86), V(x1-0.1, y1-0.08, floor+1.31), MatScreen, RGB(0, 0, 0))
		b.in.Boxes[i].Emit = scr
		b.in.Boxes[i].Flags |= FNoCollide
	}
	// a strip of glowing buttons along the front edge
	cx := (x0 + x1) / 2
	cy := (y0 + y1) / 2
	_ = cx
	_ = cy
}

// chair: seat facing direction f (unit, horizontal).
func (b *IB) chair(x, y, floor float64, f Vec3, col Col) {
	w := 0.28
	b.add(V(x-0.05, y-0.05, floor), V(x+0.05, y+0.05, floor+0.42), MatMetal, RGB(0.2, 0.2, 0.22))
	b.add(V(x-w, y-w, floor+0.42), V(x+w, y+w, floor+0.52), MatFabric, col)
	// backrest behind (opposite of facing)
	bx, by := x-f.X*(w-0.05), y-f.Y*(w-0.05)
	if math.Abs(f.X) > 0.5 {
		b.add(V(bx-0.05, by-w, floor+0.52), V(bx+0.05, by+w, floor+1.15), MatFabric, col)
	} else {
		b.add(V(bx-w, by-0.05, floor+0.52), V(bx+w, by+0.05, floor+1.15), MatFabric, col)
	}
}

// pilotSeat: a big seat with armrests and side panels.
func (b *IB) pilotSeat(x, y, floor float64, col Col) {
	b.add(V(x-0.12, y-0.2, floor), V(x+0.12, y+0.2, floor+0.38), MatMetal, RGB(0.15, 0.15, 0.17))
	b.add(V(x-0.34, y-0.32, floor+0.38), V(x+0.34, y+0.3, floor+0.52), MatFabric, col)
	b.add(V(x-0.34, y-0.42, floor+0.5), V(x+0.34, y-0.3, floor+1.45), MatFabric, col)
	b.add(V(x-0.18, y-0.44, floor+1.25), V(x+0.18, y-0.32, floor+1.48), MatFabric, col.Mul(0.7))
	for _, s := range []float64{-1, 1} {
		b.add(V(x+s*0.34, y-0.3, floor+0.52), V(x+s*0.44, y+0.3, floor+0.72), MatRubber, RGB(0.05, 0.05, 0.05))
		// side stick / throttle
		b.add(V(x+s*0.39-0.02, y+0.15, floor+0.72), V(x+s*0.39+0.02, y+0.19, floor+0.9), MatMetal, RGB(0.1, 0.1, 0.1))
	}
}

func (b *IB) bunk(x0, y0, x1, y1, floor float64, col Col) {
	b.add(V(x0, y0, floor), V(x1, y1, floor+0.45), MatPaint, RGB(0.2, 0.21, 0.22))
	b.add(V(x0+0.03, y0+0.03, floor+0.45), V(x1-0.03, y1-0.03, floor+0.6), MatFabric, col)
	// pillow
	if y1-y0 > x1-x0 {
		b.add(V(x0+0.1, y1-0.45, floor+0.6), V(x1-0.1, y1-0.1, floor+0.7), MatFabric, RGB(0.8, 0.8, 0.78))
	} else {
		b.add(V(x1-0.45, y0+0.1, floor+0.6), V(x1-0.1, y1-0.1, floor+0.7), MatFabric, RGB(0.8, 0.8, 0.78))
	}
	// upper bunk
	b.add(V(x0, y0, floor+1.3), V(x1, y1, floor+1.42), MatPaint, RGB(0.2, 0.21, 0.22))
	b.add(V(x0+0.03, y0+0.03, floor+1.42), V(x1-0.03, y1-0.03, floor+1.55), MatFabric, col.Mul(0.85))
	// reading light
	b.emissive(V(x0+0.05, y0+0.05, floor+1.26), V(x0+0.25, y0+0.25, floor+1.3), MatLight, RGB(1, 0.8, 0.55).Mul(0.6))
	b.last().Flags |= FNoCollide
	b.light(V(x0+0.15, y0+0.15, floor+1.1), RGB(1, 0.8, 0.55).Mul(0.8), 3, 0.08)
}

func (b *IB) lockers(x0, y0, x1, y1, floor, h float64, col Col) {
	alongY := y1-y0 > x1-x0
	n := 0
	if alongY {
		n = max(1, int((y1-y0)/0.5))
	} else {
		n = max(1, int((x1-x0)/0.5))
	}
	for i := 0; i < n; i++ {
		f0, f1 := float64(i)/float64(n), float64(i+1)/float64(n)
		var lo, hi Vec3
		if alongY {
			lo, hi = V(x0, mix(y0, y1, f0)+0.01, floor), V(x1, mix(y0, y1, f1)-0.01, floor+h)
		} else {
			lo, hi = V(mix(x0, x1, f0)+0.01, y0, floor), V(mix(x0, x1, f1)-0.01, y1, floor+h)
		}
		c := col.Mul(0.9 + 0.2*hashF(uint32(i*31+int(x0*7)+int(y0*13))))
		b.add(lo, hi, MatPanel, c)
	}
}

func (b *IB) crateStack(x, y, floor float64, seed int) {
	cols := []Col{RGB(0.5, 0.3, 0.08), RGB(0.12, 0.25, 0.42), RGB(0.35, 0.36, 0.34), RGB(0.15, 0.32, 0.18), RGB(0.55, 0.12, 0.08)}
	h := 0.0
	for k := 0; k < 1+seed%3; k++ {
		s := 0.6 + 0.5*hashF(uint32(seed*17+k))
		c := cols[(seed+k)%len(cols)]
		ox := (hashF(uint32(seed*5+k*3)) - 0.5) * 0.2
		b.add(V(x-s/2+ox, y-s/2, floor+h), V(x+s/2+ox, y+s/2, floor+h+s*0.8), MatCrate, c)
		h += s * 0.8
	}
}

func (b *IB) plant(x, y, floor, s float64) {
	b.add(V(x-0.3*s, y-0.3*s, floor), V(x+0.3*s, y+0.3*s, floor+0.45*s), MatPaint, RGB(0.32, 0.3, 0.27))
	b.add(V(x-0.33*s, y-0.33*s, floor+0.45*s), V(x+0.33*s, y+0.33*s, floor+0.5*s), MatMetal, RGB(0.25, 0.24, 0.22))
	b.add(V(x-0.27*s, y-0.27*s, floor+0.5*s), V(x+0.27*s, y+0.27*s, floor+0.52*s), MatRubber, RGB(0.09, 0.06, 0.04))
	// a stem and a crown of leaf clusters of different sizes and greens
	b.add(V(x-0.03*s, y-0.03*s, floor+0.5*s), V(x+0.03*s, y+0.03*s, floor+1.0*s), MatWood, RGB(0.2, 0.13, 0.07))
	seed := uint32(math.Float64bits(x*13+y*7) >> 24)
	for k := 0; k < 7; k++ {
		h := uint32(k)*977 + seed
		r := (0.12 + 0.16*hashF(h)) * s
		ox := (hashF(h+1) - 0.5) * 0.6 * s
		oy := (hashF(h+2) - 0.5) * 0.6 * s
		oz := (0.75 + 0.6*hashF(h+3)) * s
		g := RGB(0.08+0.08*hashF(h+4), 0.25+0.2*hashF(h+5), 0.06+0.05*hashF(h+6))
		i := b.add(V(x+ox-r, y+oy-r, floor+oz-r*0.8), V(x+ox+r, y+oy+r, floor+oz+r*0.8), MatPlant, g)
		b.in.Boxes[i].Flags |= FNoCollide
	}
	b.add(V(x-0.2*s, y-0.2*s, floor+0.5*s), V(x+0.2*s, y+0.2*s, floor+0.9*s), MatPlant, RGB(0.1, 0.3, 0.08))
}

// cutFloor makes a hole lo..hi (x, y) in the floor slabs whose top is at z,
// splitting them around it.
// Boxes keep their indices (doors and buttons refer to boxes by index): a cut
// box is replaced in place by its first piece, or by a hidden sliver.
func (b *IB) cutFloor(lo, hi Vec3, z float64) {
	n := len(b.in.Boxes)
	for i := 0; i < n; i++ {
		bx := b.in.Boxes[i]
		if bx.Door >= 0 || math.Abs(bx.Max.Z-z) > 1e-6 || bx.Max.Z-bx.Min.Z > wallT+1e-6 || bx.Max.X <= lo.X || bx.Min.X >= hi.X || bx.Max.Y <= lo.Y || bx.Min.Y >= hi.Y {
			continue
		}
		var add []IBox
		piece := func(x0, y0, x1, y1 float64) {
			if x1-x0 > 1e-6 && y1-y0 > 1e-6 {
				p := bx
				p.Min.X, p.Min.Y, p.Max.X, p.Max.Y = x0, y0, x1, y1
				add = append(add, p)
			}
		}
		piece(bx.Min.X, bx.Min.Y, bx.Max.X, lo.Y)
		piece(bx.Min.X, hi.Y, bx.Max.X, bx.Max.Y)
		piece(bx.Min.X, math.Max(lo.Y, bx.Min.Y), lo.X, math.Min(hi.Y, bx.Max.Y))
		piece(hi.X, math.Max(lo.Y, bx.Min.Y), bx.Max.X, math.Min(hi.Y, bx.Max.Y))
		if len(add) == 0 {
			// wholly inside the hole: shrink to an invisible sliver under the floor
			p := bx
			p.Min = V(lo.X, lo.Y, z-wallT)
			p.Max = p.Min.Add(V(1e-4, 1e-4, 1e-4))
			p.Flags |= FNoCollide | FNoShadow
			b.in.Boxes[i] = p
			continue
		}
		b.in.Boxes[i] = add[0]
		b.in.Boxes = append(b.in.Boxes, add[1:]...)
	}
}

func (b *IB) table(x0, y0, x1, y1, floor float64, col Col) {
	b.add(V(x0, y0, floor+0.72), V(x1, y1, floor+0.77), MatWood, col)
	cx, cy := (x0+x1)/2, (y0+y1)/2
	b.add(V(cx-0.06, cy-0.06, floor), V(cx+0.06, cy+0.06, floor+0.72), MatMetal, RGB(0.3, 0.3, 0.32))
	b.add(V(cx-0.3, cy-0.3, floor), V(cx+0.3, cy+0.3, floor+0.03), MatMetal, RGB(0.3, 0.3, 0.32))
}

// pipeRun: a horizontal pipe along Y or X near the ceiling (square section).
func (b *IB) pipeRun(a, c Vec3, r float64, col Col) {
	lo := vmin(a, c).Sub(V(r, r, r))
	hi := vmax(a, c).Add(V(r, r, r))
	i := b.add(lo, hi, MatPipe, col)
	b.in.Boxes[i].Flags |= FNoCollide
}

func (b *IB) holo(lo, hi Vec3, col Col) {
	i := b.add(lo, hi, MatHolo, RGB(0, 0, 0))
	b.in.Boxes[i].Emit = col
	b.in.Boxes[i].Flags |= FSeeThrough | FNoShadow | FNoCollide
}

func (b *IB) railing(a, c Vec3, h float64) {
	b.add(vmin(a, c).Add(V(0, 0, h-0.05)), vmax(a, c).Add(V(0.05, 0.05, h)), MatMetal, RGB(0.5, 0.5, 0.52))
	l := c.Sub(a).Len()
	n := int(l / 1.2)
	for i := 0; i <= n; i++ {
		p := a.Lerp(c, float64(i)/math.Max(float64(n), 1))
		b.add(p, p.Add(V(0.05, 0.05, h)), MatMetal, RGB(0.45, 0.45, 0.47))
	}
	b.glass(vmin(a, c).Add(V(0.01, 0.01, 0.1)), vmax(a, c).Add(V(0.04, 0.04, h-0.06)))
	b.last().Flags &^= FNoCollide
}

func (b *IB) finish() *Interior {
	in := b.in
	in.Build()
	return in
}
