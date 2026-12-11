package pbr

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
)

// DecodeTGA reads a Truevision TGA image: colour-mapped, true colour or
// grey scale, raw or RLE compressed, 8/15/16/24/32 bits per pixel.
func DecodeTGA(r io.Reader) (image.Image, error) {
	br := bufio.NewReader(r)
	var h [18]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return nil, fmt.Errorf("tga: header: %w", err)
	}
	idLen := int(h[0])
	cmapType := h[1]
	imgType := h[2]
	cmapFirst := int(binary.LittleEndian.Uint16(h[3:]))
	cmapLen := int(binary.LittleEndian.Uint16(h[5:]))
	cmapBits := int(h[7])
	w := int(binary.LittleEndian.Uint16(h[12:]))
	ht := int(binary.LittleEndian.Uint16(h[14:]))
	bpp := int(h[16])
	desc := h[17]
	if w == 0 || ht == 0 {
		return nil, errors.New("tga: empty image")
	}
	rle := imgType >= 9
	base := imgType
	if rle {
		base -= 8
	}
	if base < 1 || base > 3 {
		return nil, fmt.Errorf("tga: unsupported image type %d", imgType)
	}
	if _, err := br.Discard(idLen); err != nil {
		return nil, err
	}
	var cmap []color.NRGBA
	if cmapType == 1 {
		eb := (cmapBits + 7) / 8
		buf := make([]byte, cmapLen*eb)
		if _, err := io.ReadFull(br, buf); err != nil {
			return nil, fmt.Errorf("tga: colour map: %w", err)
		}
		cmap = make([]color.NRGBA, cmapLen)
		for i := range cmap {
			cmap[i] = tgaColor(buf[i*eb:(i+1)*eb], cmapBits, false)
		}
	}
	pb := (bpp + 7) / 8
	if pb < 1 || pb > 4 {
		return nil, fmt.Errorf("tga: unsupported depth %d", bpp)
	}
	hasAlpha := desc&0x0f > 0
	pixels := make([]byte, w*ht*pb)
	if rle {
		for i := 0; i < len(pixels); {
			c, err := br.ReadByte()
			if err != nil {
				return nil, fmt.Errorf("tga: rle: %w", err)
			}
			n := int(c&0x7f) + 1
			if c&0x80 != 0 {
				px := make([]byte, pb)
				if _, err := io.ReadFull(br, px); err != nil {
					return nil, err
				}
				for k := 0; k < n && i < len(pixels); k++ {
					copy(pixels[i:], px)
					i += pb
				}
			} else {
				m := min(n*pb, len(pixels)-i)
				if _, err := io.ReadFull(br, pixels[i:i+m]); err != nil {
					return nil, err
				}
				i += m
			}
		}
	} else if _, err := io.ReadFull(br, pixels); err != nil {
		return nil, fmt.Errorf("tga: pixels: %w", err)
	}

	topDown := desc&0x20 != 0
	rightLeft := desc&0x10 != 0
	img := image.NewNRGBA(image.Rect(0, 0, w, ht))
	for y := 0; y < ht; y++ {
		dy := y
		if !topDown {
			dy = ht - 1 - y
		}
		for x := 0; x < w; x++ {
			dx := x
			if rightLeft {
				dx = w - 1 - x
			}
			p := pixels[(y*w+x)*pb : (y*w+x+1)*pb]
			var c color.NRGBA
			switch base {
			case 1:
				idx := int(p[0])
				if pb == 2 {
					idx = int(binary.LittleEndian.Uint16(p))
				}
				idx -= cmapFirst
				if idx >= 0 && idx < len(cmap) {
					c = cmap[idx]
				}
			case 3:
				c = color.NRGBA{p[0], p[0], p[0], 255}
				if pb == 2 && hasAlpha {
					c.A = p[1]
				}
			default:
				c = tgaColor(p, bpp, hasAlpha)
			}
			img.SetNRGBA(dx, dy, c)
		}
	}
	return img, nil
}

func tgaColor(p []byte, bits int, alpha bool) color.NRGBA {
	switch bits {
	case 15, 16:
		v := binary.LittleEndian.Uint16(p)
		ex := func(s uint) uint8 { return uint8((v>>s)&0x1f) * 255 / 31 }
		a := uint8(255)
		if bits == 16 && alpha && v&0x8000 == 0 {
			a = 0
		}
		return color.NRGBA{ex(10), ex(5), ex(0), a}
	case 24:
		return color.NRGBA{p[2], p[1], p[0], 255}
	case 32:
		a := p[3]
		if !alpha {
			a = 255
		}
		return color.NRGBA{p[2], p[1], p[0], a}
	case 8:
		return color.NRGBA{p[0], p[0], p[0], 255}
	}
	return color.NRGBA{A: 255}
}
