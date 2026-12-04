package main

import "math"

// SurfSample is the material at a surface point.
type SurfSample struct {
	Albedo Col
	Spec   float64 // specular (water) strength
	Lights float64 // artificial night lights (only visible on the night side)
	Emit   Col     // self emission (lava, hot spots)
}

type spot struct{ lat, lon, r float64 }

// angular distance between lat/lon points in degrees (cheap, via dot product)
func angDist(p Vec3, lat, lon float64) float64 {
	q := latLonVec(lat, lon)
	return math.Acos(clamp(p.Dot(q), -1, 1)) / deg
}

// spotSet is a list of round spots with a soft edge, prepared once: each
// centre as a unit vector and the cosine of the outer radius, so spotMask
// needs no trigonometry for the spots that are far from p.
type spotSet struct {
	soft  float64
	spots []spot
	v     []Vec3
	cosO  []float64
}

func newSpots(soft float64, s []spot) *spotSet {
	ss := &spotSet{soft: soft, spots: s}
	for _, sp := range s {
		outer := sp.r * (1 + soft)
		ss.v = append(ss.v, latLonVec(sp.lat, sp.lon))
		// a slightly larger angle, so rounding never rejects a point inside
		ss.cosO = append(ss.cosO, math.Cos(min(outer+0.01, 180)*deg))
	}
	return ss
}

func spotMask(p Vec3, ss *spotSet) float64 {
	m := 0.0
	soft := ss.soft
	for i, sp := range ss.spots {
		dot := p.Dot(ss.v[i])
		if dot < ss.cosO[i] {
			continue
		}
		outer := sp.r * (1 + soft)
		d := math.Acos(clamp(dot, -1, 1)) / deg
		if d < outer {
			m = max(m, 1-smoothstep(sp.r*(1-soft), outer, d))
		}
	}
	return m
}

var moonRays = newSpots(0.5, []spot{{-43.3, -11.2, 1.2}, {9.6, -20.1, 1.3}, {8.1, -38, 0.8}})
var marsBasins = newSpots(0.6, []spot{{-42.4, 70.5, 12}, {-49.7, -43, 7}, {20, 5, 10}})
var neptuneSpot = newSpots(0.6, []spot{{-20, 40, 9}})
var plutoHeart = newSpots(0.3, []spot{{25, 175, 15}, {8, 200, 17}})

var lunarMaria = newSpots(0.3, []spot{
	{32.8, -15.6, 17}, {28, 17.5, 9}, {8.5, 31.4, 10}, {17, 59.1, 6.5}, {-7.8, 51.3, 8},
	{-15.2, 35.5, 5}, {-21.3, -16.6, 9}, {18.4, -57.4, 18}, {0, -45, 14}, {-5, -35, 9},
	{56, -20, 5}, {56, 0, 5}, {57, 20, 4.5}, {55, -40, 4}, {-24.4, -38.6, 6}, {13.3, 3.6, 4},
	{-10, -23, 5}, {7.5, -30.9, 7}, {1.3, 87.5, 5}, {13.3, 86.1, 4}, {-19.4, -92.8, 4},
	{30, -45, 10}, {38, -30, 8}, {-12, 12, 3},
})

var marsDark = newSpots(0.6, []spot{
	{8.4, 69.5, 9}, {46.7, -21, 10}, {-25, -40, 14}, {-5, 0, 7}, {-20, 105, 12},
	{-20, 145, 13}, {-30, -155, 12}, {-28, -100, 8}, {20, 100, 7}, {-15, 20, 8}, {-35, 45, 7},
})

func latLonOf(p Vec3) (float64, float64) {
	return math.Asin(clamp(p.Z, -1, 1)) / deg, math.Atan2(p.Y, p.X) / deg
}

// octaves from footprint: number of octaves until features are smaller than a pixel
func octFor(fp, baseFreq float64, max float64) float64 {
	if fp <= 0 {
		return max
	}
	o := math.Log2(1/(fp*baseFreq)) + 1
	return clamp(o, 1, max)
}

func surfaceSample(b *Body, p Vec3, fp float64, t float64, sunDot float64) SurfSample {
	var s SurfSample
	lat, lon := latLonOf(p)
	seedOff := Vec3{float64(b.Seed) * 13.7, float64(b.Seed) * 7.1, float64(b.Seed) * 3.3}
	switch b.Surf {
	case SEarth:
		u, v := latLonUV(lat, lon)
		col := earthTex.Sample(u, v)
		land := earthLand.Sample(u, v)
		lights := earthLights.Sample(u, v)
		fpk := fp * b.Radius
		if fpk < 25 && land > 0.01 {
			// the texture is ~20 km per pixel: add terrain tone and vegetation/soil variation
			q := p.Mul(b.Radius)
			k := smoothstep(25, 8, fpk) * land
			n1 := FBM(q.Mul(0.04), octFor(fpk, 0.04, 8), 2.1, 0.5)
			veg := smoothstep(-0.35, 0.35, FBM(q.Mul(0.12).Add(V(11, 2, 5)), octFor(fpk, 0.12, 4), 2, 0.5))
			g := col.MulC(RGB(0.75, 1.15, 0.65))
			br := col.MulC(RGB(1.3, 1.05, 0.8))
			c2 := g.Lerp(br, veg).Mul(1 + 0.5*n1)
			col = col.Lerp(c2, k)
		}
		// lights: the texture holds an urbanisation density; seen from afar a pixel
		// glows with the average, up close it breaks into towns, districts and streets
		dens := clamp(lights/1.4, 0, 1)
		lights = math.Pow(dens, 1.4) * 0.9
		urbanK := dens
		if dens > 0.005 && fpk < 40 {
			q := p.Mul(b.Radius)
			fk := smoothstep(40, 15, fpk)
			// towns, districts and parks emerge as the footprint shrinks
			nl := FBM(q.Mul(0.035), octFor(fpk, 0.035, 7), 2.1, 0.55)
			th := 0.28 - 0.75*dens
			mask := smoothstep(th, th+0.08, nl)
			// brightness: bright centres and arterial roads, dim residential sprawl
			hot := FBM(q.Mul(0.25).Add(V(3, 9, 2)), octFor(fpk, 0.25, 3), 2, 0.5)
			near := mask * (0.12 + 0.35*dens) * (0.35 + 1.6*smoothstep(-0.2, 0.55, hot+0.4*(nl-th)))
			if fpk < 6 {
				r1 := 1 - math.Abs(Noise3(q.X*0.06, q.Y*0.06, q.Z*0.06))
				r2 := 1 - math.Abs(Noise3(q.X*0.17+4, q.Y*0.17, q.Z*0.17))
				road := max(smoothstep(0.965, 0.995, r1), 0.7*smoothstep(0.97, 0.995, r2))
				near += road * smoothstep(6, 2, fpk) * (0.4 + 0.6*dens) * smoothstep(th-0.3, th, nl)
			}
			if fpk < 2 {
				sp := Noise3(q.X*3, q.Y*3, q.Z*3)
				near *= 1 + smoothstep(2, 0.5, fpk)*0.8*sp
			}
			lights = lights*(1-fk) + near*fk
			urbanK = mix(dens, mask*(0.4+0.6*dens), fk)
		}
		water := 1 - land
		deep := RGB(0.002, 0.012, 0.035)
		col = col.Lerp(col.Mul(0.55).Lerp(deep, 0.35), water)
		urban := clamp(urbanK*0.6, 0, 0.6) * land
		col = col.Lerp(RGB(0.09, 0.085, 0.08), urban)
		s.Albedo = col
		s.Spec = water
		s.Lights = lights
		if gc := curGround; gc != nil && fpk < 2.5 {
			d, w := gc.earthDetail(p, lat, lon, fpk*1000, land, dens, sunDot, col)
			if w > 0 {
				s.Albedo = col.Lerp(d.alb, w)
				s.Spec = mix(water, d.spec, w)
				s.Lights = lights * (1 - w)
				s.Emit = d.emit.Mul(w)
			}
		}
	case SMoon:
		pw := p.Add(Vec3{FBM(p.Mul(4), 4, 2, 0.5), FBM(p.Mul(4).Add(V(5, 5, 5)), 4, 2, 0.5), FBM(p.Mul(4).Add(V(9, 1, 3)), 4, 2, 0.5)}.Mul(0.08)).Norm()
		mare := spotMask(pw, lunarMaria)
		n := FBM(p.Mul(6), 5, 2, 0.5)
		a := mix(0.17, 0.075, clamp(mare+0.25*n, 0, 1)) * (1 + 0.15*FBM(p.Mul(40), octFor(fp, 40, 5), 2, 0.5))
		// bright rayed craters
		rays := spotMask(p, moonRays)
		a += rays * 0.12
		s.Albedo = RGB(a*1.02, a, a*0.96)
	case SMercury:
		n := FBM(p.Mul(5).Add(seedOff), 5, 2, 0.5)
		a := 0.13 + 0.05*n
		s.Albedo = RGB(a*1.05, a, a*0.92)
	case SVenus:
		q := Vec3{p.X * 2, p.Y * 2, p.Z * 6}
		n := FBM(q.Add(Vec3{t * 1e-6, 0, 0}), 5, 2, 0.5)
		band := 0.5 + 0.5*math.Sin(lat*deg*5+n*3)
		c := RGB(0.85, 0.75, 0.5).Lerp(RGB(0.95, 0.9, 0.75), band*0.6+0.2*n)
		s.Albedo = c
	case SMars:
		n := FBM(p.Mul(4), octFor(fp, 4, 9), 2, 0.5)
		pw := p.Add(Vec3{FBM(p.Mul(3), 4, 2, 0.5), FBM(p.Mul(3).Add(V(5, 5, 5)), 4, 2, 0.5), FBM(p.Mul(3).Add(V(9, 1, 3)), 4, 2, 0.5)}.Mul(0.18)).Norm()
		dark := clamp(spotMask(pw, marsDark)*0.9+0.35*n+0.15*smoothstep(-10, -40, lat), 0, 1)
		base := RGB(0.42, 0.17, 0.07).Lerp(RGB(0.55, 0.26, 0.12), 0.5+0.5*n)
		c := base.Lerp(RGB(0.16, 0.08, 0.05), dark*0.7)
		// Hellas and Argyre basins are bright
		br := spotMask(pw, marsBasins)
		c = c.Lerp(RGB(0.6, 0.35, 0.2), br*0.5)
		// Valles Marineris
		if lat > -22 && lat < -2 && lon > -100 && lon < -25 {
			fade := smoothstep(-100, -88, lon) * smoothstep(-25, -40, lon)
			vm := 1 - smoothstep(0.3, 1.6, math.Abs(lat+10+2*math.Sin(lon*deg*5)+4*n))
			c = c.Lerp(RGB(0.2, 0.09, 0.05), vm*0.7*fade)
		}
		// polar caps (water/CO2 ice)
		capN := smoothstep(78, 82, lat+3*n)
		capS := smoothstep(-81, -85, lat+3*n)
		c = c.Lerp(RGB(0.85, 0.83, 0.8), max(capN, capS))
		s.Albedo = c
	case SJupiter:
		s.Albedo = jupiterColor(p, lat, lon, t, fp)
	case SSaturn:
		q := Vec3{p.X * 3, p.Y * 3, p.Z * 30}
		n := FBM(q, octFor(fp, 30, 6), 2, 0.5)
		band := 0.5 + 0.5*math.Sin(lat*deg*18+n*1.5)
		c := RGB(0.75, 0.6, 0.38).Lerp(RGB(0.88, 0.78, 0.58), band)
		c = c.Lerp(RGB(0.55, 0.6, 0.62), smoothstep(70, 82, lat))
		c = c.Lerp(RGB(0.6, 0.55, 0.45), smoothstep(-60, -80, lat)*0.5)
		s.Albedo = c
	case SUranus:
		n := FBM(Vec3{p.X * 2, p.Y * 2, p.Z * 20}, 4, 2, 0.5)
		c := RGB(0.5, 0.75, 0.8).Mul(1 + 0.04*n + 0.08*smoothstep(50, 85, math.Abs(lat)))
		s.Albedo = c
	case SNeptune:
		n := FBM(Vec3{p.X * 3, p.Y * 3, p.Z * 25}, 5, 2, 0.5)
		c := RGB(0.12, 0.25, 0.75).Mul(1 + 0.15*n)
		ds := spotMask(p, neptuneSpot)
		c = c.Lerp(RGB(0.05, 0.1, 0.35), ds*0.8)
		streak := smoothstep(0.55, 0.8, FBM(Vec3{p.X * 6, p.Y * 6, p.Z * 60}, 3, 2, 0.5)+0.4)
		c = c.Lerp(RGB(0.85, 0.9, 0.95), streak*0.6)
		s.Albedo = c
	case SPluto:
		n := FBM(p.Mul(5), octFor(fp, 5, 7), 2, 0.5)
		c := RGB(0.6, 0.45, 0.32).Mul(1 + 0.3*n)
		heart := spotMask(p, plutoHeart)
		c = c.Lerp(RGB(0.9, 0.85, 0.8), heart)
		if lat > -25 && lat < 8 && lon > 15 && lon < 160 {
			c = c.Lerp(RGB(0.18, 0.08, 0.05), smoothstep(8, 0, lat)*smoothstep(-25, -15, lat)*0.85)
		}
		s.Albedo = c
	case SCharon:
		n := FBM(p.Mul(6), 5, 2, 0.5)
		c := RGB(0.4, 0.38, 0.36).Mul(1 + 0.25*n)
		c = c.Lerp(RGB(0.35, 0.15, 0.08), smoothstep(55, 75, lat))
		s.Albedo = c
	case SIo:
		n := FBM(p.Mul(5), 5, 2, 0.5)
		c := RGB(0.8, 0.65, 0.2).Lerp(RGB(0.85, 0.8, 0.55), 0.5+0.5*n)
		c = c.Lerp(RGB(0.45, 0.2, 0.08), smoothstep(45, 70, math.Abs(lat))*0.7)
		v := Craters(p, 9, 5)
		c = c.Lerp(RGB(0.08, 0.05, 0.03), clamp(-v*3, 0, 1))
		c = c.Lerp(RGB(0.9, 0.4, 0.1), clamp(v*4, 0, 1)*0.6)
		s.Albedo = c
		if v < -0.12 {
			s.Emit = RGB(1.0, 0.35, 0.05).Mul(clamp(-v-0.12, 0, 0.1) * 6)
		}
	case SEuropa:
		n := FBM(p.Mul(4), 5, 2, 0.5)
		c := RGB(0.82, 0.76, 0.66).Mul(1 + 0.1*n)
		lin := math.Pow(Ridged(p.Mul(3).Add(V(1, 2, 3)), octFor(fp, 3, 6)), 6)
		c = c.Lerp(RGB(0.45, 0.25, 0.12), clamp(lin*1.2, 0, 0.8))
		s.Albedo = c
	case SGanymede:
		n := FBM(p.Mul(3).Add(seedOff), 6, 2, 0.5)
		c := RGB(0.25, 0.22, 0.19).Lerp(RGB(0.55, 0.52, 0.48), smoothstep(-0.1, 0.15, n))
		c = c.Lerp(RGB(0.8, 0.8, 0.8), smoothstep(60, 75, math.Abs(lat))*0.5)
		s.Albedo = c
	case SCallisto:
		n := FBM(p.Mul(5), 5, 2, 0.5)
		c := RGB(0.18, 0.16, 0.14).Mul(1 + 0.3*n)
		v := Craters(p, 14, 9)
		c = c.Lerp(RGB(0.6, 0.6, 0.58), clamp(v*5, 0, 1)*0.5)
		s.Albedo = c
	case STitan:
		n := FBM(p.Mul(4), 5, 2, 0.5)
		c := RGB(0.45, 0.28, 0.1).Mul(1 + 0.3*n)
		lakes := smoothstep(0.1, 0.25, n) * smoothstep(55, 70, lat)
		c = c.Lerp(RGB(0.03, 0.03, 0.03), lakes)
		s.Albedo = c
		s.Spec = lakes * 0.5
	case STriton:
		n := FBM(p.Mul(8), 5, 2, 0.5)
		c := RGB(0.75, 0.62, 0.55).Mul(1 + 0.2*n)
		c = c.Lerp(RGB(0.9, 0.85, 0.82), smoothstep(-10, -40, lat))
		s.Albedo = c
	case SEnceladus:
		n := FBM(p.Mul(6), 5, 2, 0.5)
		c := RGB(0.92, 0.93, 0.95).Mul(1 + 0.05*n)
		if lat < -55 {
			st := math.Abs(math.Sin(lon*deg*2 + lat*deg*8))
			c = c.Lerp(RGB(0.5, 0.65, 0.75), smoothstep(0.1, 0.0, st)*0.7)
		}
		s.Albedo = c
	case SIapetus:
		n := FBM(p.Mul(5), 5, 2, 0.5)
		dark := smoothstep(-0.2, 0.2, -p.Y+0.2*n)
		s.Albedo = RGB(0.75, 0.7, 0.62).Lerp(RGB(0.1, 0.07, 0.05), dark)
	case SIcy:
		n := FBM(p.Mul(5).Add(seedOff), 5, 2, 0.5)
		c := RGB(0.72, 0.74, 0.78).Mul(1 + 0.18*n)
		s.Albedo = c
	case SRocky:
		n := FBM(p.Mul(4).Add(seedOff), octFor(fp, 4, 8), 2, 0.5)
		h := float64(b.Seed%5) / 5
		base := RGB(0.35+0.1*h, 0.28+0.05*h, 0.22).Mul(1 + 0.35*n)
		s.Albedo = base
	case SLava:
		n := FBM(p.Mul(5).Add(seedOff), octFor(fp, 5, 7), 2, 0.5)
		r := math.Pow(Ridged(p.Mul(4).Add(seedOff), octFor(fp, 4, 6)), 5)
		s.Albedo = RGB(0.08, 0.06, 0.05).Mul(1 + 0.4*n)
		s.Emit = RGB(1.0, 0.3, 0.04).Mul(clamp(r*1.6-0.2, 0, 1) * 2.5)
	case SOcean, SEyeball:
		n := FBM(p.Mul(3).Add(seedOff), octFor(fp, 3, 9), 2, 0.5)
		landF := smoothstep(0.18, 0.24, n)
		ocean := RGB(0.01, 0.04, 0.1)
		land := RGB(0.25, 0.22, 0.12).Lerp(RGB(0.1, 0.2, 0.06), smoothstep(0.3, 0.5, n))
		if b.Surf == SEyeball {
			// tidally locked: open ocean at the substellar point, ice on the night side
			ice := smoothstep(0.05, -0.25, sunDot+0.1*n)
			land = RGB(0.35, 0.22, 0.12).Lerp(RGB(0.15, 0.18, 0.08), smoothstep(0.3, 0.6, sunDot))
			c := ocean.Lerp(land, landF)
			c = c.Lerp(RGB(0.85, 0.88, 0.92), ice)
			s.Albedo = c
			s.Spec = (1 - landF) * (1 - ice)
		} else {
			ice := smoothstep(60, 72, math.Abs(lat)+8*n)
			c := ocean.Lerp(land, landF).Lerp(RGB(0.85, 0.88, 0.92), ice)
			s.Albedo = c
			s.Spec = (1 - landF) * (1 - ice)
		}
	case SGasGiant:
		q := Vec3{p.X * 3, p.Y * 3, p.Z * 25}
		n := FBM(q.Add(seedOff), octFor(fp, 25, 6), 2, 0.5)
		band := 0.5 + 0.5*math.Sin(lat*deg*14+n*2.5)
		tint := b.Tint
		if tint.R == 0 && tint.G == 0 && tint.B == 0 {
			tint = RGB(0.7, 0.6, 0.45)
		}
		s.Albedo = tint.Mul(0.75).Lerp(tint.Mul(1.15), band)
	default:
		s.Albedo = RGB(0.3, 0.3, 0.3)
	}
	return s
}

// streetGrid returns ~1 on streets of a grid with given block size (km).
func streetGrid(x, y, block float64) float64 {
	fx := math.Abs(x/block - math.Floor(x/block) - 0.5)
	fy := math.Abs(y/block - math.Floor(y/block) - 0.5)
	return max(smoothstep(0.38, 0.5, fx), smoothstep(0.38, 0.5, fy))
}

type band struct {
	lat float64
	c   Col
}

var jupiterBands = []band{
	{-90, RGB(0.45, 0.45, 0.48)},
	{-55, RGB(0.55, 0.5, 0.45)},
	{-40, RGB(0.7, 0.62, 0.5)},
	{-33, RGB(0.55, 0.4, 0.3)},
	{-27, RGB(0.82, 0.75, 0.62)},
	{-20, RGB(0.85, 0.78, 0.66)},
	{-17, RGB(0.58, 0.42, 0.3)},
	{-8, RGB(0.62, 0.46, 0.33)},
	{-6, RGB(0.88, 0.82, 0.7)},
	{6, RGB(0.9, 0.84, 0.72)},
	{8, RGB(0.55, 0.4, 0.28)},
	{17, RGB(0.6, 0.44, 0.3)},
	{20, RGB(0.85, 0.78, 0.65)},
	{26, RGB(0.6, 0.45, 0.33)},
	{32, RGB(0.8, 0.72, 0.6)},
	{40, RGB(0.62, 0.5, 0.4)},
	{50, RGB(0.6, 0.55, 0.5)},
	{90, RGB(0.45, 0.45, 0.48)},
}

func bandColor(bands []band, lat float64) Col {
	for i := 1; i < len(bands); i++ {
		if lat <= bands[i].lat {
			a, b := bands[i-1], bands[i]
			f := (lat - a.lat) / (b.lat - a.lat)
			return a.c.Lerp(b.c, smoothstep(0, 1, f))
		}
	}
	return bands[len(bands)-1].c
}

func jupiterColor(p Vec3, lat, lon, t float64, fp float64) Col {
	oct := octFor(fp, 40, 8)
	q := Vec3{p.X * 5, p.Y * 5, p.Z * 32}
	n := FBM(q, oct, 2, 0.55)
	w := FBM(Vec3{p.X * 10, p.Y * 10, p.Z * 14}.Add(V(3, 1, 2)), max(oct-1, 1), 2, 0.55)
	// turbulence is strongest at band edges
	latw := lat + n*2.2 + w*1.8
	c := bandColor(jupiterBands, latw)
	fine := math.Sin(latw*deg*70 + n*5)
	c = c.Mul(1 + 0.07*fine + 0.1*n)
	// festoons and white ovals
	ov := FBM(p.Mul(18).Add(V(7, 7, 7)), max(oct-2, 1), 2, 0.5)
	c = c.Lerp(RGB(0.95, 0.92, 0.86), smoothstep(0.35, 0.55, ov)*0.5*smoothstep(25, 40, math.Abs(lat)))
	// Great Red Spot (an oval at 22 S)
	dlat := (lat + 22.4) / 5.5
	dlon := angWrap(lon-60) / 9
	d := math.Sqrt(dlat*dlat + dlon*dlon)
	if d < 1.6 {
		a := math.Atan2(dlat, dlon) + d*3
		swirl := FBM(Vec3{math.Cos(a) * d * 2, math.Sin(a) * d * 2, 1}, 3, 2, 0.5)
		grs := RGB(0.7, 0.33, 0.2).Mul(1 + 0.25*swirl)
		c = c.Lerp(grs, 1-smoothstep(0.65, 1.0, d))
		c = c.Lerp(RGB(0.92, 0.86, 0.76), (smoothstep(0.9, 1.05, d)-smoothstep(1.1, 1.5, d))*0.6)
	}
	return c
}

func angWrap(a float64) float64 {
	a = math.Mod(a+180, 360)
	if a < 0 {
		a += 360
	}
	return a - 180
}

// surfaceHeight is used for bump mapping (relative units).
func surfaceHeight(b *Body, p Vec3, fp float64) float64 {
	h, _ := craterField(b, p, fp, false)
	return h + surfaceNoise(b, p, fp)
}

// surfaceNoise is the relief apart from the craters.
func surfaceNoise(b *Body, p Vec3, fp float64) float64 {
	switch b.Surf {
	case SMoon, SMercury, SCallisto, SRocky, SIcy, SCharon, SIapetus, SGanymede:
		return FBM(p.Mul(20), octFor(fp, 20, 8), 2, 0.5) * 0.004
	case SMars:
		h := Ridged(p.Mul(3), octFor(fp, 3, 9)) * 0.004
		// Olympus Mons
		d := angDist(p, 18.65, -133.8)
		if d < 6 {
			h += 0.006 * (1 - smoothstep(0, 6, d))
		}
		return h
	case SEarth:
		u, v := latLonUV(latLonOf(p))
		land := earthLand.Sample(u, v)
		if land < 0.05 {
			return 0
		}
		// relief only in mountain belts; plains stay flat
		mtn := smoothstep(0.05, 0.45, FBM(p.Mul(5).Add(V(3, 1, 7)), 4, 2, 0.5))
		if mtn <= 0 {
			return 0
		}
		return Ridged(p.Mul(25), octFor(fp, 25, 7)) * 0.0006 * land * mtn
	case SEuropa, STriton, SEnceladus:
		return Ridged(p.Mul(6), octFor(fp, 6, 7)) * 0.002
	case SLava, SOcean, SEyeball, SPluto, SIo, STitan:
		return FBM(p.Mul(8), octFor(fp, 8, 8), 2, 0.5) * 0.002
	}
	return 0
}

// craterField sums the crater octaves of a cratered world down to about two
// pixel footprints (or a few decimetres, close to the ground), with the
// gradient (with respect to p) when grad is set. Small craters are shallower
// than the big ones' scaling would make them, as on a regolith plain.
func craterField(b *Body, p Vec3, fp float64, grad bool) (float64, Vec3) {
	var f, amp, lac, div float64
	var seed, n int
	switch b.Surf {
	case SMoon, SMercury, SCallisto, SRocky, SIcy, SCharon, SIapetus, SGanymede:
		f, amp, lac, div, seed, n = 3, 0.05, 2.7, 2.4, b.Seed+int(b.Surf)*7, 8
	case SMars:
		f, amp, lac, div, seed, n = 6, 0.012, 2.8, 2.6, 40, 6
	default:
		return 0, Vec3{}
	}
	// metre-scale octaves: down to ~0.3 m
	fine := n + int(math.Log(max(b.Radius*1000/0.3/(f*math.Pow(lac, float64(n))), 1))/math.Log(lac))
	h := 0.0
	var g Vec3
	for i := 0; i < fine; i++ {
		if 1/f < fp*2 {
			break
		}
		if grad {
			v, gv := CratersGrad(p, f, seed+i)
			h += v * amp
			g = g.Add(gv.Mul(amp))
		} else {
			h += Craters(p, f, seed+i) * amp
		}
		f *= lac
		if i < n-1 {
			amp /= div
		} else {
			amp /= div * 1.25
		}
	}
	return h, g
}

// surfaceDetail adds regolith mottling to cratered and rocky
// ground seen from a few metres up (fpm: footprint in metres).
func surfaceDetail(b *Body, p Vec3, fpm float64, alb Col) Col {
	if fpm > 30 {
		return alb
	}
	switch b.Surf {
	case SMoon, SMercury, SCallisto, SRocky, SIcy, SCharon, SIapetus, SGanymede, SMars:
	default:
		return alb
	}
	q := p.Mul(b.Radius * 1000) // metres
	k := smoothstep(30, 4, fpm)
	m := FBM(q.Mul(1/9.0).Add(V(3.1, 7.7, 1.3)), octFor(fpm, 1/9.0, 6), 2, 0.5)
	a := 1 + k*0.38*m
	return alb.Mul(a)
}

func hasBump(s SurfType) bool {
	switch s {
	case SJupiter, SSaturn, SUranus, SNeptune, SGasGiant, SStar, SVenus:
		return false
	}
	return true
}

// cloudDensity for Earth-like worlds (0..1).
func cloudDensity(b *Body, p Vec3, fp float64, t float64) float64 {
	lat, _ := latLonOf(p)
	// slow drift so clouds visibly evolve under time acceleration
	rot := t * 2e-6
	c, s := math.Cos(rot), math.Sin(rot)
	q := Vec3{p.X*c - p.Y*s, p.X*s + p.Y*c, p.Z}
	// domain warp for swirling systems
	oct := octFor(fp, 4, 10)
	wq := q.Mul(2.5).Add(Vec3{float64(b.Seed), 0, t * 1e-7})
	warp := Vec3{FBM(wq, 3, 2, 0.5), FBM(wq.Add(V(5.2, 1.3, 2.8)), 3, 2, 0.5), FBM(wq.Add(V(1.7, 9.2, 4.1)), 3, 2, 0.5)}
	n := FBM(q.Mul(4).Add(warp.Mul(0.55)).Add(V(0, 0, t*3e-7)), oct, 2.05, 0.55)
	// climate: ITCZ band, dry subtropics, stormy mid latitudes
	al := math.Abs(lat)
	cov := 0.02 + 0.12*math.Exp(-al*al/60) - 0.14*math.Exp(-(al-24)*(al-24)/80) + 0.1*math.Exp(-(al-55)*(al-55)/250)
	d := smoothstep(0.06, 0.34, n+cov)
	if fp < 2e-3 {
		// close up the deck breaks into cumulus cells with clear gaps
		k := smoothstep(2e-3, 2e-4, fp)
		cu := Noise3(q.X*900, q.Y*900, q.Z*900+t*2e-4)*0.6 + Noise3(q.X*2600, q.Y*2600, q.Z*2600)*0.3
		d = clamp(d+k*(cu-0.12)*1.5*(1-d*0.35), 0, 1)
	}
	return d
}
