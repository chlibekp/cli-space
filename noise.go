package main

import "math"

// Classic 3D gradient (Perlin) noise plus helpers used for procedural planets.

var perm [512]uint8

func init() {
	var p [256]uint8
	for i := range p {
		p[i] = uint8(i)
	}
	s := uint32(1337)
	for i := 255; i > 0; i-- {
		s = s*1664525 + 1013904223
		j := int(s>>8) % (i + 1)
		p[i], p[j] = p[j], p[i]
	}
	for i := 0; i < 512; i++ {
		perm[i] = p[i&255]
	}
}

func fade(t float64) float64 { return t * t * t * (t*(t*6-15) + 10) }

// gradient directions for the 16 hash values (the classic Perlin set)
var gradX = [16]float64{1, -1, 1, -1, 1, -1, 1, -1, 0, 0, 0, 0, 1, 0, -1, 0}
var gradY = [16]float64{1, 1, -1, -1, 0, 0, 0, 0, 1, -1, 1, -1, 1, -1, 1, -1}
var gradZ = [16]float64{0, 0, 0, 0, 1, 1, -1, -1, 1, 1, -1, -1, 0, 1, 0, -1}

func grad(h uint8, x, y, z float64) float64 {
	i := h & 15
	return gradX[i]*x + gradY[i]*y + gradZ[i]*z
}

// Noise3 returns gradient noise in roughly [-1,1].
func Noise3(x, y, z float64) float64 {
	fx, fy, fz := math.Floor(x), math.Floor(y), math.Floor(z)
	X, Y, Z := int(fx)&255, int(fy)&255, int(fz)&255
	x -= fx
	y -= fy
	z -= fz
	u, v, w := fade(x), fade(y), fade(z)
	A := int(perm[X]) + Y
	AA := int(perm[A]) + Z
	AB := int(perm[A+1]) + Z
	B := int(perm[X+1]) + Y
	BA := int(perm[B]) + Z
	BB := int(perm[B+1]) + Z
	return mix(
		mix(mix(grad(perm[AA], x, y, z), grad(perm[BA], x-1, y, z), u),
			mix(grad(perm[AB], x, y-1, z), grad(perm[BB], x-1, y-1, z), u), v),
		mix(mix(grad(perm[AA+1], x, y, z-1), grad(perm[BA+1], x-1, y, z-1), u),
			mix(grad(perm[AB+1], x, y-1, z-1), grad(perm[BB+1], x-1, y-1, z-1), u), v), w)
}

func NoiseV(p Vec3) float64 { return Noise3(p.X, p.Y, p.Z) }

// FBM sums octaves of noise. Fractional octave counts fade the last octave in,
// which avoids popping when the level of detail changes with distance.
func FBM(p Vec3, octaves float64, lac, gain float64) float64 {
	sum, amp, norm := 0.0, 1.0, 0.0
	n := int(math.Ceil(octaves))
	for i := 0; i < n; i++ {
		w := 1.0
		if i == n-1 {
			w = octaves - float64(i)
			if w <= 0 {
				w = 1
			}
		}
		sum += NoiseV(p) * amp * w
		norm += amp * w
		amp *= gain
		p = Vec3{p.X*lac + 17.3, p.Y*lac - 9.1, p.Z*lac + 3.7}
	}
	if norm == 0 {
		return 0
	}
	return sum / norm
}

// Ridged noise for mountain ranges and ice cracks.
func Ridged(p Vec3, octaves float64) float64 {
	sum, amp, norm := 0.0, 1.0, 0.0
	n := int(math.Ceil(octaves))
	for i := 0; i < n; i++ {
		w := 1.0
		if i == n-1 {
			w = octaves - float64(i)
			if w <= 0 {
				w = 1
			}
		}
		r := 1 - math.Abs(NoiseV(p))
		sum += r * r * amp * w
		norm += amp * w
		amp *= 0.5
		p = Vec3{p.X*2.03 + 5.1, p.Y*2.03 - 1.3, p.Z*2.03 + 7.7}
	}
	return sum / norm
}

func hash3(x, y, z int) uint32 {
	h := uint32(x)*374761393 + uint32(y)*668265263 + uint32(z)*2147483647
	h = (h ^ (h >> 13)) * 1274126177
	return h ^ (h >> 16)
}

func hashf(h uint32) float64 { return float64(h&0xffffff) / float64(0x1000000) }

// Craters returns a crater height field contribution for point p (unit sphere scaled
// by frequency). Each cell holds at most one crater.
func Craters(p Vec3, freq float64, seed int) float64 {
	q := p.Mul(freq)
	cx, cy, cz := int(math.Floor(q.X)), int(math.Floor(q.Y)), int(math.Floor(q.Z))
	h := 0.0
	// a crater reaches at most 0.8 from its centre, which lies inside its
	// cell: skip neighbour cells whose box is further than that from q
	fx, fy, fz := q.X-float64(cx), q.Y-float64(cy), q.Z-float64(cz)
	gap := func(f float64, d int) float64 {
		switch d {
		case -1:
			return f * f
		case 1:
			return (1 - f) * (1 - f)
		}
		return 0
	}
	for dx := -1; dx <= 1; dx++ {
		gx := gap(fx, dx)
		if gx >= 0.64 {
			continue
		}
		for dy := -1; dy <= 1; dy++ {
			gy := gx + gap(fy, dy)
			if gy >= 0.64 {
				continue
			}
			for dz := -1; dz <= 1; dz++ {
				if gy+gap(fz, dz) >= 0.64 {
					continue
				}
				x, y, z := cx+dx, cy+dy, cz+dz
				hs := hash3(x+seed*31, y-seed*17, z+seed*7)
				if hs&3 == 0 { // ~25% of cells empty
					continue
				}
				c := Vec3{float64(x) + hashf(hs), float64(y) + hashf(hs*7919), float64(z) + hashf(hs*104729)}
				// test the squared distance first: most cells are out of reach
				dv := q.Sub(c)
				d2 := dv.Dot(dv)
				if d2 >= 0.8*0.8 { // 1.6 × the largest radius (0.5)
					continue
				}
				hr := hashf(hs * 31337)
				r := 0.15 + 0.35*hr*hr*math.Sqrt(hr) // hr^2.5, without math.Pow
				if d2 >= 1.6*1.6*r*r {
					continue
				}
				d := math.Sqrt(d2) / r
				{
					// bowl + raised rim + gentle ejecta falloff
					var v float64
					if d < 1 {
						v = (d*d - 1) * 0.6
						v += 0.25 * smoothstep(0.7, 1.0, d)
					} else {
						v = 0.25 * (1 - smoothstep(1.0, 1.6, d))
					}
					h += v * r
				}
			}
		}
	}
	return h
}

// CratersGrad is Craters with its gradient with respect to p.
func CratersGrad(p Vec3, freq float64, seed int) (float64, Vec3) {
	q := p.Mul(freq)
	cx, cy, cz := int(math.Floor(q.X)), int(math.Floor(q.Y)), int(math.Floor(q.Z))
	h := 0.0
	var gr Vec3
	// a crater reaches at most 0.8 from its centre, which lies inside its
	// cell: skip neighbour cells whose box is further than that from q
	fx, fy, fz := q.X-float64(cx), q.Y-float64(cy), q.Z-float64(cz)
	gap := func(f float64, d int) float64 {
		switch d {
		case -1:
			return f * f
		case 1:
			return (1 - f) * (1 - f)
		}
		return 0
	}
	for dx := -1; dx <= 1; dx++ {
		gx := gap(fx, dx)
		if gx >= 0.64 {
			continue
		}
		for dy := -1; dy <= 1; dy++ {
			gy := gx + gap(fy, dy)
			if gy >= 0.64 {
				continue
			}
			for dz := -1; dz <= 1; dz++ {
				if gy+gap(fz, dz) >= 0.64 {
					continue
				}
				x, y, z := cx+dx, cy+dy, cz+dz
				hs := hash3(x+seed*31, y-seed*17, z+seed*7)
				if hs&3 == 0 { // ~25% of cells empty
					continue
				}
				c := Vec3{float64(x) + hashf(hs), float64(y) + hashf(hs*7919), float64(z) + hashf(hs*104729)}
				// test the squared distance first: most cells are out of reach
				dvec := q.Sub(c)
				d2 := dvec.Dot(dvec)
				if d2 >= 0.8*0.8 { // 1.6 × the largest radius (0.5)
					continue
				}
				hr := hashf(hs * 31337)
				r := 0.15 + 0.35*hr*hr*math.Sqrt(hr) // hr^2.5, without math.Pow
				if d2 >= 1.6*1.6*r*r {
					continue
				}
				dl := math.Sqrt(d2)
				d := dl / r
				// as Craters, with the slope dv/dd
				var v, dv float64
				if d < 1 {
					v = (d*d - 1) * 0.6
					v += 0.25 * smoothstep(0.7, 1.0, d)
					dv = 1.2*d + 0.25*dSmooth(0.7, 1.0, d)
				} else {
					v = 0.25 * (1 - smoothstep(1.0, 1.6, d))
					dv = -0.25 * dSmooth(1.0, 1.6, d)
				}
				h += v * r
				if dl > 1e-12 {
					// d(v r)/dq = dv/dd · (q-c)/|q-c|; and dq/dp = freq
					gr = gr.Add(dvec.Mul(dv * freq / dl))
				}
			}
		}
	}
	return h, gr
}

// dSmooth is the derivative of smoothstep(a, b, x) with respect to x.
func dSmooth(a, b, x float64) float64 {
	t := (x - a) / (b - a)
	if t <= 0 || t >= 1 {
		return 0
	}
	return 6 * t * (1 - t) / (b - a)
}
