package blend

import (
	"testing"

	"github.com/Raildex/texture-tool/segment"
)

// 4x4 grid of 16x16 cells.
func gridLabels() *segment.Labels {
	l := &segment.Labels{W: 64, H: 64, N: 16, L: make([]int32, 64*64)}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			l.L[y*64+x] = int32(y/16*4 + x/16)
		}
	}
	return l
}

func TestSegmentValuesCorners(t *testing.T) {
	l := gridLabels()
	v := SegmentValues(l, Transition{Corners: []Corner{TopLeft, BottomRight}, Coverage: 0.2}, false)
	for i, want := range map[int]float32{0: 1, 15: 1, 3: 0, 12: 0, 5: 0} {
		if v[i] != want {
			t.Errorf("segment %d: got %v want %v", i, v[i], want)
		}
	}
	inv := SegmentValues(l, Transition{Corners: []Corner{TopLeft}, Coverage: 0.2, Invert: true}, false)
	if inv[0] != 0 || inv[15] != 1 {
		t.Errorf("invert failed: %v", inv)
	}
}

func TestParseCorners(t *testing.T) {
	cs, err := ParseCorners("tl, bottom-right,TL")
	if err != nil || len(cs) != 2 || cs[0] != TopLeft || cs[1] != BottomRight {
		t.Fatalf("got %v %v", cs, err)
	}
	if _, err := ParseCorners("middle"); err == nil {
		t.Fatal("expected error")
	}
}

func TestMaskBlurKeepsRange(t *testing.T) {
	l := gridLabels()
	p := &Prepared{W: 64, H: 64, Labels: l, SegValues: SegmentValues(l, Transition{Corners: []Corner{TopLeft}, Coverage: 0.5}, false)}
	for _, m := range MaskCPU(p, 5, true) {
		if m < -1e-5 || m > 1+1e-5 {
			t.Fatalf("mask value %v out of range", m)
		}
	}
}

func TestGradientAdjacentCornersCoverEdge(t *testing.T) {
	g := NewGradient([]Corner{TopLeft, TopRight}, 100, 100)
	if v := g.At(50, 0); v < 0.999 {
		t.Errorf("middle of the top edge: got %v want 1", v)
	}
	if v := g.At(50, 100); v > 0.001 {
		t.Errorf("bottom edge: got %v want 0", v)
	}
	if v := g.At(10, 50); v < 0.49 || v > 0.51 {
		t.Errorf("half way down: got %v want 0.5", v)
	}
	// diagonal corners do not form an edge
	d := NewGradient([]Corner{TopLeft, BottomRight}, 100, 100)
	if v := d.At(50, 0); v > 0.6 {
		t.Errorf("top middle with diagonal corners: got %v", v)
	}
}

func TestGradientStart(t *testing.T) {
	tr := Transition{GradientStart: 0.9}
	if v := tr.Remap(0.85); v != 0 {
		t.Errorf("below start: %v", v)
	}
	if v := tr.Remap(0.95); v < 0.49 || v > 0.51 {
		t.Errorf("middle of the remapped range: %v", v)
	}
	// with start 0.75 only the top quarter can be B, even with full coverage and jitter
	l := gridLabels()
	v := SegmentValues(l, Transition{Corners: []Corner{TopLeft, TopRight}, Coverage: 1, Jitter: 1, GradientStart: 0.75}, false)
	for i := 4; i < 16; i++ {
		if v[i] != 0 {
			t.Errorf("segment %d (below the top row) should stay bottom", i)
		}
	}
}
