package main

// Interiors: the walkable decks of ships and stations. They are built from
// axis-aligned boxes in local metres (+X starboard, +Y forward, +Z up, the
// same axes as the exterior meshes), ray traced through a BVH, and lit with
// lightmaps baked once per interior (direct light with soft shadows, ambient
// occlusion and a little bounce light). Windows are real glass: rays that pass
// through them show the live space scene behind, and portals (open airlocks)
// continue rays into a docked ship or station.

import (
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

type Mat uint8

const (
	MatPaint   Mat = iota // painted metal
	MatPanel              // wall panelling with seams
	MatFloor              // deck plating
	MatGrate              // open grating
	MatCeil               // ceiling tiles with vents
	MatLight              // emissive light panel
	MatScreen             // animated display
	MatGlass              // window
	MatCarpet             // soft floor
	MatWood               // wood veneer
	MatHazard             // yellow and black stripes
	MatFabric             // upholstery
	MatPlant              // greenery
	MatMetal              // brushed steel
	MatCrate              // cargo crate
	MatRubber             // dark rubber/composite
	MatReactor            // glowing reactor core
	MatHolo               // hologram (additive, not solid)
	MatSign               // emissive sign (with a decal)
	MatPortal             // invisible link to another interior
	MatTile               // polished stone tiles
	MatPipe               // pipes and conduits
	MatForce              // force field (hangar mouth): faint, see-through
)

// box flags
const (
	FNoCollide = 1 << iota
	FNoShadow
	FSeeThrough // glass, holo, portal, force field: rays continue
	FStair      // walkable step
)

type IBox struct {
	Min, Max  Vec3
	Mat       Mat
	Col       Col
	Emit      Col
	Gloss     float32 // mirror reflection strength (polished floors)
	Flags     uint16
	Door      int16 // index into Doors, -1 if not a door
	Decal     int16 // index into Decals, -1 if none
	DecalFace int8
	Link      int16 // portals: index into Links
	lm        *lightmap
	spec      [2]int16 // strongest lights (for highlights)
}

type ILight struct {
	Pos   Vec3
	Col   Col     // colour times intensity
	Range float64 // metres
	Size  float64 // radius of the emitter (soft shadows)
}

type Zone struct {
	Name     string
	Min, Max Vec3
}

// Item kinds (things you can use with E)
const (
	ItemSeat     = iota // pilot seat: take the controls
	ItemConsole         // ship systems console
	ItemDoor            // manual door / airlock
	ItemFleet           // station fleet terminal
	ItemService         // refuel and repair
	ItemInfo            // information kiosk
	ItemTram            // tram stop: travel along the pier
	ItemBed             // bunk: rest (skip time)
	ItemVend            // vending machine / bar
	ItemMap             // star map table
	ItemCrewSeat        // ordinary seat: sit down
)

type Item struct {
	Kind  int
	Pos   Vec3
	Rad   float64
	Label string
	Arg   int
	Yaw   float64 // seats: facing
}

type Door struct {
	Box     int
	Axis    int     // slide axis
	Dir     float64 // +1 / -1
	Open    float64 // 0 closed .. 1 open
	Want    bool
	Auto    bool // opens when someone is near
	Locked  bool
	Lock    string // why it is locked
	Name    string
	Closed  [2]Vec3
	Airlock bool
	Port    int // station: dock port index; ship: -1
}

type Decal struct {
	A    *image.Alpha
	Back bool // text runs the other way (seen from the far side)
}

// Xform maps points of one interior into another: p' = Q.Rotate(p) + T.
type Xform struct {
	Q Quat
	T Vec3
}

func (x Xform) Point(p Vec3) Vec3 { return x.Q.Rotate(p).Add(x.T) }
func (x Xform) Dir(d Vec3) Vec3   { return x.Q.Rotate(d) }
func (x Xform) Inv() Xform {
	qi := x.Q.Conj()
	return Xform{qi, qi.Rotate(x.T).Neg()}
}

// Link is an open connection through a portal box into another interior.
type Link struct {
	To *Interior
	X  Xform // this interior -> To
	On bool
}

type Seat struct {
	Eye Vec3
	Yaw float64
}

type Interior struct {
	Name     string
	Boxes    []IBox
	Lights   []ILight
	Zones    []Zone
	Items    []Item
	Doors    []*Door
	Decals   []Decal
	Links    []Link
	Amb      Col
	Pilot    Seat // where the pilot sits (ships)
	Spawn    Vec3
	SpawnYaw float64
	Airlock  Vec3 // ships: centre of the outer airlock door, floor + 1.1 m
	AirFloor float64
	Hangar   []HangarSlot // parked craft drawn as meshes
	ifx

	nodes  []bvhNode
	idx    []int32
	tnodes []bvhNode // tracing BVH over lb (long boxes cut into pieces)
	lb     []leafBox // its leaves' boxes, in leaf order
	baked  atomic.Bool
	baking atomic.Bool
	bakeMu sync.Mutex
	lo, hi Vec3
}

// HangarSlot is a small craft parked inside an interior (drawn as a mesh).
type HangarSlot struct {
	Pos  Vec3
	Yaw  float64
	Mesh *Mesh
}

type lightmap struct {
	nu, nv [6]int
	off    [6]int
	pix    []Col
}

// ---------------------------------------------------------------------------
// BVH

type bvhNode struct {
	lo, hi      Vec3
	left, count int32 // count > 0: leaf with idx[left:left+count]
	axis        int32 // split axis (inner nodes)
}

// leafBox is a box as the tracer needs it, stored in BVH leaf order so that
// a leaf's boxes sit together in memory.
type leafBox struct {
	lo, hi Vec3
	bi     int32 // index into Boxes
	door   bool
	part   bool // a piece of a longer box: hits are checked on the whole box
}

func boxCentre(b *IBox) Vec3 { return b.Min.Add(b.Max).Mul(0.5) }

func (in *Interior) Build() {
	n := len(in.Boxes)
	in.idx = make([]int32, n)
	for i := range in.idx {
		in.idx[i] = int32(i)
	}
	in.nodes = in.nodes[:0]
	if n == 0 {
		return
	}
	in.build(0, n)
	in.lo, in.hi = in.nodes[0].lo, in.nodes[0].hi
	in.buildTrace()
	// doors find their boxes again (builders may have rearranged the list)
	for i := range in.Boxes {
		if k := in.Boxes[i].Door; k >= 0 {
			in.Doors[k].Box = i
		}
	}
	for _, d := range in.Doors {
		b := &in.Boxes[d.Box]
		d.Closed = [2]Vec3{b.Min, b.Max}
	}
}

// maxPiece is the longest box side the tracing BVH keeps whole. Long walls,
// floors and ceilings (a 300 m concourse floor) would make the nodes holding
// them span whole halls, and every ray would have to visit them; cut into
// pieces, each node bounds just a few metres and rays skip what they don't
// pass near.
const maxPiece = 6.0

// buildTrace builds the BVH rays are traced against: every box, cut into
// pieces no longer than maxPiece. Doors stay whole (they slide).
func (in *Interior) buildTrace() {
	var lbs []leafBox
	for i := range in.Boxes {
		b := &in.Boxes[i]
		door := b.Door >= 0
		e := b.Max.Sub(b.Min)
		nx, ny, nz := 1, 1, 1
		if !door {
			nx = max(1, int(math.Ceil(e.X/maxPiece)))
			ny = max(1, int(math.Ceil(e.Y/maxPiece)))
			nz = max(1, int(math.Ceil(e.Z/maxPiece)))
		}
		part := nx*ny*nz > 1
		for ix := 0; ix < nx; ix++ {
			for iy := 0; iy < ny; iy++ {
				for iz := 0; iz < nz; iz++ {
					lo := V(b.Min.X+e.X*float64(ix)/float64(nx), b.Min.Y+e.Y*float64(iy)/float64(ny), b.Min.Z+e.Z*float64(iz)/float64(nz))
					hi := V(b.Min.X+e.X*float64(ix+1)/float64(nx), b.Min.Y+e.Y*float64(iy+1)/float64(ny), b.Min.Z+e.Z*float64(iz+1)/float64(nz))
					if ix == nx-1 {
						hi.X = b.Max.X
					}
					if iy == ny-1 {
						hi.Y = b.Max.Y
					}
					if iz == nz-1 {
						hi.Z = b.Max.Z
					}
					lbs = append(lbs, leafBox{lo: lo, hi: hi, bi: int32(i), door: door, part: part})
				}
			}
		}
	}
	lo := make([]Vec3, len(lbs))
	hi := make([]Vec3, len(lbs))
	for i := range lbs {
		lo[i], hi[i] = lbs[i].lo, lbs[i].hi
	}
	nodes, order := buildBVH(lo, hi)
	in.tnodes = nodes
	in.lb = make([]leafBox, len(order))
	for k, j := range order {
		in.lb[k] = lbs[j]
	}
}

// buildBVH builds a bounding volume hierarchy over boxes lo[i]..hi[i] with
// the binned surface area heuristic. Leaves hold order[left:left+count];
// an inner node's children are the next node and node left.
func buildBVH(lo, hi []Vec3) ([]bvhNode, []int32) {
	n := len(lo)
	order := make([]int32, n)
	for i := range order {
		order[i] = int32(i)
	}
	if n == 0 {
		return nil, order
	}
	cen := make([]Vec3, n)
	for i := range cen {
		cen[i] = lo[i].Add(hi[i]).Mul(0.5)
	}
	nodes := make([]bvhNode, 0, 2*n/4+1)
	var build func(s, e int) int32
	build = func(s, e int) int32 {
		ni := int32(len(nodes))
		nodes = append(nodes, bvhNode{})
		inf := math.Inf(1)
		blo, bhi := V(inf, inf, inf), V(-inf, -inf, -inf)
		clo, chi := blo, bhi
		for _, k := range order[s:e] {
			blo, bhi = vmin(blo, lo[k]), vmax(bhi, hi[k])
			clo, chi = vmin(clo, cen[k]), vmax(chi, cen[k])
		}
		nd := bvhNode{lo: blo, hi: bhi}
		if e-s <= 2 {
			nd.left, nd.count = int32(s), int32(e-s)
			nodes[ni] = nd
			return ni
		}
		const nb = 16
		area := func(lo, hi Vec3) float64 {
			e := hi.Sub(lo)
			return e.X*e.Y + e.Y*e.Z + e.Z*e.X
		}
		bestCost, ax, split := math.Inf(1), -1, 0
		for a := 0; a < 3; a++ {
			c0, c1 := axisOf(clo, a), axisOf(chi, a)
			if c1-c0 < 1e-9 {
				continue
			}
			var cnt [nb]int
			var bl, bh [nb]Vec3
			for k := range bl {
				bl[k], bh[k] = V(inf, inf, inf), V(-inf, -inf, -inf)
			}
			for _, k := range order[s:e] {
				j := min(nb-1, int((axisOf(cen[k], a)-c0)/(c1-c0)*nb))
				cnt[j]++
				bl[j], bh[j] = vmin(bl[j], lo[k]), vmax(bh[j], hi[k])
			}
			// sweep from the right, then from the left
			var rArea [nb]float64
			var rCnt [nb]int
			rl, rh, nr := V(inf, inf, inf), V(-inf, -inf, -inf), 0
			for j := nb - 1; j > 0; j-- {
				if cnt[j] > 0 {
					rl, rh = vmin(rl, bl[j]), vmax(rh, bh[j])
					nr += cnt[j]
				}
				rArea[j], rCnt[j] = area(rl, rh), nr
			}
			ll, lh, nl := V(inf, inf, inf), V(-inf, -inf, -inf), 0
			for sp := 1; sp < nb; sp++ {
				if cnt[sp-1] > 0 {
					ll, lh = vmin(ll, bl[sp-1]), vmax(lh, bh[sp-1])
					nl += cnt[sp-1]
				}
				if nl == 0 || rCnt[sp] == 0 {
					continue
				}
				cost := area(ll, lh)*float64(nl) + rArea[sp]*float64(rCnt[sp])
				if cost < bestCost {
					bestCost, ax, split = cost, a, sp
				}
			}
		}
		if ax < 0 {
			if e-s > 8 {
				// all centres coincide: split in the middle anyway
				m := (s + e) / 2
				build(s, m)
				r := build(m, e)
				nd.left, nd.count = r, 0
				nodes[ni] = nd
				return ni
			}
			nd.left, nd.count = int32(s), int32(e-s)
			nodes[ni] = nd
			return ni
		}
		c0, c1 := axisOf(clo, ax), axisOf(chi, ax)
		i, j := s, e-1
		for i <= j {
			k := min(nb-1, int((axisOf(cen[order[i]], ax)-c0)/(c1-c0)*nb))
			if k < split {
				i++
			} else {
				order[i], order[j] = order[j], order[i]
				j--
			}
		}
		if i == s || i == e {
			i = (s + e) / 2
		}
		build(s, i)
		r := build(i, e)
		nd.left, nd.count, nd.axis = r, 0, int32(ax)
		nodes[ni] = nd
		return ni
	}
	build(0, n)
	return nodes, order
}

func (in *Interior) build(s, e int) int32 {
	ni := int32(len(in.nodes))
	in.nodes = append(in.nodes, bvhNode{})
	lo := V(math.Inf(1), math.Inf(1), math.Inf(1))
	hi := lo.Neg()
	clo, chi := lo, hi
	for _, k := range in.idx[s:e] {
		b := &in.Boxes[k]
		lo = vmin(lo, b.Min)
		hi = vmax(hi, b.Max)
		c := boxCentre(b)
		clo, chi = vmin(clo, c), vmax(chi, c)
	}
	nd := bvhNode{lo: lo, hi: hi}
	if e-s <= 4 {
		nd.left, nd.count = int32(s), int32(e-s)
		in.nodes[ni] = nd
		return ni
	}
	// binned surface area heuristic
	const nb = 12
	area := func(lo, hi Vec3) float64 {
		e := hi.Sub(lo)
		return e.X*e.Y + e.Y*e.Z + e.Z*e.X
	}
	bestCost, ax, split := math.Inf(1), -1, 0
	for a := 0; a < 3; a++ {
		c0, c1 := axisOf(clo, a), axisOf(chi, a)
		if c1-c0 < 1e-9 {
			continue
		}
		var cnt [nb]int
		var blo, bhi [nb]Vec3
		for k := range blo {
			blo[k] = V(math.Inf(1), math.Inf(1), math.Inf(1))
			bhi[k] = blo[k].Neg()
		}
		for _, k := range in.idx[s:e] {
			bx := &in.Boxes[k]
			j := min(nb-1, int((axisOf(boxCentre(bx), a)-c0)/(c1-c0)*nb))
			cnt[j]++
			blo[j], bhi[j] = vmin(blo[j], bx.Min), vmax(bhi[j], bx.Max)
		}
		for sp := 1; sp < nb; sp++ {
			ll, lh := V(math.Inf(1), math.Inf(1), math.Inf(1)), V(math.Inf(-1), math.Inf(-1), math.Inf(-1))
			rl, rh := ll, lh
			nl, nr := 0, 0
			for j := 0; j < sp; j++ {
				if cnt[j] > 0 {
					ll, lh = vmin(ll, blo[j]), vmax(lh, bhi[j])
					nl += cnt[j]
				}
			}
			for j := sp; j < nb; j++ {
				if cnt[j] > 0 {
					rl, rh = vmin(rl, blo[j]), vmax(rh, bhi[j])
					nr += cnt[j]
				}
			}
			if nl == 0 || nr == 0 {
				continue
			}
			cost := area(ll, lh)*float64(nl) + area(rl, rh)*float64(nr)
			if cost < bestCost {
				bestCost, ax, split = cost, a, sp
			}
		}
	}
	if ax < 0 {
		nd.left, nd.count = int32(s), int32(e-s)
		in.nodes[ni] = nd
		return ni
	}
	c0, c1 := axisOf(clo, ax), axisOf(chi, ax)
	i, j := s, e-1
	for i <= j {
		k := min(nb-1, int((axisOf(boxCentre(&in.Boxes[in.idx[i]]), ax)-c0)/(c1-c0)*nb))
		if k < split {
			i++
		} else {
			in.idx[i], in.idx[j] = in.idx[j], in.idx[i]
			j--
		}
	}
	if i == s || i == e {
		i = (s + e) / 2
	}
	l := in.build(s, i)
	r := in.build(i, e)
	_ = l
	nd.left, nd.count, nd.axis = r, 0, int32(ax) // left child is ni+1, right child stored
	in.nodes[ni] = nd
	return ni
}

func axisOf(v Vec3, a int) float64 {
	switch a {
	case 0:
		return v.X
	case 1:
		return v.Y
	}
	return v.Z
}

func setAxis(v *Vec3, a int, x float64) {
	switch a {
	case 0:
		v.X = x
	case 1:
		v.Y = x
	default:
		v.Z = x
	}
}

func vmin(a, b Vec3) Vec3 { return Vec3{min(a.X, b.X), min(a.Y, b.Y), min(a.Z, b.Z)} }
func vmax(a, b Vec3) Vec3 { return Vec3{max(a.X, b.X), max(a.Y, b.Y), max(a.Z, b.Z)} }

// slab intersects a ray with an AABB; returns entry/exit distances.
func slab(lo, hi, o, inv Vec3) (float64, float64) {
	t1 := (lo.X - o.X) * inv.X
	t2 := (hi.X - o.X) * inv.X
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	tmin, tmax := t1, t2
	t1 = (lo.Y - o.Y) * inv.Y
	t2 = (hi.Y - o.Y) * inv.Y
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	if t1 > tmin {
		tmin = t1
	}
	if t2 < tmax {
		tmax = t2
	}
	t1 = (lo.Z - o.Z) * inv.Z
	t2 = (hi.Z - o.Z) * inv.Z
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	if t1 > tmin {
		tmin = t1
	}
	if t2 < tmax {
		tmax = t2
	}
	return tmin, tmax
}

func invDir(d Vec3) Vec3 {
	f := func(x float64) float64 {
		if math.Abs(x) < 1e-12 {
			return math.Copysign(1e12, x)
		}
		return 1 / x
	}
	return Vec3{f(d.X), f(d.Y), f(d.Z)}
}

// boxNow is the current extent of a box (doors slide open).
func (in *Interior) boxNow(i int) (Vec3, Vec3) {
	b := &in.Boxes[i]
	if b.Door < 0 {
		return b.Min, b.Max
	}
	d := in.Doors[b.Door]
	if d.Open <= 0 {
		return b.Min, b.Max
	}
	lo, hi := d.Closed[0], d.Closed[1]
	size := axisOf(hi, d.Axis) - axisOf(lo, d.Axis)
	sh := size * d.Open * 0.97
	if d.Dir > 0 {
		setAxis(&lo, d.Axis, axisOf(lo, d.Axis)+sh)
	} else {
		setAxis(&hi, d.Axis, axisOf(hi, d.Axis)-sh)
	}
	return lo, hi
}

type iHit struct {
	t    float64
	box  int32
	face int8 // axis*2 + (1 if +side)
}

// trace finds the nearest box hit along o + t d, t in (tmin, tmax).
// skip is a box to ignore (the one a continued ray starts on).
// The BVH is walked front to back: both children of a node are tested
// against the ray, and only the ones it enters before the nearest hit so far
// are visited, nearer one first.
func (in *Interior) trace(o, d Vec3, tmin, tmax float64, skip int32, shadow bool) (iHit, bool) {
	if len(in.tnodes) == 0 {
		return iHit{}, false
	}
	inv := invDir(d)
	best := iHit{t: tmax, box: -1}
	nodes := in.tnodes
	if t0, t1 := slab(nodes[0].lo, nodes[0].hi, o, inv); t0 > t1 || t1 < tmin || t0 > tmax {
		return best, false
	}
	var stack [64]int32
	var tent [64]float64
	sp := 0
	stack[0], tent[0] = 0, tmin
	sp++
	for sp > 0 {
		sp--
		if tent[sp] > best.t {
			continue
		}
		ni := stack[sp]
		nd := &nodes[ni]
		if nd.count == 0 {
			l, r := ni+1, nd.left
			nl, nr := &nodes[l], &nodes[r]
			a0, a1 := slab(nl.lo, nl.hi, o, inv)
			b0, b1 := slab(nr.lo, nr.hi, o, inv)
			hl := a0 <= a1 && a1 >= tmin && a0 <= best.t
			hr := b0 <= b1 && b1 >= tmin && b0 <= best.t
			switch {
			case hl && hr:
				// push the far child first so the near one is visited first
				if a0 <= b0 {
					stack[sp], tent[sp] = r, b0
					stack[sp+1], tent[sp+1] = l, a0
				} else {
					stack[sp], tent[sp] = l, a0
					stack[sp+1], tent[sp+1] = r, b0
				}
				sp += 2
			case hl:
				stack[sp], tent[sp] = l, a0
				sp++
			case hr:
				stack[sp], tent[sp] = r, b0
				sp++
			}
			continue
		}
		for k := nd.left; k < nd.left+nd.count; k++ {
			lb := &in.lb[k]
			bi := lb.bi
			if bi == skip {
				continue
			}
			lo, hi := lb.lo, lb.hi
			if shadow && in.Boxes[bi].Flags&(FNoShadow|FSeeThrough) != 0 {
				continue
			}
			if lb.door {
				if in.Doors[in.Boxes[bi].Door].Open > 0.98 {
					continue
				}
				lo, hi = in.boxNow(int(bi))
			}
			a0, a1 := slab(lo, hi, o, inv)
			if lb.part {
				// a piece of a longer box: if the ray passes through it,
				// test the whole box (the ray may start inside it)
				if a0 > a1 || a1 < tmin || a0 >= best.t {
					continue
				}
				b := &in.Boxes[bi]
				a0, a1 = slab(b.Min, b.Max, o, inv)
			}
			if a0 > a1 || a0 < tmin || a0 >= best.t {
				continue
			}
			best.t = a0
			best.box = bi
			if shadow {
				return best, true
			}
		}
	}
	if best.box < 0 {
		return best, false
	}
	// which face: the axis where the entry happened
	b := &in.Boxes[best.box]
	lo, hi := b.Min, b.Max
	if b.Door >= 0 {
		lo, hi = in.boxNow(int(best.box))
	}
	p := o.Add(d.Mul(best.t))
	bestD := math.Inf(1)
	for ax := 0; ax < 3; ax++ {
		pv := axisOf(p, ax)
		if dd := math.Abs(pv - axisOf(lo, ax)); dd < bestD && axisOf(d, ax) > 0 {
			bestD, best.face = dd, int8(ax*2)
		}
		if dd := math.Abs(pv - axisOf(hi, ax)); dd < bestD && axisOf(d, ax) < 0 {
			bestD, best.face = dd, int8(ax*2+1)
		}
	}
	return best, true
}

func faceNormal(f int8) Vec3 {
	s := -1.0
	if f&1 == 1 {
		s = 1
	}
	switch f / 2 {
	case 0:
		return V(s, 0, 0)
	case 1:
		return V(0, s, 0)
	}
	return V(0, 0, s)
}

// faceUV returns the in-plane coordinates of a point on a face.
func faceUV(f int8, p Vec3) (float64, float64) {
	switch f / 2 {
	case 0:
		return p.Y, p.Z
	case 1:
		return p.X, p.Z
	}
	return p.X, p.Y
}

func faceAxes(f int8) (int, int) {
	switch f / 2 {
	case 0:
		return 1, 2
	case 1:
		return 0, 2
	}
	return 0, 1
}

// occluded tests whether anything solid blocks the segment p -> q.
func (in *Interior) occluded(p, q Vec3) bool {
	d := q.Sub(p)
	l := d.Len()
	if l < 1e-6 {
		return false
	}
	_, hit := in.trace(p, d.Mul(1/l), 1e-4, l-0.02, -1, true)
	return hit
}

// overlaps lists solid boxes overlapping an AABB (for collision).
func (in *Interior) overlaps(lo, hi Vec3, f func(i int, blo, bhi Vec3)) {
	if len(in.nodes) == 0 {
		return
	}
	var stack [64]int32
	sp := 1
	for sp > 0 {
		sp--
		ni := stack[sp]
		nd := &in.nodes[ni]
		if nd.hi.X < lo.X || nd.lo.X > hi.X || nd.hi.Y < lo.Y || nd.lo.Y > hi.Y || nd.hi.Z < lo.Z || nd.lo.Z > hi.Z {
			continue
		}
		if nd.count == 0 {
			stack[sp] = nd.left
			stack[sp+1] = ni + 1
			sp += 2
			continue
		}
		for _, bi := range in.idx[nd.left : nd.left+nd.count] {
			b := &in.Boxes[bi]
			if b.Flags&FNoCollide != 0 {
				continue
			}
			blo, bhi := b.Min, b.Max
			if b.Door >= 0 {
				if in.Doors[b.Door].Open > 0.8 {
					continue
				}
				blo, bhi = in.boxNow(int(bi))
			}
			if bhi.X <= lo.X || blo.X >= hi.X || bhi.Y <= lo.Y || blo.Y >= hi.Y || bhi.Z <= lo.Z || blo.Z >= hi.Z {
				continue
			}
			f(int(bi), blo, bhi)
		}
	}
}

func (in *Interior) ZoneAt(p Vec3) string {
	best := ""
	bv := math.Inf(1)
	for _, z := range in.Zones {
		if p.X >= z.Min.X && p.X <= z.Max.X && p.Y >= z.Min.Y && p.Y <= z.Max.Y && p.Z >= z.Min.Z && p.Z <= z.Max.Z {
			v := (z.Max.X - z.Min.X) * (z.Max.Y - z.Min.Y) * (z.Max.Z - z.Min.Z)
			if v < bv {
				bv, best = v, z.Name
			}
		}
	}
	return best
}

// ---------------------------------------------------------------------------
// Lightmap baking

const lmTexel = 0.25 // metres

func (in *Interior) lightAt(p, n Vec3, shadows bool, seed uint32) (Col, [2]int16, [2]float64) {
	return in.lightAtList(p, n, shadows, seed, nil)
}

// lightAtList sums the light at p from the lights in list (all lights if nil).
func (in *Interior) lightAtList(p, n Vec3, shadows bool, seed uint32, list []int32) (Col, [2]int16, [2]float64) {
	type cand struct {
		li  int
		e   float64
		lum float64
	}
	var buf [64]cand
	cs := buf[:0]
	cnt := len(in.Lights)
	if list != nil {
		cnt = len(list)
	}
	for k := 0; k < cnt; k++ {
		li := k
		if list != nil {
			li = int(list[k])
		}
		l := &in.Lights[li]
		v := l.Pos.Sub(p)
		d2 := v.Len2()
		if d2 > l.Range*l.Range {
			continue
		}
		ndl := n.Dot(v) / math.Sqrt(d2)
		if ndl <= 0 {
			continue
		}
		w := 1 - d2/(l.Range*l.Range)
		e := ndl * w * w / (d2 + 0.35)
		lum := e * l.Col.Lum()
		if lum < 2e-3 {
			continue
		}
		cs = append(cs, cand{li, e, lum})
	}
	// shadow-test the strongest few; the rest get their average visibility
	const maxShadow = 6
	if len(cs) > maxShadow {
		for i := 0; i < maxShadow; i++ {
			m := i
			for j := i + 1; j < len(cs); j++ {
				if cs[j].lum > cs[m].lum {
					m = j
				}
			}
			cs[i], cs[m] = cs[m], cs[i]
		}
	}
	var sum Col
	top := [2]int16{-1, -1}
	topV := [2]float64{}
	visSum, visN := 0.0, 0
	for i, c := range cs {
		l := &in.Lights[c.li]
		vis := 1.0
		if shadows {
			if i < maxShadow {
				hits := 0
				ns := 1
				if c.lum > 0.05 {
					ns = 2
				}
				for k := 0; k < ns; k++ {
					j := hashDir(seed + uint32(c.li*7+k*131))
					if in.occluded(p, l.Pos.Add(j.Mul(l.Size))) {
						hits++
					}
				}
				vis = 1 - float64(hits)/float64(ns)
				visSum += vis
				visN++
			} else if visN > 0 {
				vis = visSum / float64(visN)
			}
		}
		col := l.Col.Mul(c.e * vis)
		sum = sum.Add(col)
		lum := col.Lum()
		if lum > topV[0] {
			top[1], topV[1] = top[0], topV[0]
			top[0], topV[0] = int16(c.li), lum
		} else if lum > topV[1] {
			top[1], topV[1] = int16(c.li), lum
		}
	}
	return sum, top, topV
}

func hash32(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return x
}

func hashF(x uint32) float64 { return float64(hash32(x)&0xffffff) / float64(0x1000000) }

func hashDir(s uint32) Vec3 {
	z := hashF(s)*2 - 1
	a := hashF(s+0x9e3779b9) * 2 * math.Pi
	r := math.Sqrt(1 - z*z)
	return V(r*math.Cos(a), r*math.Sin(a), z)
}

// ambientOcclusion casts short rays over the hemisphere around n.
func (in *Interior) ambientOcclusion(p, n Vec3, seed uint32) float64 {
	const nr = 6
	const maxD = 1.6
	t := V(1, 0, 0)
	if math.Abs(n.X) > 0.5 {
		t = V(0, 1, 0)
	}
	b1 := n.Cross(t).Norm()
	b2 := n.Cross(b1)
	open := 0.0
	for k := 0; k < nr; k++ {
		u1 := (float64(k) + hashF(seed+uint32(k)*977)) / nr
		u2 := hashF(seed + uint32(k)*7919 + 13)
		r := math.Sqrt(u1)
		a := 2 * math.Pi * u2
		d := b1.Mul(r * math.Cos(a)).Add(b2.Mul(r * math.Sin(a))).Add(n.Mul(math.Sqrt(1 - u1)))
		h, hit := in.trace(p, d, 1e-4, maxD, -1, true)
		if !hit {
			open++
		} else {
			open += min(h.t/maxD, 1) * 0.7
		}
	}
	return open / nr
}

// Bake computes the lightmaps. It is safe to call from a goroutine; until it
// finishes, interiors render with direct light only.
func (in *Interior) Bake() {
	if in.baked.Load() || !in.baking.CompareAndSwap(false, true) {
		return
	}
	in.bakeMu.Lock()
	defer in.bakeMu.Unlock()
	n := len(in.Boxes)
	var next atomic.Int64
	var wg sync.WaitGroup
	workers := max(1, numWorkers()-1)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				in.bakeBox(i)
			}
		}()
	}
	wg.Wait()
	in.baked.Store(true)
}

func (in *Interior) bakeBox(i int) {
	b := &in.Boxes[i]
	if b.Flags&FSeeThrough != 0 || b.Mat == MatLight || b.Mat == MatSign || b.Mat == MatReactor {
		return
	}
	lm := &lightmap{}
	size := b.Max.Sub(b.Min)
	tot := 0
	for f := int8(0); f < 6; f++ {
		ua, va := faceAxes(f)
		su, sv := axisOf(size, ua), axisOf(size, va)
		lm.nu[f] = clampI(int(math.Ceil(su/lmTexel)), 1, 40)
		lm.nv[f] = clampI(int(math.Ceil(sv/lmTexel)), 1, 40)
		lm.off[f] = tot
		tot += lm.nu[f] * lm.nv[f]
	}
	lm.pix = make([]Col, tot)
	// lights that can reach this box
	var list []int32
	for li := range in.Lights {
		l := &in.Lights[li]
		q := vmax(b.Min, vmin(b.Max, l.Pos))
		if q.Sub(l.Pos).Len2() < l.Range*l.Range {
			list = append(list, int32(li))
		}
	}
	specAcc := make([]float64, len(in.Lights))
	for f := int8(0); f < 6; f++ {
		n := faceNormal(f)
		ax := int(f / 2)
		ua, va := faceAxes(f)
		plane := axisOf(b.Min, ax)
		if f&1 == 1 {
			plane = axisOf(b.Max, ax)
		}
		nu, nv := lm.nu[f], lm.nv[f]
		for v := 0; v < nv; v++ {
			for u := 0; u < nu; u++ {
				var p Vec3
				setAxis(&p, ax, plane+axisOf(n, ax)*0.01)
				fu := (float64(u) + 0.5) / float64(nu)
				fv := (float64(v) + 0.5) / float64(nv)
				setAxis(&p, ua, axisOf(b.Min, ua)+fu*axisOf(size, ua))
				setAxis(&p, va, axisOf(b.Min, va)+fv*axisOf(size, va))
				seed := uint32(i*7919+int(f)*104729+u*31+v*1009) * 2654435761
				direct, top, topV := in.lightAtList(p, n, true, seed, list)
				for k := 0; k < 2; k++ {
					if top[k] >= 0 {
						specAcc[top[k]] += topV[k]
					}
				}
				ao := in.ambientOcclusion(p, n, seed^0x5bd1e995)
				// ambient (standing in for bounce light) is occluded in corners;
				// direct light keeps a little contact darkening too
				lm.pix[lm.off[f]+v*nu+u] = direct.Mul(0.8 + 0.2*ao).Add(in.Amb.Mul(ao * ao))
			}
		}
	}
	// strongest lights for specular highlights
	b.spec = [2]int16{-1, -1}
	best := [2]float64{}
	for li, v := range specAcc {
		if v > best[0] {
			b.spec[1], best[1] = b.spec[0], best[0]
			b.spec[0], best[0] = int16(li), v
		} else if v > best[1] {
			b.spec[1], best[1] = int16(li), v
		}
	}
	b.lm = lm
}

// lmSample reads a lightmap bilinearly.
func (b *IBox) lmSample(f int8, lo, hi Vec3, p Vec3) (Col, bool) {
	lm := b.lm
	if lm == nil {
		return Col{}, false
	}
	ua, va := faceAxes(f)
	su := axisOf(hi, ua) - axisOf(lo, ua)
	sv := axisOf(hi, va) - axisOf(lo, va)
	nu, nv := lm.nu[f], lm.nv[f]
	fu := (axisOf(p, ua)-axisOf(lo, ua))/max(su, 1e-6)*float64(nu) - 0.5
	fv := (axisOf(p, va)-axisOf(lo, va))/max(sv, 1e-6)*float64(nv) - 0.5
	fu = clamp(fu, 0, float64(nu-1))
	fv = clamp(fv, 0, float64(nv-1))
	u0, v0 := int(fu), int(fv)
	u1, v1 := min(u0+1, nu-1), min(v0+1, nv-1)
	du, dv := fu-float64(u0), fv-float64(v0)
	o := lm.off[f]
	c00 := lm.pix[o+v0*nu+u0]
	c10 := lm.pix[o+v0*nu+u1]
	c01 := lm.pix[o+v1*nu+u0]
	c11 := lm.pix[o+v1*nu+u1]
	return c00.Lerp(c10, du).Lerp(c01.Lerp(c11, du), dv), true
}

// numWorkers is how many goroutines the parallel passes use.
var numWorkers = sync.OnceValue(func() int { return max(1, min(16, runtimeNumCPU())) })

func runtimeNumCPU() int { return runtime.NumCPU() }

var dbgNodes, dbgLeaf int
