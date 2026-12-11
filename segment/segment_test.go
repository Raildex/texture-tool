package segment

import (
	"math/rand"
	"testing"
)

// bricks renders a running bond pattern with dark mortar.
func bricks(w, h, rows, cols int) *Field {
	f := &Field{W: w, H: h, Dims: 1, F: make([]float32, w*h)}
	r := rand.New(rand.NewSource(1))
	bh, bw := h/rows, w/cols
	for y := 0; y < h; y++ {
		off := 0
		if (y/bh)%2 == 1 {
			off = bw / 2
		}
		for x := 0; x < w; x++ {
			xx := (x + off) % w
			v := float32(0.7)
			if xx%bw < 3 || y%bh < 3 {
				v = 0.1
			}
			f.F[y*w+x] = v + float32(r.Float64())*0.05
		}
	}
	return f
}

func TestAllMethodsProduceSegments(t *testing.T) {
	f := bricks(128, 128, 4, 2)
	p := DefaultParams()
	p.Segments = 30
	for _, m := range Methods {
		l, err := Run(m, f, p)
		if err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		if l.N < 2 || len(l.L) != 128*128 {
			t.Errorf("%s: got %d segments", m, l.N)
		}
		for _, v := range l.L {
			if v < 0 || int(v) >= l.N {
				t.Fatalf("%s: label %d out of range", m, v)
			}
		}
	}
}

func TestBrickFitFindsPattern(t *testing.T) {
	f := bricks(256, 256, 8, 4)
	l, err := Run(Brick, f, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if l.N != 32 {
		t.Errorf("brick fit: want 32 bricks, got %d", l.N)
	}
}

func TestGridFit(t *testing.T) {
	f := bricks(256, 256, 8, 4)
	// remove the stagger: a plain grid
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			v := float32(0.7)
			if x%64 < 3 || y%32 < 3 {
				v = 0.1
			}
			f.F[y*256+x] = v
		}
	}
	l, err := Run(Grid, f, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if l.N != 32 {
		t.Errorf("grid fit: want 32 cells, got %d", l.N)
	}
}
