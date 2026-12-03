package main

import "math"

// Vec3 is a double precision 3D vector. All world distances are kilometres.
type Vec3 struct{ X, Y, Z float64 }

func V(x, y, z float64) Vec3 { return Vec3{x, y, z} }

func (a Vec3) Add(b Vec3) Vec3    { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3    { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec3) Mul(s float64) Vec3 { return Vec3{a.X * s, a.Y * s, a.Z * s} }
func (a Vec3) Dot(b Vec3) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) Len2() float64      { return a.X*a.X + a.Y*a.Y + a.Z*a.Z }
func (a Vec3) Len() float64       { return math.Sqrt(a.X*a.X + a.Y*a.Y + a.Z*a.Z) }
func (a Vec3) Neg() Vec3          { return Vec3{-a.X, -a.Y, -a.Z} }
func (a Vec3) MulV(b Vec3) Vec3   { return Vec3{a.X * b.X, a.Y * b.Y, a.Z * b.Z} }
func (a Vec3) AddS(b Vec3, s float64) Vec3 {
	return Vec3{a.X + b.X*s, a.Y + b.Y*s, a.Z + b.Z*s}
}
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X}
}
func (a Vec3) Norm() Vec3 {
	l := a.Len()
	if l == 0 {
		return Vec3{}
	}
	return a.Mul(1 / l)
}
func (a Vec3) Lerp(b Vec3, t float64) Vec3 { return a.Add(b.Sub(a).Mul(t)) }

// Quat is a unit quaternion used for orientations.
// Body convention for ships/cameras: +X right, +Y forward, +Z up (right handed).
type Quat struct{ W, X, Y, Z float64 }

func QIdent() Quat { return Quat{1, 0, 0, 0} }

func QAxisAngle(axis Vec3, ang float64) Quat {
	axis = axis.Norm()
	s := math.Sin(ang / 2)
	return Quat{math.Cos(ang / 2), axis.X * s, axis.Y * s, axis.Z * s}
}

func (q Quat) Mul(r Quat) Quat {
	return Quat{
		q.W*r.W - q.X*r.X - q.Y*r.Y - q.Z*r.Z,
		q.W*r.X + q.X*r.W + q.Y*r.Z - q.Z*r.Y,
		q.W*r.Y - q.X*r.Z + q.Y*r.W + q.Z*r.X,
		q.W*r.Z + q.X*r.Y - q.Y*r.X + q.Z*r.W,
	}
}

func (q Quat) Conj() Quat { return Quat{q.W, -q.X, -q.Y, -q.Z} }

func (q Quat) Norm() Quat {
	l := math.Sqrt(q.W*q.W + q.X*q.X + q.Y*q.Y + q.Z*q.Z)
	if l == 0 {
		return QIdent()
	}
	return Quat{q.W / l, q.X / l, q.Y / l, q.Z / l}
}

func (q Quat) Rotate(v Vec3) Vec3 {
	// v' = v + 2w(u×v) + 2u×(u×v)
	u := Vec3{q.X, q.Y, q.Z}
	t := u.Cross(v).Mul(2)
	return v.Add(t.Mul(q.W)).Add(u.Cross(t))
}

func (q Quat) Right() Vec3 { return q.Rotate(Vec3{1, 0, 0}) }
func (q Quat) Fwd() Vec3   { return q.Rotate(Vec3{0, 1, 0}) }
func (q Quat) Up() Vec3    { return q.Rotate(Vec3{0, 0, 1}) }

// QFromBasis builds a quaternion from orthonormal right/forward/up axes.
func QFromBasis(r, f, u Vec3) Quat {
	// rotation matrix columns are r, f, u
	m00, m01, m02 := r.X, f.X, u.X
	m10, m11, m12 := r.Y, f.Y, u.Y
	m20, m21, m22 := r.Z, f.Z, u.Z
	tr := m00 + m11 + m22
	var q Quat
	if tr > 0 {
		s := math.Sqrt(tr+1) * 2
		q = Quat{0.25 * s, (m21 - m12) / s, (m02 - m20) / s, (m10 - m01) / s}
	} else if m00 > m11 && m00 > m22 {
		s := math.Sqrt(1+m00-m11-m22) * 2
		q = Quat{(m21 - m12) / s, 0.25 * s, (m01 + m10) / s, (m02 + m20) / s}
	} else if m11 > m22 {
		s := math.Sqrt(1+m11-m00-m22) * 2
		q = Quat{(m02 - m20) / s, (m01 + m10) / s, 0.25 * s, (m12 + m21) / s}
	} else {
		s := math.Sqrt(1+m22-m00-m11) * 2
		q = Quat{(m10 - m01) / s, (m02 + m20) / s, (m12 + m21) / s, 0.25 * s}
	}
	return q.Norm()
}

// QLookAt returns an orientation whose forward axis points along fwd.
func QLookAt(fwd, upHint Vec3) Quat {
	f := fwd.Norm()
	r := f.Cross(upHint)
	if r.Len2() < 1e-12 {
		r = f.Cross(Vec3{1, 0, 0})
		if r.Len2() < 1e-12 {
			r = f.Cross(Vec3{0, 1, 0})
		}
	}
	r = r.Norm()
	u := r.Cross(f).Norm()
	return QFromBasis(r, f, u)
}

func QSlerp(a, b Quat, t float64) Quat {
	d := a.W*b.W + a.X*b.X + a.Y*b.Y + a.Z*b.Z
	if d < 0 {
		b = Quat{-b.W, -b.X, -b.Y, -b.Z}
		d = -d
	}
	if d > 0.9995 {
		return Quat{a.W + (b.W-a.W)*t, a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t, a.Z + (b.Z-a.Z)*t}.Norm()
	}
	th := math.Acos(d)
	s := math.Sin(th)
	wa := math.Sin((1-t)*th) / s
	wb := math.Sin(t*th) / s
	return Quat{a.W*wa + b.W*wb, a.X*wa + b.X*wb, a.Y*wa + b.Y*wb, a.Z*wa + b.Z*wb}
}

func clamp(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func smoothstep(e0, e1, x float64) float64 {
	t := clamp((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}

func mix(a, b, t float64) float64 { return a + (b-a)*t }

const deg = math.Pi / 180

// Col is a linear HDR colour.
type Col struct{ R, G, B float32 }

func (c Col) Add(d Col) Col     { return Col{c.R + d.R, c.G + d.G, c.B + d.B} }
func (c Col) Mul(s float64) Col { f := float32(s); return Col{c.R * f, c.G * f, c.B * f} }
func (c Col) MulC(d Col) Col    { return Col{c.R * d.R, c.G * d.G, c.B * d.B} }
func (c Col) Lum() float64      { return float64(0.2126*c.R + 0.7152*c.G + 0.0722*c.B) }
func (c Col) Lerp(d Col, t float64) Col {
	f := float32(t)
	return Col{c.R + (d.R-c.R)*f, c.G + (d.G-c.G)*f, c.B + (d.B-c.B)*f}
}
func CV(v Vec3) Col           { return Col{float32(v.X), float32(v.Y), float32(v.Z)} }
func (c Col) V() Vec3         { return Vec3{float64(c.R), float64(c.G), float64(c.B)} }
func RGB(r, g, b float64) Col { return Col{float32(r), float32(g), float32(b)} }

// SRGB8 converts an sRGB byte triple to linear colour.
func SRGB8(r, g, b int) Col {
	return Col{float32(srgbToLin(float64(r) / 255)), float32(srgbToLin(float64(g) / 255)), float32(srgbToLin(float64(b) / 255))}
}

func srgbToLin(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

var sunWhite = blackbodyRaw(5772)

// Blackbody returns the colour of a star of temperature t (K), white-balanced so that
// the Sun appears white, normalised to a maximum channel of 1.
func Blackbody(t float64) Col {
	c := blackbodyRaw(t)
	c = Col{c.R / sunWhite.R, c.G / sunWhite.G, c.B / sunWhite.B}
	m := math.Max(float64(c.R), math.Max(float64(c.G), float64(c.B)))
	return c.Mul(1 / m)
}

func blackbodyRaw(t float64) Col {
	t /= 100
	var r, g, b float64
	if t <= 66 {
		r = 255
		g = 99.4708025861*math.Log(t) - 161.1195681661
		if t <= 19 {
			b = 0
		} else {
			b = 138.5177312231*math.Log(t-10) - 305.0447927307
		}
	} else {
		r = 329.698727446 * math.Pow(t-60, -0.1332047592)
		g = 288.1221695283 * math.Pow(t-60, -0.0755148492)
		b = 255
	}
	r, g, b = clamp(r, 0, 255), clamp(g, 0, 255), clamp(b, 0, 255)
	c := SRGB8(int(r), int(g), int(b))
	m := math.Max(float64(c.R), math.Max(float64(c.G), float64(c.B)))
	return c.Mul(1 / m)
}
func (c Col) Sub(d Col) Col { return Col{c.R - d.R, c.G - d.G, c.B - d.B} }
