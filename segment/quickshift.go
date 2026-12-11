package segment

import (
	"math"
	"runtime"
	"sync"
)

// quickshift implements Quick Shift (Vedaldi & Soatto 2008) in the
// joint space of position and feature value.
func quickshift(f *Field, p Params) *Labels {
	w, h, dims := f.W, f.H, f.Dims
	sm := f.blur(p.Sigma, p.Wrap)
	sigma := math.Max(p.KernelSize, 0.5)
	r := int(math.Ceil(3 * sigma))
	ratio := p.Ratio
	if ratio <= 0 {
		ratio = 0.5
	}
	// colour coordinates are scaled to 0..100 then weighted by ratio
	feat := make([]float64, len(sm.F))
	for i, v := range sm.F {
		feat[i] = float64(v) * 100 * ratio
	}
	dist2 := func(a, b, dx, dy int) float64 {
		s := float64(dx*dx + dy*dy)
		for d := 0; d < dims; d++ {
			v := feat[a*dims+d] - feat[b*dims+d]
			s += v * v
		}
		return s
	}
	inv := 1 / (2 * sigma * sigma)
	density := make([]float64, w*h)
	parallelRows(h, func(y int) {
		for x := 0; x < w; x++ {
			a := y*w + x
			var s float64
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					b, ok := idx(x+dx, y+dy, w, h, p.Wrap)
					if !ok {
						continue
					}
					s += math.Exp(-dist2(a, b, dx, dy) * inv)
				}
			}
			// tiny deterministic jitter to break ties on flat regions
			density[a] = s + 1e-9*float64((a*2654435761)%1000)
		}
	})
	maxD := p.MaxDist
	if maxD <= 0 {
		maxD = 10
	}
	maxD2 := maxD * maxD
	parent := make([]int32, w*h)
	parallelRows(h, func(y int) {
		for x := 0; x < w; x++ {
			a := y*w + x
			best, bd := int32(a), math.MaxFloat64
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					b, ok := idx(x+dx, y+dy, w, h, p.Wrap)
					if !ok || density[b] <= density[a] {
						continue
					}
					d := dist2(a, b, dx, dy)
					if d < bd {
						bd, best = d, int32(b)
					}
				}
			}
			if bd > maxD2 {
				best = int32(a)
			}
			parent[a] = best
		}
	})
	l := &Labels{W: w, H: h, L: make([]int32, w*h)}
	for i := range parent {
		root := int32(i)
		for steps := 0; parent[root] != root && steps < w*h; steps++ {
			root = parent[root]
		}
		l.L[i] = root
	}
	l.compact()
	mergeSmall(l, max(p.MinSize, 1), p.Wrap)
	return l
}

func parallelRows(h int, fn func(y int)) {
	n := runtime.GOMAXPROCS(0)
	var wg sync.WaitGroup
	rows := make(chan int, h)
	for y := 0; y < h; y++ {
		rows <- y
	}
	close(rows)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for y := range rows {
				fn(y)
			}
		}()
	}
	wg.Wait()
}
