//go:build (darwin && cgo && !nowindow) || (windows && !nowindow) || (linux && window)

package main

// Kage shaders for the GPU renderer (see gpu.go). Intermediate pictures are
// HDR, stored as RGBE in 8-bit images: colour = rgb · 2^(255·a - 128).

// gpuCommonKage is shared by every pass.
const gpuCommonKage = `
func rgbe(c vec4) vec3 {
	if c.a == 0 {
		return vec3(0)
	}
	return c.rgb * exp2(floor(c.a*255+0.5)-128)
}

func enc(c vec3) vec4 {
	m := max(c.r, max(c.g, c.b))
	if !(m > 1e-12) {
		return vec4(0)
	}
	e := clamp(floor(log2(m))+1, -100, 100)
	return vec4(clamp(c*exp2(-e), 0, 1), (e+128)/255)
}

// ss is smoothstep, also for reversed edges (undefined in GLSL)
func ss(a float, b float, x float) float {
	t := clamp((x-a)/(b-a), 0, 1)
	return t * t * (3 - 2*t)
}

// big stands for infinity (a literal this large does not survive the
// shader compiler)
func big() float {
	return exp2(99.66)
}

func luma(c vec3) float {
	return dot(c, vec3(0.2126, 0.7152, 0.0722))
}
`

// gpuNoiseKage: gradient noise (hash based; the patterns differ from the
// CPU's, the character does not).
const gpuNoiseKage = `
// ---------------------------------------------------------------- noise

func hash3(p vec3) vec3 {
	p3 := fract(p * vec3(0.1031, 0.1030, 0.0973))
	p3 += dot(p3, p3.yxz+33.33)
	return fract((p3.xxy+p3.yxx)*p3.zyx)*2 - 1
}

func noise(p vec3) float {
	i := floor(p)
	f := p - i
	u := f * f * f * (f*(f*6-15) + 10)
	a := dot(hash3(i), f)
	b := dot(hash3(i+vec3(1, 0, 0)), f-vec3(1, 0, 0))
	c := dot(hash3(i+vec3(0, 1, 0)), f-vec3(0, 1, 0))
	d := dot(hash3(i+vec3(1, 1, 0)), f-vec3(1, 1, 0))
	e := dot(hash3(i+vec3(0, 0, 1)), f-vec3(0, 0, 1))
	g := dot(hash3(i+vec3(1, 0, 1)), f-vec3(1, 0, 1))
	h := dot(hash3(i+vec3(0, 1, 1)), f-vec3(0, 1, 1))
	k := dot(hash3(i+vec3(1, 1, 1)), f-vec3(1, 1, 1))
	return 1.4 * mix(mix(mix(a, b, u.x), mix(c, d, u.x), u.y), mix(mix(e, g, u.x), mix(h, k, u.x), u.y), u.z)
}

func fbm(p vec3, oct float, lac float, gain float) float {
	sum := 0.0
	amp := 1.0
	norm := 0.0
	n := ceil(oct)
	for i := 0; i < 10; i++ {
		fi := float(i)
		if fi >= n {
			break
		}
		w := 1.0
		if fi == n-1 {
			w = oct - fi
			if w <= 0 {
				w = 1
			}
		}
		sum += noise(p) * amp * w
		norm += amp * w
		amp *= gain
		p = p*lac + vec3(17.3, -9.1, 3.7)
	}
	return sum / max(norm, 1e-6)
}

func octFor(fp float, base float, mx float) float {
	if fp <= 0 {
		return mx
	}
	return clamp(log2(1/(fp*base))+1, 1, mx)
}


// cloud field octaves: the first cloudBaked come from the baked map
func cloudOct(p vec3, i int) vec3 {
	k := pow(2.05, float(i))
	o := vec3(17.3, -9.1, 3.7) * ((k - 1) / 1.05)
	return p*k + o
}
`

// gpuSceneKage draws Earth into the CPU's picture, by depth. Images: 0 CPU
// colour, 1 CPU depth, 2 data atlas, 3 terrain heights.
const gpuSceneKage = `//kage:unit pixels
package main

var CpuSize vec2
var CamR vec3
var CamU vec3
var CamF vec3
var CamC vec2
var CamS vec3
var CamPix float

var EOn float
var EK float
var ERad vec3
var EO vec3
var EC vec4
var ELS vec3
var EL vec3
var ESun vec3
var ESunAng float
var EBetaR vec3
var EAtmo vec4
var EMie vec3
var EAtmoSun float
var EODMax vec2
var ECloud vec4
var ECloudT vec3
var ECamAlt float
var EOcc [4]vec4
var ENOcc float
var EExpo float
var ENear float

var TOn float
var TA vec3
var TE vec3
var TN vec3
var TU vec3
var TR0 float
var THmax float
var TLv [13]vec4
` + gpuCommonKage + gpuNoiseKage + `
// ---------------------------------------------------------------- CPU layer

func cpuCol(i vec2) vec3 {
	q := clamp(i, vec2(0), CpuSize-1) + 0.5
	return rgbe(imageSrc0UnsafeAt(imageSrc0Origin() + q))
}

// cpuDep is the CPU depth (km along the view axis); big() for nothing.
func cpuDep(i vec2) float {
	q := clamp(i, vec2(0), CpuSize-1) + 0.5
	e := imageSrc1UnsafeAt(imageSrc1Origin() + q)
	v := floor(e.r*255+0.5)*65536 + floor(e.g*255+0.5)*256 + floor(e.b*255+0.5)
	far := step(16777214.5, v)
	return exp2(min(v/16777215*80-40, 40))*(1-far) + big()*far
}

// ---------------------------------------------------------------- geometry

// sph intersects the ray with a sphere given c = |o|² - r²: (t0, t1, hit).
func sph(od float, dd float, c float) vec3 {
	disc := od*od - dd*c
	if disc < 0 {
		return vec3(0)
	}
	sq := sqrt(disc)
	q := -(od - sq)
	if od > 0 {
		q = -(od + sq)
	}
	t0 := q / dd
	t1 := t0
	if q != 0 {
		t1 = c / q
	}
	return vec3(min(t0, t1), max(t0, t1), 1)
}

// ---------------------------------------------------------------- atlas

func atl(p vec2) vec4 {
	return imageSrc2UnsafeAt(imageSrc2Origin() + p)
}

// earthTex returns the surface colour (linear) and land, city density and
// elevation (sqrt-encoded) at texture coordinates (u, v).
func earthTex(u float, v float) (vec3, vec3) {
	x := u*2048 - 0.5
	y := clamp(v*1024-0.5, 0, 1023)
	ix := floor(x)
	iy := floor(y)
	fx := x - ix
	fy := y - iy
	x0 := mod(ix, 2048) + 0.5
	x1 := mod(ix+1, 2048) + 0.5
	y0 := iy + 0.5
	y1 := min(iy+1, 1023) + 0.5
	a := atl(vec2(x0, y0))
	b := atl(vec2(x1, y0))
	c := atl(vec2(x0, y1))
	d := atl(vec2(x1, y1))
	col := mix(mix(a.rgb, b.rgb, fx), mix(c.rgb, d.rgb, fx), fy)
	a = atl(vec2(x0+2048, y0))
	b = atl(vec2(x1+2048, y0))
	c = atl(vec2(x0+2048, y1))
	d = atl(vec2(x1+2048, y1))
	dat := mix(mix(a.rgb, b.rgb, fx), mix(c.rgb, d.rgb, fx), fy)
	return col * col, dat
}

// demH is the elevation model's height (m) at a latitude and longitude (degrees).
func demH(lat float, lon float) float {
	x := (lon+180)/360*2048 - 0.5
	y := clamp((90-lat)/180*1024-0.5, 0, 1023)
	ix := floor(x)
	iy := floor(y)
	fx := x - ix
	fy := y - iy
	x0 := mod(ix, 2048) + 2048.5
	x1 := mod(ix+1, 2048) + 2048.5
	y0 := iy + 0.5
	y1 := min(iy+1, 1023) + 0.5
	a := atl(vec2(x0, y0)).b
	b := atl(vec2(x1, y0)).b
	c := atl(vec2(x0, y1)).b
	d := atl(vec2(x1, y1)).b
	return 9000 * mix(mix(a*a, b*b, fx), mix(c*c, d*d, fx), fy)
}

func od16(p vec2) float {
	c := atl(p)
	s := (floor(c.r*255+0.5)*256 + floor(c.g*255+0.5)) / 65535
	return s * s
}

// odAt is the optical depth (Rayleigh, Mie) toward the sun from height h
// (km) with the sun at cosine mu from the zenith; z < 0.5 means in shadow.
func odAt(h float, mu float) vec3 {
	u := sqrt(clamp(h/(ERad.y-ERad.x), 0, 1)) * 63
	m := clamp((mu+1)/2, 0, 1) * 255
	i := min(floor(u), 62)
	j := min(floor(m), 254)
	fu := u - i
	fm := m - j
	y0 := 1024.5 + i
	x0 := j + 0.5
	r := mix(mix(od16(vec2(x0, y0)), od16(vec2(x0+1, y0)), fm), mix(od16(vec2(x0, y0+1)), od16(vec2(x0+1, y0+1)), fm), fu)
	mm := mix(mix(od16(vec2(x0+256, y0)), od16(vec2(x0+257, y0)), fm), mix(od16(vec2(x0+256, y0+1)), od16(vec2(x0+257, y0+1)), fm), fu)
	l := mix(mix(atl(vec2(x0, y0)).b, atl(vec2(x0+1, y0)).b, fm), mix(atl(vec2(x0, y0+1)).b, atl(vec2(x0+1, y0+1)).b, fm), fu)
	return vec3(r*EODMax.x, mm*EODMax.y, l)
}

// sunlight reaching point p (scaled space) through the atmosphere
func directAt(p vec3) vec3 {
	pl := length(p)
	o := odAt(pl-ERad.x, dot(p, ELS)/pl)
	if o.z < 0.5 {
		return vec3(0)
	}
	return ESun * exp(-(EBetaR*o.x + EAtmo.y*1.1*o.y))
}

// ---------------------------------------------------------------- atmosphere

func scatter(o vec3, d vec3, t0 float, t1 float) (vec3, vec3) {
	dl := length(d)
	n := 10.0
	if (t1-t0)*dl < 30 {
		n = 5
	}
	ds := (t1 - t0) / n
	sumR := vec3(0)
	sumM := vec3(0)
	odR := 0.0
	odM := 0.0
	kv := mix(1, 0.3, ss(160, 8, ECamAlt))
	for i := 0; i < 10; i++ {
		fi := float(i)
		if fi >= n {
			break
		}
		p := o + d*(t0+(fi+0.5)*ds)
		pl := length(p)
		h := max(pl-ERad.x, 0)
		hr := exp(-h/EAtmo.x) * ds * dl
		hm := exp(-h/EAtmo.z) * ds * dl
		odR += hr
		odM += hm
		l := odAt(h, dot(p, ELS)/pl)
		if l.z < 0.5 {
			continue
		}
		at := exp(-(EBetaR*(odR*kv+l.x) + EAtmo.y*1.1*(odM*kv+l.y)))
		sumR += at * hr
		sumM += at * hm
	}
	mu := dot(normalize(d), ELS)
	pr := 3 / (16 * 3.14159265) * (1 + mu*mu)
	g := EAtmo.w
	pm := 3 / (8 * 3.14159265) * ((1 - g*g) * (1 + mu*mu)) / ((2 + g*g) * pow(1+g*g-2*g*mu, 1.5))
	ins := (sumR*EBetaR*pr + sumM*EMie*(EAtmo.y*pm)) * ESun * EAtmoSun
	tr := exp(-(EBetaR*odR + EAtmo.y*1.1*odM))
	return ins, tr
}

// eclipse is the fraction of the sun visible from the ground under nL.
func eclipse(nL vec3) float {
	vis := 1.0
	pw := nL * ERad.x
	for i := 0; i < 4; i++ {
		if float(i) >= ENOcc {
			break
		}
		o := EOcc[i]
		q := o.xyz - pw
		proj := dot(q, EL)
		if proj <= 0 {
			continue
		}
		perp := length(q - EL*proj)
		ao := o.w / proj
		as := ESunAng
		s := perp / proj
		if s >= ao+as {
			continue
		}
		f := 0.0
		if s <= abs(ao-as) {
			f = 1
			if ao < as {
				f = ao * ao / (as * as)
			}
		} else {
			f = min(1, ao*ao/(as*as)) * (ao + as - s) / (ao + as - abs(ao-as))
		}
		vis *= 1 - f
	}
	return vis
}

// ---------------------------------------------------------------- clouds

// cloudBase is the baked large-scale cloud field at q (cloud frame).
func cloudBase(q vec3) float {
	lat := asin(clamp(q.z, -1, 1)) * 57.29578
	lon := atan2(q.y, q.x) * 57.29578
	x := (lon+180)/360*2048 - 0.5
	y := clamp((90-lat)/180*1024-0.5, 0, 1023)
	ix := floor(x)
	iy := floor(y)
	fx := x - ix
	fy := y - iy
	x0 := mod(ix, 2048) + 0.5
	x1 := mod(ix+1, 2048) + 0.5
	y0 := iy + 1088.5
	y1 := min(iy+1, 1023) + 1088.5
	return mix(mix(c16(vec2(x0, y0)), c16(vec2(x1, y0)), fx), mix(c16(vec2(x0, y1)), c16(vec2(x1, y1)), fx), fy)
}

func c16(p vec2) float {
	c := atl(p)
	return (floor(c.r*255+0.5)*256+floor(c.g*255+0.5))/65535*5 - 2.5
}

func cloudDens(p vec3, fp float) float {
	lat := asin(clamp(p.z, -1, 1)) * 57.29578
	q := vec3(p.x*ECloud.y-p.y*ECloud.z, p.x*ECloud.z+p.y*ECloud.y, p.z)
	// octaves 0-3 are baked; finer ones only where a pixel resolves them
	oct := octFor(fp, 4, 9)
	sum := cloudBase(q)
	norm := 1 + 0.55 + 0.3025 + 0.166375
	amp := 0.0915
	p0 := q*4 + vec3(0, 0, ECloudT.y)
	for i := 4; i < 9; i++ {
		fi := float(i)
		if fi >= ceil(oct) {
			break
		}
		w := 1.0
		if fi == ceil(oct)-1 {
			w = oct - fi
		}
		sum += noise(cloudOct(p0, i)) * amp * w
		norm += amp * w
		amp *= 0.55
	}
	n := sum / norm
	al := abs(lat)
	cov := 0.02 + 0.12*exp(-al*al/60) - 0.14*exp(-(al-24)*(al-24)/80) + 0.1*exp(-(al-55)*(al-55)/250)
	d := ss(0.06, 0.34, n+cov)
	if fp < 2e-3 {
		k := ss(2e-3, 2e-4, fp)
		// faded out where a pixel would only see their noise
		cu := noise(q*900+vec3(0, 0, ECloudT.z))*0.6*ss(0.5, 0.2, fp*900) + noise(q*2600)*0.3*ss(0.5, 0.2, fp*2600)
		d = clamp(d+k*(cu-0.12)*1.5*(1-d*0.35), 0, 1)
	}
	return d
}

func cloudShade(pc vec3, t float, below bool) (vec3, float) {
	nL := normalize(vec3(pc.x, pc.y, pc.z*EK))
	dens := cloudDens(nL, t*CamS.z/ERad.x)
	if dens < 0.01 {
		return vec3(0), 0
	}
	ndl := dot(nL, EL)
	lit := ss(-0.12, 0.25, ndl)
	direct := directAt(pc)
	amb := ESun * (0.025 * ss(-0.2, 0.2, ndl))
	c := vec3(0.95, 0.95, 0.97) * (direct*(lit*eclipse(nL)*(0.6+0.4*dens)) + amb)
	if below {
		c *= 1 - 0.7*dens
	}
	return c, ss(0.08, 0.9, dens) * 0.96
}

// ---------------------------------------------------------------- terrain

// lvl picks the finest terrain level near footprint fp (m) holding (x, y),
// or -1.
func lvl(x float, y float, fp float) int {
	l0 := 0.0
	if fp >= 8 {
		l0 = floor(log2(fp / 4))
	}
	for i := 0; i < 13; i++ {
		if float(i) < l0 {
			continue
		}
		l := TLv[i]
		if l.z == 0 {
			continue
		}
		fx := (x - l.x) * l.z
		fy := (y - l.y) * l.z
		if fx >= 1 && fy >= 1 && fx < 255 && fy < 255 {
			return i
		}
	}
	return -1
}

func tTex(L int, i float, j float) float {
	tile := vec2(float(L-(L/4)*4), float(L/4)) * 257
	c := imageSrc3UnsafeAt(imageSrc3Origin() + tile + vec2(i, j) + 0.5)
	return (floor(c.r*255+0.5)*256 + floor(c.g*255+0.5)) * (10000.0 / 65535.0)
}

func tAt(L int, x float, y float) float {
	l := TLv[L]
	fx := (x - l.x) * l.z
	fy := (y - l.y) * l.z
	ix := floor(fx)
	iy := floor(fy)
	tx := fx - ix
	ty := fy - iy
	a := tTex(L, ix, iy)
	b := tTex(L, ix+1, iy)
	c := tTex(L, ix, iy+1)
	d := tTex(L, ix+1, iy+1)
	return mix(mix(a, b, tx), mix(c, d, tx), ty)
}

// gnomonic (x, y) back to latitude and longitude (degrees)
func tLatLon(x float, y float) vec2 {
	n := normalize(TU*TR0 + TE*x + TN*y)
	return vec2(asin(clamp(n.z, -1, 1)), atan2(n.y, n.x)) * 57.29578
}

func tHeight(x float, y float, fp float) float {
	L := lvl(x, y, fp)
	if L >= 0 {
		return tAt(L, x, y)
	}
	ll := tLatLon(x, y)
	return demH(ll.x, ll.y)
}

// tGrad returns the height and its gradient at (x, y).
func tGrad(x float, y float, fp float) vec3 {
	L := lvl(x, y, fp)
	if L < 0 {
		e := max(fp, 500)
		return vec3(tHeight(x, y, fp), (tHeight(x+e, y, fp)-tHeight(x-e, y, fp))/(2*e), (tHeight(x, y+e, fp)-tHeight(x, y-e, fp))/(2*e))
	}
	l := TLv[L]
	fx := (x - l.x) * l.z
	fy := (y - l.y) * l.z
	ix := floor(fx)
	iy := floor(fy)
	tx := fx - ix
	ty := fy - iy
	h00 := tTex(L, ix, iy)
	h10 := tTex(L, ix+1, iy)
	h01 := tTex(L, ix, iy+1)
	h11 := tTex(L, ix+1, iy+1)
	hm0 := tTex(L, ix-1, iy)
	hm1 := tTex(L, ix-1, iy+1)
	h20 := tTex(L, ix+2, iy)
	h21 := tTex(L, ix+2, iy+1)
	h0m := tTex(L, ix, iy-1)
	h1m := tTex(L, ix+1, iy-1)
	h02 := tTex(L, ix, iy+2)
	h12 := tTex(L, ix+1, iy+2)
	k := 0.5 * l.z
	gx := mix(mix(h10-hm0, h20-h00, tx), mix(h11-hm1, h21-h01, tx), ty) * k
	gy := mix(mix(h01-h0m, h11-h1m, tx), mix(h02-h00, h12-h10, tx), ty) * k
	h := mix(mix(h00, h10, tx), mix(h01, h11, tx), ty)
	return vec3(h, gx, gy)
}

func tNormal(n vec3, gx float, gy float) vec4 {
	u := dot(n, TU)
	ex := dot(n, TE)
	nx := dot(n, TN)
	iu2 := 1 / (u * u)
	dxv := (TE*u - TU*ex) * iu2
	dyv := (TN*u - TU*nx) * iu2
	dxv -= n * dot(dxv, n)
	dyv -= n * dot(dyv, n)
	gv := dxv*gx + dyv*gy
	return vec4(normalize(n-gv), length(gv))
}

// tExit is how far (km) the ray goes from t before leaving level L.
func tExit(L int, t float, x float, y float, u float, ra vec3, rb vec3) float {
	l := TLv[L]
	s := 1 / l.z
	k := TR0 / (u * u)
	dx := k * (rb.x*u - (ra.x+rb.x*t)*rb.z)
	dy := k * (rb.y*u - (ra.y+rb.y*t)*rb.z)
	te := big()
	if dx > 1e-9 {
		te = (l.x + 255*s - x) / dx
	} else if dx < -1e-9 {
		te = (l.x + s - x) / dx
	}
	if dy > 1e-9 {
		te = min(te, (l.y+255*s-y)/dy)
	} else if dy < -1e-9 {
		te = min(te, (l.y+s-y)/dy)
	}
	return max(te*0.98, 0)
}

// tMarch finds where a ray meets the terrain between t0 and t1 (km), or -1.
// c0 = |o|² - R², od = o·d, dd = d·d; ra, rb give the gnomonic numerators.
func tMarch(c0 float, od float, dd float, ra vec3, rb vec3, t0 float, t1 float) float {
	R := ERad.x
	hm := (THmax + 30) / 1000
	sh := sph(od, dd, c0-hm*(2*R+hm))
	if sh.z == 0 {
		return -1
	}
	t0 = max(t0, sh.x)
	t1 = min(t1, sh.y)
	if t1 <= t0 {
		return -1
	}
	t := max(t0, 1e-6)
	prev := t
	for i := 0; i < 240; i++ {
		fp := t * 1000 * CamS.z
		q := c0 + t*(2*od+dd*t)
		pl := sqrt(R*R + q)
		alt := q / (pl + R) * 1000
		u := ra.z + rb.z*t
		if u <= 0 {
			return -1
		}
		iu := TR0 / u
		x := (ra.x + rb.x*t) * iu
		y := (ra.y + rb.y*t) * iu
		L := lvl(x, y, fp)
		h := 0.0
		rad := (od + dd*t) / pl
		if L >= 0 {
			lm := TLv[L].w + 10
			if alt > lm {
				step := tExit(L, t, x, y, u, ra, rb)
				if rad < 0 {
					step = min(step, (alt-lm)/1000/-rad)
				}
				prev = t
				t += max(step, max(fp*0.6, 0.4)/1000)
				if t >= t1 {
					return -1
				}
				continue
			}
			h = tAt(L, x, y)
		} else {
			ll := tLatLon(x, y)
			h = demH(ll.x, ll.y)
		}
		gap := alt - h
		if gap <= 0 {
			if i == 0 {
				return t
			}
			lo := prev
			hi := t
			for k := 0; k < 7; k++ {
				m := (lo + hi) / 2
				q2 := c0 + m*(2*od+dd*m)
				a2 := q2 / (sqrt(R*R+q2) + R) * 1000
				u2 := ra.z + rb.z*m
				h2 := tHeight((ra.x+rb.x*m)*TR0/u2, (ra.y+rb.y*m)*TR0/u2, m*1000*CamS.z)
				if a2 > h2 {
					lo = m
				} else {
					hi = m
				}
			}
			return hi
		}
		dt := gap / (max(-rad, 0) + 0.9/(1+t/30))
		dt = max(dt, max(fp*0.6, 0.4))
		prev = t
		t += dt / 1000
		if t >= t1 {
			return -1
		}
	}
	return -1
}

// tShadow is the sunlight (0..1) reaching a ground point, with soft edges.
func tShadow(c0 float, od float, ra vec3, rb vec3, fp float) float {
	R := ERad.x
	hmax := THmax + 30
	res := 1.0
	s := max(fp*1.5, 1.5) / 1000
	for i := 0; i < 40; i++ {
		q := c0 + s*(2*od+s)
		pl := sqrt(R*R + q)
		alt := q / (pl + R) * 1000
		u := ra.z + rb.z*s
		if u <= 0 || alt > hmax {
			return res
		}
		x := (ra.x + rb.x*s) * TR0 / u
		y := (ra.y + rb.y*s) * TR0 / u
		L := lvl(x, y, max(fp, s*1000*0.02))
		if L < 0 {
			return res
		}
		if alt > TLv[L].w+10 && od+s >= 0 {
			s += tExit(L, s, x, y, u, ra, rb) + 0.001
			continue
		}
		gap := alt - tAt(L, x, y)
		if gap < 0 {
			return 0
		}
		res = min(res, 9*gap/(s*1000))
		if res < 0.02 {
			return 0
		}
		s += max(gap*0.6, s*1000*0.05+1) / 1000
		if s > 120 {
			return res
		}
	}
	return res
}

func snowLine(lat float) float {
	a := abs(lat)
	if a < 22 {
		return 5800 - (22-a)*40
	}
	x := min((a-22)*2.2, 89)
	c := cos(lat * 0.0174533)
	return max(5800*pow(cos(x*0.0174533), 1.2), 4200*c*c)
}

func terrainMaterial(base vec3, h float, slope float, lat float, n float) vec3 {
	if h < 30 {
		return base
	}
	sl := snowLine(lat) + 260*n
	tree := sl - 1000
	c := base
	if h > tree-300 {
		al := ss(tree-300, tree+200, h)
		meadow := mix(vec3(0.11, 0.115, 0.065), vec3(0.15, 0.13, 0.1), ss(tree, sl, h))
		c = mix(c, meadow, al*0.85)
	}
	if h < tree+100 && slope > 0.15 {
		f := ss(0.15, 0.4, slope) * ss(tree+100, tree-250, h) * ss(-0.3, 0.2, n)
		c = mix(c, vec3(0.045, 0.07, 0.035), f*0.6)
	}
	rs := ss(0.7, 1.15, slope+0.35*ss(tree, sl, h)+0.12*n)
	rock := vec3(0.24, 0.225, 0.205) * (0.85 + 0.3*n)
	c = mix(c, rock, rs*ss(150, 600, h+slope*600))
	sn := ss(sl-150, sl+250, h) * ss(1.0, 0.55, slope+0.2*n-0.15*ss(sl, sl+1500, h))
	return mix(c, vec3(0.82, 0.84, 0.88), sn)
}

// demNormal: the terrain normal from the coarse elevation model (far views).
func demNormal(n vec3, lat float, lon float, fpm float, ex float) vec4 {
	h := demH(lat, lon)
	if h <= 0.5 {
		return vec4(n, 0)
	}
	e := max(fpm, 12000)
	da := e / 6371000 * 57.29578
	cl := max(cos(lat*0.0174533), 0.05)
	ge := (demH(lat, lon+da/cl) - demH(lat, lon-da/cl)) / (2 * e) * ex
	gn := (demH(lat+da, lon) - demH(lat-da, lon)) / (2 * e) * ex
	lo := lon * 0.0174533
	la := lat * 0.0174533
	east := vec3(-sin(lo), cos(lo), 0)
	north := vec3(-sin(la)*cos(lo), -sin(la)*sin(lo), cos(la))
	gv := east*ge + north*gn
	return vec4(normalize(n-gv), length(gv))
}

// ---------------------------------------------------------------- surface

// landCover paints fields, meadows and woods over the coarse texture when
// close to the ground (lp: local metres). The fields fade to their average
// colour where a pixel covers several of them.
func landCover(base vec3, lp vec3, fpm float, land float, urban float, h float, slope float) vec3 {
	w := ss(2500, 700, fpm) * ss(0.15, 0.6, land) * (1 - urban)
	if w <= 0 {
		return base
	}
	wp := lp.xy + vec2(noise(vec3(lp.xy/900, 1.7)), noise(vec3(lp.xy/900, 8.3)))*240
	cell := floor(wp / vec2(270, 190))
	r := hash3(vec3(cell, 3.1))*0.5 + 0.5
	field := mix(vec3(0.1, 0.13, 0.045), vec3(0.21, 0.18, 0.09), r.x*r.x)
	field = mix(field, vec3(0.14, 0.105, 0.07), step(0.82, r.y))
	field *= 0.82 + 0.36*r.z
	field = mix(field, vec3(0.13, 0.135, 0.065), ss(60, 220, fpm))
	fm := fbm(vec3(lp.xy/2400, 5.5), octFor(fpm, 1.0/2400, 4), 2, 0.5) + 0.3*ss(0.12, 0.45, slope) + 0.15*ss(250, 900, h)
	forest := ss(0.1, 0.2, fm)
	c := mix(field, vec3(0.045, 0.085, 0.03)*(0.85+0.3*r.z), forest)
	c = mix(c, base, 0.3)
	return mix(base, c, w)
}

func shadeSurface(dS vec3, d vec3, od float, dd float, t float, rb vec3) vec3 {
	R := ERad.x
	pS := EO + dS*t
	nL := normalize(vec3(pS.x, pS.y, pS.z*EK))
	fp := t * CamS.z / R
	fpk := fp * R
	fpm := fpk * 1000
	ndlG := dot(nL, EL)
	lat := asin(clamp(nL.z, -1, 1)) * 57.29578
	lon := atan2(nL.y, nL.x) * 57.29578
	col, dat := earthTex((lon+180)/360, (90-lat)/180)
	land := dat.x
	q := nL * R
	if fpk < 25 && land > 0.01 {
		k := ss(25, 8, fpk) * land
		n1 := fbm(q*0.04, octFor(fpk, 0.04, 8), 2.1, 0.5)
		veg := ss(-0.35, 0.35, fbm(q*0.12+vec3(11, 2, 5), octFor(fpk, 0.12, 4), 2, 0.5))
		c2 := mix(col*vec3(0.75, 1.15, 0.65), col*vec3(1.3, 1.05, 0.8), veg) * (1 + 0.5*n1)
		col = mix(col, c2, k)
	}
	night := ss(0.08, -0.12, ndlG)
	dens := dat.y
	lights := pow(dens, 1.4) * 0.9
	urbanK := dens
	if dens > 0.005 && fpk < 40 {
		fk := ss(40, 15, fpk)
		nl := fbm(q*0.035, octFor(fpk, 0.035, 7), 2.1, 0.55)
		th := 0.28 - 0.75*dens
		mask := ss(th, th+0.08, nl)
		if night > 0 {
			hot := fbm(q*0.25+vec3(3, 9, 2), octFor(fpk, 0.25, 3), 2, 0.5)
			near := mask * (0.12 + 0.35*dens) * (0.35 + 1.6*ss(-0.2, 0.55, hot+0.4*(nl-th)))
			if fpk < 6 {
				r1 := 1 - abs(noise(q*0.06))
				r2 := 1 - abs(noise(q*0.17+vec3(4, 0, 0)))
				road := max(ss(0.965, 0.995, r1), 0.7*ss(0.97, 0.995, r2))
				near += road * ss(6, 2, fpk) * ss(0.2, 0.6, 1/max(fpk*8, 1e-3)) * (0.4 + 0.6*dens) * ss(th-0.3, th, nl)
			}
			lights = mix(lights, near, fk)
			// close to the ground only streets and windows glow, not whole
			// districts (as on the CPU, by its pixel size)
			lights *= 1 - 0.88*ss(2500, 700, fpm*CamPix/CamS.z)*ss(0.15, 0.6, land)
		}
		urbanK = mix(dens, mask*(0.4+0.6*dens), fk)
	}
	water := 1 - land
	col = mix(col, mix(col*0.55, vec3(0.002, 0.012, 0.035), 0.35), water)
	// built-up land: dark from orbit, the light greys of roofs and streets
	// close up
	city := mix(vec3(0.09, 0.085, 0.08), vec3(0.2, 0.185, 0.17), ss(4000, 800, fpm))
	col = mix(col, city, clamp(urbanK*mix(0.6, 1, ss(4000, 800, fpm)), 0, 1)*land)

	// relief
	n := nL
	tSh := 1.0
	skyOcc := 1.0
	ex := mix(1, 2.2, ss(40, 900, ECamAlt))
	h := 0.0
	nT := vec4(nL, 0)
	lp := vec3(0)
	gotT := false
	if TOn > 0.5 && dot(nL, TU) > 0.2 {
		u := TA.z + rb.z*t
		x := (TA.x + rb.x*t) * TR0 / u
		y := (TA.y + rb.y*t) * TR0 / u
		g := tGrad(x, y, fpm)
		h = g.x
		nT = tNormal(nL, g.y*ex, g.z*ex)
		lp = vec3(x, y, 0)
		gotT = true
		col = landCover(col, lp, fpm, land, clamp(urbanK*1.5, 0, 1), h, nT.w)
	} else {
		nT = demNormal(nL, lat, lon, fpm, ex)
		h = demH(lat, lon)
	}
	if h > 0.5 {
		slope := nT.w
		skyOcc = 0.55 + 0.45*dot(nT.xyz, nL)
		pm := lp
		if !gotT {
			pm = nL * 6371000
		}
		mn := 0.0
		if fpm < 900 {
			mn = fbm(pm/90, octFor(fpm, 1.0/90, 4), 2.1, 0.5) * ss(900, 400, fpm)
		}
		rocky := 0.35 + 0.65*ss(0.4, 1, slope)
		nn := nT.xyz
		a1 := 0.3 * ss(22, 5, fpm) * rocky
		if a1 > 0.001 {
			p1 := pm / 14
			b := vec3(noise(p1), noise(p1+vec3(31.7, 0, 0)), noise(p1+vec3(0, 47.3, 0))) * a1
			a2 := 0.2 * ss(5, 1.2, fpm) * rocky
			if a2 > 0.001 {
				p2 := pm / 3.5
				b += vec3(noise(p2), noise(p2+vec3(31.7, 0, 0)), noise(p2+vec3(0, 47.3, 0))) * a2
			}
			b -= nn * dot(b, nn)
			nn = normalize(nn + b)
		}
		n = nn
		col = terrainMaterial(col, h, slope, lat, mn)
		if TOn > 1.5 && fpm < 3000 && dot(n, EL) > 0 && ndlG > -0.05 {
			TEk := TE * vec3(1, 1, EK)
			TNk := TN * vec3(1, 1, EK)
			TUk := TU * vec3(1, 1, EK)
			ra := TA + rb*t
			rl := vec3(dot(ELS, TEk), dot(ELS, TNk), dot(ELS, TUk))
			c0 := EC.x + t*(2*od+dd*t)
			tSh = tShadow(c0, dot(EO, ELS)+t*dot(dS, ELS), ra, rl, fpm)
		}
	}

	// lighting
	ndl := dot(n, EL)
	lit := max(0, ndl) * ss(-0.08, 0.06, ndlG)
	direct := directAt(pS)
	shadow := eclipse(nL) * tSh
	if ECloud.x > 0 && lit > 0 && fp < 0.05 {
		shadow *= 1 - 0.55*cloudDens(nL, max(fp*6, 1e-3))
	}
	alb := col
	c := alb * direct * (lit * shadow)
	sky := ESun * vec3(0.8, 0.9, 1.1) * (0.12 * ss(-0.25, 0.3, ndlG) * max(shadow, 0.5) * skyOcc)
	if skyOcc < 1 {
		sky += ESun * vec3(0.6, 0.8, 1.2) * (0.1 * ss(-0.2, 0.3, ndlG) * skyOcc)
	}
	c += alb*sky + alb*(0.0015*EExpo)
	c += alb * vec3(0.5, 0.6, 1) * (0.012 * ss(0.1, -0.2, ndlG))
	if water > 0.01 {
		hv := normalize(EL - d)
		nh := max(0, dot(n, hv))
		fres := 0.02 + 0.98*pow(1-max(0, -dot(d, n)), 5)
		s := water * (pow(nh, 400)*2.5 + pow(nh, 40)*0.08) * (0.3 + fres)
		c += direct * (s * shadow * ss(0, 0.1, ndlG))
	}
	c += vec3(1.0, 0.68, 0.34) * (lights * night * 0.35 * sqrt(clamp(EExpo, 0.5, 4)))
	// clouds over the surface
	if ECloud.x > 0 {
		sc := sph(od, dd, EC.z)
		if sc.z > 0 && sc.x > 0 && sc.x < t {
			cc, a := cloudShade(EO+dS*sc.x, sc.x, false)
			c = mix(c, cc, a)
		}
	}
	return c
}

// ---------------------------------------------------------------- compose

func earth(d vec3, cs0 vec3, cs1 vec3, cs2 vec3, cs3 vec3, ts vec4, w vec4) vec3 {
	dS := vec3(d.x, d.y, d.z*EK)
	dd := dot(dS, dS)
	od := dot(EO, dS)
	tS := big()
	s := sph(od, dd, EC.x)
	if s.z > 0 && s.x > 0 {
		tS = s.x
	}
	tMax := max(max(ts.x, ts.y), max(ts.z, ts.w))
	rb := vec3(0)
	if TOn > 0.5 {
		rb = vec3(dot(dS, TE*vec3(1, 1, EK)), dot(dS, TN*vec3(1, 1, EK)), dot(dS, TU*vec3(1, 1, EK)))
	}
	if TOn > 1.5 {
		tt := tMarch(EC.x, od, dd, TA, rb, ENear*0.97, min(tS, tMax*1.01+0.01))
		if tt >= 0 {
			tS = tt
		}
	}
	hitS := tS < (big()*0.1)
	// what each CPU sample is: hidden behind the ground, beyond the air, in
	// front of it, or inside it
	tA0 := 0.0
	tA1 := -1.0
	sa := sph(od, dd, EC.y)
	if sa.z > 0 && sa.y > 0 {
		tA0 = max(sa.x, 0)
		tA1 = sa.y
	}
	tEnd := tA1
	if hitS {
		tEnd = min(tEnd, tS)
	}
	// the CPU's nearby ground and city are never behind the GPU's ground
	hide := max(tS*1.0005+0.002, ENear)
	cs := mat4(vec4(cs0, 0), vec4(cs1, 0), vec4(cs2, 0), vec4(cs3, 0))
	wFar := 0.0
	wHid := 0.0
	wNear := 0.0
	tNear := 0.0
	cNear := vec3(0)
	cFar := vec3(0)
	cFront := vec3(0)
	for k := 0; k < 4; k++ {
		t := ts[k]
		c := cs[k].xyz
		if hitS && t > hide {
			wHid += w[k]
		} else if t <= tA0 || tA1 < 0 {
			cFront += c * w[k]
		} else if t >= tEnd {
			wFar += w[k]
			cFar += c * w[k]
		} else {
			wNear += w[k]
			tNear += t * w[k]
			cNear += c * w[k]
		}
	}
	res := cFront
	haze := mix(0.1, 0.55, ss(10, 400, ECamAlt))
	if wHid+wFar > 0 {
		surf := vec3(0)
		if hitS && wHid > 0 {
			surf = shadeSurface(dS, d, od, dd, tS, rb)
		}
		// clouds seen from below or against the limb
		cc := vec3(0)
		ca := 0.0
		if ECloud.x > 0 && !hitS && wFar > 0 {
			sc := sph(od, dd, EC.z)
			if sc.z > 0 {
				tc := sc.x
				if tc < 0 {
					tc = sc.y
				}
				if tc > 0 {
					cc, ca = cloudShade(EO+dS*tc, tc, ECamAlt < ERad.z-ERad.x)
				}
			}
		}
		inF := vec3(0)
		trF := vec3(1)
		if tEnd > tA0 {
			inF, trF = scatter(EO, dS, tA0, tEnd)
		}
		if hitS {
			inF *= haze
		}
		far := mix(cFar, cc*wFar, ca)
		if !hitS && ca <= 0.5 {
			far *= clamp(1-luma(inF)*6, 0, 1)
		}
		res += (surf*wHid+far)*trF + inF*(wHid+wFar)
	}
	if wNear > 0 {
		ins, tr := scatter(EO, dS, tA0, tNear/wNear)
		res += cNear*tr + ins*(haze*wNear)
	}
	return res
}

func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := dst.xy - imageDstOrigin()
	pc := gp * CpuSize / imageDstSize()
	sx := (pc.x - CamC.x) / CamS.x
	sy := (CamC.y - pc.y) * CamS.y / CamS.x
	d := normalize(CamF + CamR*sx + CamU*sy)
	b := pc - 0.5
	i0 := floor(b)
	f := b - i0
	c0 := cpuCol(i0)
	c1 := cpuCol(i0 + vec2(1, 0))
	c2 := cpuCol(i0 + vec2(0, 1))
	c3 := cpuCol(i0 + vec2(1, 1))
	d0 := cpuDep(i0)
	d1 := cpuDep(i0 + vec2(1, 0))
	d2 := cpuDep(i0 + vec2(0, 1))
	d3 := cpuDep(i0 + vec2(1, 1))
	w := vec4((1-f.x)*(1-f.y), f.x*(1-f.y), (1-f.x)*f.y, f.x*f.y)
	if EOn == 0 {
		return enc(c0*w.x + c1*w.y + c2*w.z + c3*w.w)
	}
	izf := 1 / max(dot(d, CamF), 1e-6)
	return enc(earth(d, c0, c1, c2, c3, vec4(d0, d1, d2, d3)*izf, w))
}
`

// gpuCloudKage bakes the large-scale cloud field (octaves 0-3, warped) into
// a 2048×1024 map over latitude and longitude of the cloud frame, as a
// 16-bit sum in R and G.
const gpuCloudKage = `//kage:unit pixels
package main

var ECloudT vec3
var Seed float
` + gpuNoiseKage + `
func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := dst.xy - imageDstOrigin()
	lon := (gp.x/2048*360 - 180) * 0.0174533
	lat := (90 - gp.y/1024*180) * 0.0174533
	q := vec3(cos(lat)*cos(lon), cos(lat)*sin(lon), sin(lat))
	wq := q*2.5 + vec3(Seed, 0, ECloudT.x)
	warp := vec3(fbm(wq, 2, 2, 0.5), fbm(wq+vec3(5.2, 1.3, 2.8), 2, 2, 0.5), fbm(wq+vec3(1.7, 9.2, 4.1), 2, 2, 0.5))
	p0 := q*4 + warp*0.55 + vec3(0, 0, ECloudT.y)
	sum := 0.0
	amp := 1.0
	for i := 0; i < 4; i++ {
		sum += noise(cloudOct(p0, i)) * amp
		amp *= 0.55
	}
	v := floor(clamp((sum+2.5)/5, 0, 1) * 65535)
	hi := floor(v / 256)
	return vec4(hi/255, (v-hi*256)/255, 0, 1)
}
`

// gpuComposeKage adds the interior overlay (cockpit, station), sun glare and
// re-entry glow. Images: 0 scene, 1 overlay colour, 2 overlay see-through.
const gpuComposeKage = `//kage:unit pixels
package main

var CpuSize vec2
var CamR vec3
var CamU vec3
var CamF vec3
var CamC vec2
var CamS vec3
var OvOn float
var GlN float
var GlDir [4]vec4
var GlCol [4]vec4
var Glow vec3
` + gpuCommonKage + `
func ovAt(i vec2) (vec3, vec3) {
	q := clamp(i, vec2(0), CpuSize-1) + 0.5
	return rgbe(imageSrc1UnsafeAt(imageSrc1Origin() + q)), imageSrc2UnsafeAt(imageSrc2Origin() + q).rgb
}

func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := dst.xy - imageDstOrigin()
	c := rgbe(imageSrc0UnsafeAt(imageSrc0Origin() + gp))
	pc := gp * CpuSize / imageDstSize()
	if OvOn > 0 {
		b := pc - 0.5
		i0 := floor(b)
		f := b - i0
		a0, t0 := ovAt(i0)
		a1, t1 := ovAt(i0 + vec2(1, 0))
		a2, t2 := ovAt(i0 + vec2(0, 1))
		a3, t3 := ovAt(i0 + vec2(1, 1))
		o := mix(mix(a0, a1, f.x), mix(a2, a3, f.x), f.y)
		t := mix(mix(t0, t1, f.x), mix(t2, t3, f.x), f.y)
		c = o + c*t
	}
	if GlN > 0 {
		sx := (pc.x - CamC.x) / CamS.x
		sy := (CamC.y - pc.y) * CamS.y / CamS.x
		d := normalize(CamF + CamR*sx + CamU*sy)
		for i := 0; i < 4; i++ {
			if float(i) >= GlN {
				break
			}
			g := GlDir[i]
			cosA := dot(d, g.xyz)
			if cosA < 0.3 {
				continue
			}
			a := acos(clamp(cosA, -1, 1))
			k := pow(max(g.w, 0.0005)/max(a, g.w), 1.6)*1.5 + 0.02*exp(-a*6)
			c += GlCol[i].rgb * k
		}
	}
	e := (pc - CamC) / CamC
	r2 := dot(e, e)
	c += Glow * (0.05 + 0.6*r2*r2)
	return enc(c)
}
`

// gpuBrightKage keeps the bright part of the picture at a quarter of its
// size (the source of bloom and streaks). Image 0: the composed scene.
const gpuBrightKage = `//kage:unit pixels
package main

var Thr float
` + gpuCommonKage + `
func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := floor(dst.xy - imageDstOrigin())
	ss := imageSrc0Size()
	s := vec3(0)
	for j := 0; j < 4; j++ {
		for i := 0; i < 4; i++ {
			q := min(gp*4+vec2(float(i), float(j)), ss-1) + 0.5
			c := rgbe(imageSrc0UnsafeAt(imageSrc0Origin() + q))
			l := luma(c)
			if l > Thr {
				s += c * ((l - Thr) / l)
			}
		}
	}
	return enc(s / 16)
}
`

// gpuBlurKage is one direction of a gaussian blur. Image 0: the source.
const gpuBlurKage = `//kage:unit pixels
package main

var Dir vec2
var Sigma float
var Taps float
var Step float
` + gpuCommonKage + `
func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := dst.xy - imageDstOrigin()
	ss := imageSrc0Size()
	o := imageSrc0Origin()
	s := rgbe(imageSrc0UnsafeAt(o + gp))
	ws := 1.0
	k := -0.5 / (Sigma * Sigma)
	for i := 1; i < 33; i++ {
		fi := float(i)
		if fi > Taps {
			break
		}
		x := fi * Step
		w := exp(x * x * k)
		a := clamp(gp+Dir*x, vec2(0.5), ss-0.5)
		b := clamp(gp-Dir*x, vec2(0.5), ss-0.5)
		s += (rgbe(imageSrc0UnsafeAt(o+a)) + rgbe(imageSrc0UnsafeAt(o+b))) * w
		ws += 2 * w
	}
	return enc(s / ws)
}
`

// gpuFinalKage grades and tone maps. Images: 0 scene, 1 bloom, 2 streaks.
const gpuFinalKage = `//kage:unit pixels
package main

var On float
var Letter float
var Grain float
var Seed float
var Fade float
` + gpuCommonKage + `
func sc(p vec2) vec3 {
	ss := imageSrc0Size()
	return rgbe(imageSrc0UnsafeAt(imageSrc0Origin() + clamp(p, vec2(0.5), ss-0.5)))
}

func scBil(p vec2) vec3 {
	b := p - 0.5
	i := floor(b)
	f := b - i
	c := i + 0.5
	return mix(mix(sc(c), sc(c+vec2(1, 0)), f.x), mix(sc(c+vec2(0, 1)), sc(c+vec2(1, 1)), f.x), f.y)
}

func q1(p vec2) vec3 {
	ss := imageSrc1Size()
	return rgbe(imageSrc1UnsafeAt(imageSrc1Origin() + clamp(p, vec2(0.5), ss-0.5)))
}

func q2(p vec2) vec3 {
	ss := imageSrc2Size()
	return rgbe(imageSrc2UnsafeAt(imageSrc2Origin() + clamp(p, vec2(0.5), ss-0.5)))
}

func bil1(p vec2) vec3 {
	b := p - 0.5
	i := floor(b)
	f := b - i
	c := i + 0.5
	return mix(mix(q1(c), q1(c+vec2(1, 0)), f.x), mix(q1(c+vec2(0, 1)), q1(c+vec2(1, 1)), f.x), f.y)
}

func bil2(p vec2) vec3 {
	b := p - 0.5
	i := floor(b)
	f := b - i
	c := i + 0.5
	return mix(mix(q2(c), q2(c+vec2(1, 0)), f.x), mix(q2(c+vec2(0, 1)), q2(c+vec2(1, 1)), f.x), f.y)
}

func aces(x vec3) vec3 {
	x = max(x, 0)
	return clamp((x*(2.51*x+0.03))/(x*(2.43*x+0.59)+0.14), 0, 1)
}

func scurve(x vec3) vec3 {
	x = clamp(x, 0, 1)
	return x*0.75 + x*x*(3-2*x)*0.25
}

func srgb(v vec3) vec3 {
	v = clamp(v, 0, 1)
	lo := v * 12.92
	hi := 1.055*pow(v, vec3(1/2.4)) - 0.055
	return mix(lo, hi, step(vec3(0.0031308), v))
}

func Fragment(dst vec4, src vec2, color vec4) vec4 {
	gp := dst.xy - imageDstOrigin()
	sz := imageDstSize()
	if Letter > 0 {
		bh := floor((sz.y - floor(sz.x/2.39)) / 2)
		if gp.y < bh || gp.y > sz.y-bh {
			return vec4(0, 0, 0, 1)
		}
	}
	c := sc(gp)
	qp := gp / 4
	bl := bil1(qp)
	if On == 0 {
		return vec4(srgb(aces(c+bl*0.9))*(1-Fade), 1)
	}
	cc := sz / 2
	dv := (gp - cc) / length(cc)
	r2 := dot(dv, dv)
	if r2 > 0.05 {
		o := sz.x * 0.0011 * r2
		c.r = scBil(gp + dv*o).r
		c.b = scBil(gp - dv*o).b
	}
	c += bl * 0.9
	st := bil2(qp)
	c += vec3(st.r*0.12, st.g*0.17, st.b*0.28+luma(st)*0.06)
	v := max(1-0.22*r2-0.12*r2*r2, 0)
	c = aces(c * (1.08 * v))
	l := luma(c)
	sh := l * (1 - l) * (1 - l) * 0.22
	hi := l * l * l * 0.05
	c += vec3(-sh*0.6+hi, sh*0.15+hi*0.45, sh*0.75-hi*0.7)
	l = luma(c)
	c = scurve(l + (c-l)*1.12)
	n := fract(sin(dot(gp+vec2(Seed, Seed*0.37), vec2(12.9898, 78.233)))*43758.5453) - 0.5
	c += n * Grain * sqrt(clamp(l, 0, 1)) * (1 - 0.7*l)
	return vec4(srgb(c)*(1-Fade), 1)
}
`
