// Package segment implements the image segmentation algorithms used to
// drive the transition between two texture sets. All algorithms work on a
// Field (a per-pixel feature vector) and return a Labels map.
package segment

import (
	"fmt"
	"math"
	"strings"
)

// Method is the name of a segmentation algorithm.
type Method string

const (
	Felzenszwalb Method = "felzenszwalb"
	SLIC         Method = "slic"
	Quickshift   Method = "quickshift"
	Watershed    Method = "watershed"
	Brick        Method = "brick"
	Grid         Method = "grid"
)

// Methods lists all methods in UI order.
var Methods = []Method{Felzenszwalb, SLIC, Quickshift, Watershed, Brick, Grid}

// Description returns a human readable name.
func (m Method) Description() string {
	switch m {
	case Felzenszwalb:
		return "Felzenszwalb-Huttenlocher"
	case SLIC:
		return "Simple Linear Iterative Clustering"
	case Quickshift:
		return "Quick shift"
	case Watershed:
		return "Watershed"
	case Brick:
		return "Brick fit"
	case Grid:
		return "Grid fit"
	}
	return string(m)
}

// ParseMethod accepts method names and a few aliases.
func ParseMethod(s string) (Method, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "felzenszwalb", "fh", "felzenszwalb-huttenlocher", "graph":
		return Felzenszwalb, nil
	case "slic":
		return SLIC, nil
	case "quickshift", "quick-shift", "qs":
		return Quickshift, nil
	case "watershed", "ws":
		return Watershed, nil
	case "brick", "brickfit", "brick-fit":
		return Brick, nil
	case "grid", "gridfit", "grid-fit":
		return Grid, nil
	}
	return "", fmt.Errorf("unknown segmentation method %q", s)
}

// Params holds the parameters of all algorithms. Only the fields relevant
// to the selected method are used.
type Params struct {
	// WorkSize limits the longer side of the image the segmentation runs on
	// (labels are scaled back up). 0 means full resolution.
	WorkSize int `json:"workSize"`
	// Wrap treats the image as tileable (neighbourhoods and patterns wrap).
	Wrap bool `json:"wrap"`

	// Felzenszwalb-Huttenlocher
	Scale   float64 `json:"scale"`   // higher = larger segments
	Sigma   float64 `json:"sigma"`   // pre-smoothing (also used by watershed, brick, grid)
	MinSize int     `json:"minSize"` // minimum segment size in pixels (at work size)

	// SLIC / Watershed
	Segments    int     `json:"segments"`    // approximate number of segments / markers
	Compactness float64 `json:"compactness"` // SLIC: colour vs space weight; watershed: compact watershed weight
	Iterations  int     `json:"iterations"`  // SLIC iterations

	// Quickshift
	KernelSize float64 `json:"kernelSize"` // width of the density kernel
	MaxDist    float64 `json:"maxDist"`    // cut-off for linking
	Ratio      float64 `json:"ratio"`      // colour vs space weight (0..1)

	// Brick / Grid fit. 0 = search automatically within the Min/Max range.
	Rows    int `json:"rows"`
	Cols    int `json:"cols"`
	MinRows int `json:"minRows"`
	MaxRows int `json:"maxRows"`
	MinCols int `json:"minCols"`
	MaxCols int `json:"maxCols"`
}

// DefaultParams returns reasonable defaults for every algorithm.
func DefaultParams() Params {
	return Params{
		WorkSize:    512,
		Wrap:        true,
		Scale:       300,
		Sigma:       0.8,
		MinSize:     60,
		Segments:    150,
		Compactness: 10,
		Iterations:  10,
		KernelSize:  5,
		MaxDist:     12,
		Ratio:       0.5,
		MinRows:     2,
		MaxRows:     32,
		MinCols:     1,
		MaxCols:     16,
	}
}

// Field is a per-pixel feature image of Dims floats per pixel (values ~[0,1]).
type Field struct {
	W, H, Dims int
	F          []float32
}

// Labels is a segmentation result. L holds labels 0..N-1, row major.
type Labels struct {
	W, H int
	N    int
	L    []int32
}

// Run segments the field with the given method.
func Run(method Method, f *Field, p Params) (*Labels, error) {
	if f.W == 0 || f.H == 0 {
		return nil, fmt.Errorf("empty image")
	}
	work := f
	if p.WorkSize > 0 && (f.W > p.WorkSize || f.H > p.WorkSize) {
		s := float64(p.WorkSize) / float64(max(f.W, f.H))
		work = f.resize(max(1, int(math.Round(float64(f.W)*s))), max(1, int(math.Round(float64(f.H)*s))))
	}
	var lab *Labels
	switch method {
	case Felzenszwalb:
		lab = felzenszwalb(work, p)
	case SLIC:
		lab = slic(work, p)
	case Quickshift:
		lab = quickshift(work, p)
	case Watershed:
		lab = watershed(work, p)
	case Brick:
		lab = patternFit(work, p, true)
	case Grid:
		lab = patternFit(work, p, false)
	default:
		return nil, fmt.Errorf("unknown segmentation method %q", method)
	}
	if lab.W != f.W || lab.H != f.H {
		lab = lab.resize(f.W, f.H)
	}
	lab.compact()
	return lab, nil
}

// resize resamples the field bilinearly (area average when shrinking a lot).
func (f *Field) resize(w, h int) *Field {
	out := &Field{W: w, H: h, Dims: f.Dims, F: make([]float32, w*h*f.Dims)}
	sx := float64(f.W) / float64(w)
	sy := float64(f.H) / float64(h)
	for y := 0; y < h; y++ {
		y0 := int(float64(y) * sy)
		y1 := max(y0+1, int(float64(y+1)*sy))
		for x := 0; x < w; x++ {
			x0 := int(float64(x) * sx)
			x1 := max(x0+1, int(float64(x+1)*sx))
			o := (y*w + x) * f.Dims
			n := 0
			for yy := y0; yy < min(y1, f.H); yy++ {
				for xx := x0; xx < min(x1, f.W); xx++ {
					i := (yy*f.W + xx) * f.Dims
					for d := 0; d < f.Dims; d++ {
						out.F[o+d] += f.F[i+d]
					}
					n++
				}
			}
			for d := 0; d < f.Dims; d++ {
				out.F[o+d] /= float32(max(n, 1))
			}
		}
	}
	return out
}

// resize scales labels with nearest neighbour sampling.
func (l *Labels) resize(w, h int) *Labels {
	out := &Labels{W: w, H: h, N: l.N, L: make([]int32, w*h)}
	for y := 0; y < h; y++ {
		sy := min(l.H-1, y*l.H/h)
		for x := 0; x < w; x++ {
			sx := min(l.W-1, x*l.W/w)
			out.L[y*w+x] = l.L[sy*l.W+sx]
		}
	}
	return out
}

// compact renumbers labels to 0..N-1 in scan order.
func (l *Labels) compact() {
	m := map[int32]int32{}
	for i, v := range l.L {
		nv, ok := m[v]
		if !ok {
			nv = int32(len(m))
			m[v] = nv
		}
		l.L[i] = nv
	}
	l.N = len(m)
}

// Centroids returns the centre of every segment in pixel coordinates.
// With wrap, circular means are used so segments crossing the border work.
func (l *Labels) Centroids(wrap bool) [][2]float64 {
	type acc struct{ sx, sy, cx, cy, n float64 }
	a := make([]acc, l.N)
	for y := 0; y < l.H; y++ {
		ay := 2 * math.Pi * float64(y) / float64(l.H)
		for x := 0; x < l.W; x++ {
			s := &a[l.L[y*l.W+x]]
			if wrap {
				ax := 2 * math.Pi * float64(x) / float64(l.W)
				s.sx += math.Sin(ax)
				s.cx += math.Cos(ax)
				s.sy += math.Sin(ay)
				s.cy += math.Cos(ay)
			} else {
				s.sx += float64(x)
				s.sy += float64(y)
			}
			s.n++
		}
	}
	out := make([][2]float64, l.N)
	for i, s := range a {
		if s.n == 0 {
			continue
		}
		if wrap {
			ax := math.Atan2(s.sx, s.cx)
			ay := math.Atan2(s.sy, s.cy)
			if ax < 0 {
				ax += 2 * math.Pi
			}
			if ay < 0 {
				ay += 2 * math.Pi
			}
			out[i] = [2]float64{ax / (2 * math.Pi) * float64(l.W), ay / (2 * math.Pi) * float64(l.H)}
		} else {
			out[i] = [2]float64{s.sx/s.n + 0.5, s.sy/s.n + 0.5}
		}
	}
	return out
}

// --- shared helpers ---

func idx(x, y, w, h int, wrap bool) (int, bool) {
	if wrap {
		x = ((x % w) + w) % w
		y = ((y % h) + h) % h
		return y*w + x, true
	}
	if x < 0 || y < 0 || x >= w || y >= h {
		return 0, false
	}
	return y*w + x, true
}

// blur returns a gaussian blurred copy of the field.
func (f *Field) blur(sigma float64, wrap bool) *Field {
	out := &Field{W: f.W, H: f.H, Dims: f.Dims, F: append([]float32(nil), f.F...)}
	if sigma <= 0.01 {
		return out
	}
	r := int(math.Ceil(sigma * 3))
	k := make([]float32, 2*r+1)
	var sum float32
	for i := -r; i <= r; i++ {
		k[i+r] = float32(math.Exp(-float64(i*i) / (2 * sigma * sigma)))
		sum += k[i+r]
	}
	for i := range k {
		k[i] /= sum
	}
	tmp := make([]float32, len(f.F))
	pass := func(src, dst []float32, dx, dy int) {
		for y := 0; y < f.H; y++ {
			for x := 0; x < f.W; x++ {
				o := (y*f.W + x) * f.Dims
				for d := 0; d < f.Dims; d++ {
					dst[o+d] = 0
				}
				for i := -r; i <= r; i++ {
					xx, yy := x+i*dx, y+i*dy
					if !wrap {
						xx = min(max(xx, 0), f.W-1)
						yy = min(max(yy, 0), f.H-1)
					}
					j, _ := idx(xx, yy, f.W, f.H, true)
					j *= f.Dims
					for d := 0; d < f.Dims; d++ {
						dst[o+d] += k[i+r] * src[j+d]
					}
				}
			}
		}
	}
	pass(f.F, tmp, 1, 0)
	pass(tmp, out.F, 0, 1)
	return out
}

func (f *Field) dist2(a, b int) float32 {
	var s float32
	a *= f.Dims
	b *= f.Dims
	for d := 0; d < f.Dims; d++ {
		v := f.F[a+d] - f.F[b+d]
		s += v * v
	}
	return s
}

// gradient returns the Sobel gradient magnitude, summed over feature dims.
func (f *Field) gradient(wrap bool) []float32 {
	g := make([]float32, f.W*f.H)
	at := func(x, y, d int) float32 {
		if !wrap {
			x = min(max(x, 0), f.W-1)
			y = min(max(y, 0), f.H-1)
		}
		i, _ := idx(x, y, f.W, f.H, true)
		return f.F[i*f.Dims+d]
	}
	for y := 0; y < f.H; y++ {
		for x := 0; x < f.W; x++ {
			var s float32
			for d := 0; d < f.Dims; d++ {
				gx := at(x+1, y-1, d) + 2*at(x+1, y, d) + at(x+1, y+1, d) -
					at(x-1, y-1, d) - 2*at(x-1, y, d) - at(x-1, y+1, d)
				gy := at(x-1, y+1, d) + 2*at(x, y+1, d) + at(x+1, y+1, d) -
					at(x-1, y-1, d) - 2*at(x, y-1, d) - at(x+1, y-1, d)
				s += gx*gx + gy*gy
			}
			g[y*f.W+x] = float32(math.Sqrt(float64(s)))
		}
	}
	return g
}

// unionFind is a disjoint set forest with sizes.
type unionFind struct {
	parent []int32
	size   []int32
}

func newUnionFind(n int) *unionFind {
	u := &unionFind{parent: make([]int32, n), size: make([]int32, n)}
	for i := range u.parent {
		u.parent[i] = int32(i)
		u.size[i] = 1
	}
	return u
}

func (u *unionFind) find(i int32) int32 {
	for u.parent[i] != i {
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}
	return i
}

func (u *unionFind) union(a, b int32) int32 {
	if u.size[a] < u.size[b] {
		a, b = b, a
	}
	u.parent[b] = a
	u.size[a] += u.size[b]
	return a
}

// mergeSmall merges connected components smaller than minSize into the
// neighbour they share the longest border with.
func mergeSmall(l *Labels, minSize int, wrap bool) {
	if minSize <= 1 {
		return
	}
	connectedComponents(l, wrap)
	for pass := 0; pass < 4; pass++ {
		size := make([]int, l.N)
		for _, v := range l.L {
			size[v]++
		}
		target := make([]int32, l.N)
		for i := range target {
			target[i] = int32(i)
		}
		border := make([]map[int32]int, l.N)
		changed := false
		for y := 0; y < l.H; y++ {
			for x := 0; x < l.W; x++ {
				a := l.L[y*l.W+x]
				if size[a] >= minSize {
					continue
				}
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					j, ok := idx(x+d[0], y+d[1], l.W, l.H, wrap)
					if !ok || l.L[j] == a {
						continue
					}
					if border[a] == nil {
						border[a] = map[int32]int{}
					}
					border[a][l.L[j]]++
				}
			}
		}
		for a, b := range border {
			best, bc := int32(-1), 0
			for k, c := range b {
				if c > bc || (c == bc && k < best) {
					best, bc = k, c
				}
			}
			if best >= 0 {
				target[a] = best
				changed = true
			}
		}
		if !changed {
			return
		}
		// resolve chains
		for i := range target {
			t := int32(i)
			for steps := 0; target[t] != t && steps < 64; steps++ {
				t = target[t]
			}
			target[i] = t
		}
		for i, v := range l.L {
			l.L[i] = target[v]
		}
		connectedComponents(l, wrap)
	}
}

// connectedComponents relabels so that every label is 4-connected.
func connectedComponents(l *Labels, wrap bool) {
	out := make([]int32, len(l.L))
	for i := range out {
		out[i] = -1
	}
	var n int32
	stack := make([]int, 0, 1024)
	for s := range l.L {
		if out[s] >= 0 {
			continue
		}
		v := l.L[s]
		out[s] = n
		stack = append(stack[:0], s)
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%l.W, p/l.W
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				j, ok := idx(x+d[0], y+d[1], l.W, l.H, wrap)
				if ok && out[j] < 0 && l.L[j] == v {
					out[j] = n
					stack = append(stack, j)
				}
			}
		}
		n++
	}
	l.L = out
	l.N = int(n)
}

// SplitAtBorders splits segments that wrap around the image border into
// separate segments, so each one is connected without wrapping.
func (l *Labels) SplitAtBorders() {
	connectedComponents(l, false)
}
