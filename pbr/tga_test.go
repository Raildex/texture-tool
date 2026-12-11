package pbr

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func tgaHeader(imgType byte, w, h int, bpp, desc byte) []byte {
	return []byte{0, 0, imgType, 0, 0, 0, 0, 0, 0, 0, 0, 0, byte(w), byte(w >> 8), byte(h), byte(h >> 8), bpp, desc}
}

func TestDecodeTGA(t *testing.T) {
	// 2x2, 32 bit, bottom-up, raw: bottom row first (BGRA)
	raw := append(tgaHeader(2, 2, 2, 32, 8),
		0, 0, 255, 255, 0, 255, 0, 255, // bottom: red, green
		255, 0, 0, 255, 255, 255, 255, 0, // top: blue, white with alpha 0
	)
	img, err := DecodeTGA(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]int]color.NRGBA{
		{0, 1}: {255, 0, 0, 255}, {1, 1}: {0, 255, 0, 255},
		{0, 0}: {0, 0, 255, 255}, {1, 0}: {255, 255, 255, 0},
	}
	for p, c := range want {
		if got := img.At(p[0], p[1]).(color.NRGBA); got != c {
			t.Errorf("raw %v: got %v want %v", p, got, c)
		}
	}
	// RLE, 24 bit, top-down: one run of 3 grey pixels + one raw pixel
	rle := append(tgaHeader(10, 2, 2, 24, 0x20),
		0x82, 50, 50, 50, // run of 3
		0x00, 10, 20, 30, // 1 raw pixel (BGR)
	)
	img, err = DecodeTGA(bytes.NewReader(rle))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.At(1, 0).(color.NRGBA); got != (color.NRGBA{50, 50, 50, 255}) {
		t.Errorf("rle run: %v", got)
	}
	if got := img.At(1, 1).(color.NRGBA); got != (color.NRGBA{30, 20, 10, 255}) {
		t.Errorf("rle raw: %v", got)
	}
}

func TestORMHLoad(t *testing.T) {
	dir := t.TempDir()
	// 1x1 32 bit TGA: R=AO 0.2, G=rough 0.4, B=metal 0.6, A=height 0 (colour must survive)
	raw := append(tgaHeader(2, 1, 1, 32, 8|0x20), 153, 102, 51, 0)
	os.WriteFile(filepath.Join(dir, "rock_ormh.tga"), raw, 0o644)
	os.WriteFile(filepath.Join(dir, "rock_rough.tga"), append(tgaHeader(3, 1, 1, 8, 0x20), 255), 0o644)
	spec := NewSetSpec()
	spec.Dir = dir
	set, err := spec.Load()
	if err != nil {
		t.Fatal(err)
	}
	check := func(m Map, want float32) {
		if set.Maps[m] == nil {
			t.Fatalf("%s missing", m)
		}
		if got := set.Maps[m].Pix[0]; got < want-0.01 || got > want+0.01 {
			t.Errorf("%s: got %v want %v", m, got, want)
		}
	}
	check(AO, 0.2)
	check(Roughness, 1) // the separate map wins over the packed one
	check(Metallic, 0.6)
	check(Height, 0)
}
