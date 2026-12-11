// Package pbr holds the texture set model, image loading/saving and
// float image helpers shared by the CLI, the GUI and the blend engine.
package pbr

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	_ "image/gif"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Image is a float32 RGBA image with values normally in [0,1].
type Image struct {
	W, H int
	Pix  []float32 // 4 floats per pixel, row major, top row first
}

// NewImage allocates a black, transparent image.
func NewImage(w, h int) *Image {
	return &Image{W: w, H: h, Pix: make([]float32, w*h*4)}
}

// At returns the RGBA value at (x, y).
func (m *Image) At(x, y int) [4]float32 {
	i := (y*m.W + x) * 4
	return [4]float32{m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3]}
}

// Set writes the RGBA value at (x, y).
func (m *Image) Set(x, y int, c [4]float32) {
	i := (y*m.W + x) * 4
	copy(m.Pix[i:i+4], c[:])
}

// FromImage converts any image.Image to a float image, keeping 16-bit precision.
func FromImage(src image.Image) *Image {
	b := src.Bounds()
	m := NewImage(b.Dx(), b.Dy())
	// Non-premultiplied sources are read directly so colour survives where
	// alpha is 0 (important for packed maps with height in alpha).
	switch s := src.(type) {
	case *image.NRGBA:
		for y := 0; y < m.H; y++ {
			for x := 0; x < m.W; x++ {
				c := s.NRGBAAt(b.Min.X+x, b.Min.Y+y)
				i := (y*m.W + x) * 4
				m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = float32(c.R)/255, float32(c.G)/255, float32(c.B)/255, float32(c.A)/255
			}
		}
		return m
	case *image.NRGBA64:
		for y := 0; y < m.H; y++ {
			for x := 0; x < m.W; x++ {
				c := s.NRGBA64At(b.Min.X+x, b.Min.Y+y)
				i := (y*m.W + x) * 4
				m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = float32(c.R)/65535, float32(c.G)/65535, float32(c.B)/65535, float32(c.A)/65535
			}
		}
		return m
	}
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			// Un-premultiply so that maps with alpha keep their colour data.
			if a > 0 && a < 0xffff {
				r = r * 0xffff / a
				g = g * 0xffff / a
				bl = bl * 0xffff / a
			}
			i := (y*m.W + x) * 4
			m.Pix[i] = float32(r) / 65535
			m.Pix[i+1] = float32(g) / 65535
			m.Pix[i+2] = float32(bl) / 65535
			m.Pix[i+3] = float32(a) / 65535
		}
	}
	return m
}

// Load reads an image file (png, jpeg, tga, gif, bmp, tiff, webp).
func Load(path string) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var img image.Image
	if strings.EqualFold(filepath.Ext(path), ".tga") {
		img, err = DecodeTGA(f)
	} else {
		img, _, err = image.Decode(f)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return FromImage(img), nil
}

// Resize returns a bilinearly resampled copy. Wrap selects tiling-aware sampling.
func (m *Image) Resize(w, h int, wrap bool) *Image {
	if w == m.W && h == m.H {
		out := NewImage(w, h)
		copy(out.Pix, m.Pix)
		return out
	}
	out := NewImage(w, h)
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)*float64(m.H)/float64(h) - 0.5
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)*float64(m.W)/float64(w) - 0.5
			out.Set(x, y, m.Sample(fx, fy, wrap))
		}
	}
	return out
}

// Sample bilinearly samples at pixel coordinates (fx, fy).
func (m *Image) Sample(fx, fy float64, wrap bool) [4]float32 {
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))
	c00 := m.At(m.coord(x0, m.W, wrap), m.coord(y0, m.H, wrap))
	c10 := m.At(m.coord(x0+1, m.W, wrap), m.coord(y0, m.H, wrap))
	c01 := m.At(m.coord(x0, m.W, wrap), m.coord(y0+1, m.H, wrap))
	c11 := m.At(m.coord(x0+1, m.W, wrap), m.coord(y0+1, m.H, wrap))
	var r [4]float32
	for i := 0; i < 4; i++ {
		a := c00[i] + (c10[i]-c00[i])*tx
		b := c01[i] + (c11[i]-c01[i])*tx
		r[i] = a + (b-a)*ty
	}
	return r
}

func (m *Image) coord(v, n int, wrap bool) int {
	if wrap {
		v %= n
		if v < 0 {
			v += n
		}
		return v
	}
	if v < 0 {
		return 0
	}
	if v >= n {
		return n - 1
	}
	return v
}

// Channel identifies how a scalar value is extracted from an RGBA pixel.
type Channel string

const (
	ChanR    Channel = "r"
	ChanG    Channel = "g"
	ChanB    Channel = "b"
	ChanA    Channel = "a"
	ChanLuma Channel = "luma"
	ChanRGB  Channel = "rgb" // three dimensional feature (colour)
)

// Channels lists all channel choices in UI order.
var Channels = []Channel{ChanLuma, ChanRGB, ChanR, ChanG, ChanB, ChanA}

// Features extracts a per-pixel feature vector (1 or 3 dims) from the image.
func (m *Image) Features(ch Channel) (feat []float32, dims int, err error) {
	n := m.W * m.H
	switch ch {
	case ChanRGB:
		feat = make([]float32, n*3)
		for i := 0; i < n; i++ {
			copy(feat[i*3:i*3+3], m.Pix[i*4:i*4+3])
		}
		return feat, 3, nil
	case ChanR, ChanG, ChanB, ChanA, ChanLuma, "":
		feat = make([]float32, n)
		for i := 0; i < n; i++ {
			p := m.Pix[i*4 : i*4+4]
			switch ch {
			case ChanR:
				feat[i] = p[0]
			case ChanG:
				feat[i] = p[1]
			case ChanB:
				feat[i] = p[2]
			case ChanA:
				feat[i] = p[3]
			default:
				feat[i] = 0.2126*p[0] + 0.7152*p[1] + 0.0722*p[2]
			}
		}
		return feat, 1, nil
	}
	return nil, 0, fmt.Errorf("unknown channel %q", ch)
}

// SaveOptions controls how a float image is written.
type SaveOptions struct {
	Gray    bool // write a single channel (R) grayscale image
	Bits16  bool // 16 bit PNG
	NoAlpha bool // force alpha to 1
}

// Save writes the image; the format is chosen by extension (.png, .jpg/.jpeg).
func (m *Image) Save(path string, o SaveOptions) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	img := m.ToImage(o)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		err = jpeg.Encode(f, img, &jpeg.Options{Quality: 95})
	default:
		err = png.Encode(f, img)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ToImage converts to a standard library image.
func (m *Image) ToImage(o SaveOptions) image.Image {
	r := image.Rect(0, 0, m.W, m.H)
	q8 := func(v float32) uint8 { return uint8(clamp01(v)*255 + 0.5) }
	q16 := func(v float32) uint16 { return uint16(clamp01(v)*65535 + 0.5) }
	switch {
	case o.Gray && o.Bits16:
		img := image.NewGray16(r)
		for i := 0; i < m.W*m.H; i++ {
			img.SetGray16(i%m.W, i/m.W, color.Gray16{Y: q16(m.Pix[i*4])})
		}
		return img
	case o.Gray:
		img := image.NewGray(r)
		for i := 0; i < m.W*m.H; i++ {
			img.Pix[i] = q8(m.Pix[i*4])
		}
		return img
	case o.Bits16:
		img := image.NewNRGBA64(r)
		for i := 0; i < m.W*m.H; i++ {
			a := m.Pix[i*4+3]
			if o.NoAlpha {
				a = 1
			}
			img.SetNRGBA64(i%m.W, i/m.W, color.NRGBA64{q16(m.Pix[i*4]), q16(m.Pix[i*4+1]), q16(m.Pix[i*4+2]), q16(a)})
		}
		return img
	default:
		img := image.NewNRGBA(r)
		for i := 0; i < m.W*m.H; i++ {
			a := m.Pix[i*4+3]
			if o.NoAlpha {
				a = 1
			}
			img.Pix[i*4] = q8(m.Pix[i*4])
			img.Pix[i*4+1] = q8(m.Pix[i*4+1])
			img.Pix[i*4+2] = q8(m.Pix[i*4+2])
			img.Pix[i*4+3] = q8(a)
		}
		return img
	}
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
