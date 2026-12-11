package render3d

import "math"

// position(3) normal(3) tangent(3) uv(2)
const vertexFloats = 11

type vec3 [3]float64

func (a vec3) sub(b vec3) vec3    { return vec3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec3) dot(b vec3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec3) len() float64       { return math.Sqrt(a.dot(a)) }
func (a vec3) norm() vec3 {
	l := a.len()
	if l == 0 {
		return a
	}
	return vec3{a[0] / l, a[1] / l, a[2] / l}
}
func (a vec3) cross(b vec3) vec3 {
	return vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// rotateY matches dirToUV in the shaders (environment rotation).
func rotateY(v vec3, a float64) vec3 {
	c, s := math.Cos(a), math.Sin(a)
	return vec3{c*v[0] + s*v[2], v[1], -s*v[0] + c*v[2]}
}

// mat4 is column major (OpenGL layout).
type mat4 [16]float64

func (m mat4) mul(n mat4) mat4 {
	var r mat4
	for c := 0; c < 4; c++ {
		for rr := 0; rr < 4; rr++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += m[k*4+rr] * n[c*4+k]
			}
			r[c*4+rr] = s
		}
	}
	return r
}

func (m mat4) f32() [16]float32 {
	var r [16]float32
	for i, v := range m {
		r[i] = float32(v)
	}
	return r
}

func perspective(fovDeg, aspect, near, far float64) mat4 {
	f := 1 / math.Tan(fovDeg*math.Pi/360)
	return mat4{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, (far + near) / (near - far), -1,
		0, 0, 2 * far * near / (near - far), 0,
	}
}

func lookAt(eye, fwd, right, up vec3) mat4 {
	return mat4{
		right[0], up[0], -fwd[0], 0,
		right[1], up[1], -fwd[1], 0,
		right[2], up[2], -fwd[2], 0,
		-right.dot(eye), -up.dot(eye), fwd.dot(eye), 1,
	}
}

// face appends a quad: centre c, outward normal n, tangent t (image right),
// half extent e. The image's top edge lies along +cross(n, t).
func face(out []float32, c, n, t vec3, e float64) []float32 {
	u := n.cross(t)
	corner := func(s, tt float64) []float32 {
		p := vec3{c[0] + (t[0]*s+u[0]*tt)*e, c[1] + (t[1]*s+u[1]*tt)*e, c[2] + (t[2]*s+u[2]*tt)*e}
		return []float32{
			float32(p[0]), float32(p[1]), float32(p[2]),
			float32(n[0]), float32(n[1]), float32(n[2]),
			float32(t[0]), float32(t[1]), float32(t[2]),
			float32((s + 1) / 2), float32((1 - tt) / 2),
		}
	}
	a, b, cc, d := corner(-1, -1), corner(1, -1), corner(1, 1), corner(-1, 1)
	for _, v := range [][]float32{a, b, cc, a, cc, d} {
		out = append(out, v...)
	}
	return out
}

func cubeMesh() []float32 {
	var v []float32
	h := 0.5
	v = face(v, vec3{0, 0, h}, vec3{0, 0, 1}, vec3{1, 0, 0}, h)
	v = face(v, vec3{0, 0, -h}, vec3{0, 0, -1}, vec3{-1, 0, 0}, h)
	v = face(v, vec3{h, 0, 0}, vec3{1, 0, 0}, vec3{0, 0, -1}, h)
	v = face(v, vec3{-h, 0, 0}, vec3{-1, 0, 0}, vec3{0, 0, 1}, h)
	v = face(v, vec3{0, h, 0}, vec3{0, 1, 0}, vec3{1, 0, 0}, h)
	v = face(v, vec3{0, -h, 0}, vec3{0, -1, 0}, vec3{1, 0, 0}, h)
	return v
}

func planeMesh() []float32 {
	return face(nil, vec3{0, 0, 0}, vec3{0, 1, 0}, vec3{1, 0, 0}, 1)
}
