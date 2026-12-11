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
