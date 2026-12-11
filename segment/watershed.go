package segment

import (
	"container/heap"
	"math"
)

// watershed floods the gradient magnitude image from a regular set of
// markers, each placed at the lowest gradient inside its grid cell.
// With Compactness > 0 it becomes a compact watershed (Neubert & Protzel).
func watershed(f *Field, p Params) *Labels {
	w, h := f.W, f.H
	sm := f.blur(math.Max(p.Sigma, 0.5), p.Wrap)
	g := sm.gradient(p.Wrap)
	k := max(p.Segments, 1)
	S := math.Max(1, math.Sqrt(float64(w*h)/float64(k)))

	labels := make([]int32, w*h)
	for i := range labels {
		labels[i] = -1
	}
	type marker struct{ x, y int }
	var markers []marker
	for cy := 0.0; cy < float64(h); cy += S {
		for cx := 0.0; cx < float64(w); cx += S {
			bx, by, bg := -1, -1, float32(math.MaxFloat32)
			for y := int(cy); y < min(h, int(cy+S)); y++ {
				for x := int(cx); x < min(w, int(cx+S)); x++ {
					if v := g[y*w+x]; v < bg {
						bx, by, bg = x, y, v
					}
				}
			}
			if bx >= 0 {
				markers = append(markers, marker{bx, by})
			}
		}
	}
	comp := p.Compactness / (S * S) // scale-independent compactness
	q := &pixelQueue{}
	var seq int64
	for i, m := range markers {
		j := m.y*w + m.x
		labels[j] = int32(i)
		heap.Push(q, qItem{pri: float64(g[j]), seq: seq, pix: int32(j)})
		seq++
	}
	for q.Len() > 0 {
		it := heap.Pop(q).(qItem)
		x, y := int(it.pix)%w, int(it.pix)/w
		l := labels[it.pix]
		for _, d := range [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, -1}, {1, -1}, {-1, 1}} {
			j, ok := idx(x+d[0], y+d[1], w, h, p.Wrap)
			if !ok || labels[j] >= 0 {
				continue
			}
			labels[j] = l
			pri := float64(g[j])
			if comp > 0 {
				m := markers[l]
				dx := wrapDelta(float64(j%w-m.x), float64(w), p.Wrap)
				dy := wrapDelta(float64(j/w-m.y), float64(h), p.Wrap)
				pri += comp * (dx*dx + dy*dy)
			}
			heap.Push(q, qItem{pri: pri, seq: seq, pix: int32(j)})
			seq++
		}
	}
	l := &Labels{W: w, H: h, L: labels}
	l.compact()
	return l
}

func wrapDelta(d, n float64, wrap bool) float64 {
	if wrap {
		if d > n/2 {
			d -= n
		} else if d < -n/2 {
			d += n
		}
	}
	return d
}

type qItem struct {
	pri float64
	seq int64
	pix int32
}

type pixelQueue []qItem

func (q pixelQueue) Len() int { return len(q) }
func (q pixelQueue) Less(i, j int) bool {
	if q[i].pri != q[j].pri {
		return q[i].pri < q[j].pri
	}
	return q[i].seq < q[j].seq
}
func (q pixelQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *pixelQueue) Push(x any)   { *q = append(*q, x.(qItem)) }
func (q *pixelQueue) Pop() any {
	old := *q
	it := old[len(old)-1]
	*q = old[:len(old)-1]
	return it
}
