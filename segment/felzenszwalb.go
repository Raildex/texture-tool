package segment

import (
	"math"
	"sort"
)

// felzenszwalb implements "Efficient Graph-Based Image Segmentation"
// (Felzenszwalb & Huttenlocher 2004) on an 8-connected pixel graph.
func felzenszwalb(f *Field, p Params) *Labels {
	sm := f.blur(p.Sigma, p.Wrap)
	w, h := f.W, f.H
	type edge struct {
		a, b int32
		w    float32
	}
	edges := make([]edge, 0, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := y*w + x
			for _, d := range [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}} {
				b, ok := idx(x+d[0], y+d[1], w, h, p.Wrap)
				if !ok || b == a {
					continue
				}
				// features are in [0,1]; scale to 8-bit units like the paper
				d := float32(math.Sqrt(float64(sm.dist2(a, b)))) * 255
				edges = append(edges, edge{int32(a), int32(b), d})
			}
		}
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].w < edges[j].w })

	k := float32(p.Scale)
	u := newUnionFind(w * h)
	thresh := make([]float32, w*h)
	for i := range thresh {
		thresh[i] = k
	}
	for _, e := range edges {
		a, b := u.find(e.a), u.find(e.b)
		if a == b {
			continue
		}
		if e.w <= thresh[a] && e.w <= thresh[b] {
			r := u.union(a, b)
			thresh[r] = e.w + k/float32(u.size[r])
		}
	}
	minSize := int32(max(p.MinSize, 1))
	for _, e := range edges {
		a, b := u.find(e.a), u.find(e.b)
		if a != b && (u.size[a] < minSize || u.size[b] < minSize) {
			u.union(a, b)
		}
	}
	l := &Labels{W: w, H: h, L: make([]int32, w*h)}
	for i := range l.L {
		l.L[i] = u.find(int32(i))
	}
	l.compact()
	return l
}
