package segment

import "math"

// slic implements Simple Linear Iterative Clustering (Achanta et al. 2012).
// Feature values are scaled to 0..100 so that Compactness behaves like the
// usual Lab based implementations (≈10 is a good default).
func slic(f *Field, p Params) *Labels {
	w, h, dims := f.W, f.H, f.Dims
	sm := f.blur(p.Sigma, p.Wrap)
	k := max(p.Segments, 1)
	S := math.Sqrt(float64(w*h) / float64(k))
	if S < 1 {
		S = 1
	}
	m := p.Compactness
	if m <= 0 {
		m = 0.01
	}
	grad := sm.gradient(p.Wrap)

	type center struct {
		x, y float64
		c    []float64
	}
	var centers []center
	for cy := S / 2; cy < float64(h); cy += S {
		for cx := S / 2; cx < float64(w); cx += S {
			// move seed to the lowest gradient in a 3x3 neighbourhood
			bx, by := int(cx), int(cy)
			bg := float32(math.MaxFloat32)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					i, ok := idx(int(cx)+dx, int(cy)+dy, w, h, false)
					if ok && grad[i] < bg {
						bg, bx, by = grad[i], int(cx)+dx, int(cy)+dy
					}
				}
			}
			c := center{x: float64(bx), y: float64(by), c: make([]float64, dims)}
			for d := 0; d < dims; d++ {
				c.c[d] = float64(sm.F[(by*w+bx)*dims+d]) * 100
			}
			centers = append(centers, c)
		}
	}

	labels := make([]int32, w*h)
	dist := make([]float64, w*h)
	iters := max(p.Iterations, 1)
	invS2 := (m * m) / (S * S)
	for it := 0; it < iters; it++ {
		for i := range dist {
			dist[i] = math.MaxFloat64
			labels[i] = -1
		}
		for ci, c := range centers {
			x0, x1 := max(0, int(c.x-2*S)), min(w-1, int(c.x+2*S))
			y0, y1 := max(0, int(c.y-2*S)), min(h-1, int(c.y+2*S))
			for y := y0; y <= y1; y++ {
				dy := float64(y) - c.y
				for x := x0; x <= x1; x++ {
					i := y*w + x
					var dc float64
					for d := 0; d < dims; d++ {
						v := float64(sm.F[i*dims+d])*100 - c.c[d]
						dc += v * v
					}
					dx := float64(x) - c.x
					D := dc + (dx*dx+dy*dy)*invS2
					if D < dist[i] {
						dist[i] = D
						labels[i] = int32(ci)
					}
				}
			}
		}
		// update centres
		sum := make([][]float64, len(centers))
		for i := range sum {
			sum[i] = make([]float64, dims+3)
		}
		for i, l := range labels {
			if l < 0 {
				continue
			}
			s := sum[l]
			s[0] += float64(i % w)
			s[1] += float64(i / w)
			for d := 0; d < dims; d++ {
				s[2+d] += float64(sm.F[i*dims+d]) * 100
			}
			s[dims+2]++
		}
		for ci := range centers {
			n := sum[ci][dims+2]
			if n == 0 {
				continue
			}
			centers[ci].x = sum[ci][0] / n
			centers[ci].y = sum[ci][1] / n
			for d := 0; d < dims; d++ {
				centers[ci].c[d] = sum[ci][2+d] / n
			}
		}
	}
	// unassigned pixels (rare) inherit a neighbour label
	for i, l := range labels {
		if l < 0 {
			if i > 0 {
				labels[i] = labels[i-1]
			} else {
				labels[i] = 0
			}
		}
	}
	l := &Labels{W: w, H: h, L: labels}
	l.compact()
	mergeSmall(l, int(S*S/4), false)
	return l
}
