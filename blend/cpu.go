package blend

import (
	"math"

	"github.com/Raildex/texture-tool/pbr"
)

// gaussKernel returns normalised weights for offsets -r..r.
// The radius maps to sigma = radius/2 so the kernel covers ±2σ.
func gaussKernel(radius float64) []float32 {
	r := int(math.Ceil(radius))
	if r <= 0 {
		return []float32{1}
	}
	sigma := math.Max(radius/2, 0.3)
	k := make([]float32, 2*r+1)
	var s float32
	for i := -r; i <= r; i++ {
		k[i+r] = float32(math.Exp(-float64(i*i) / (2 * sigma * sigma)))
		s += k[i+r]
	}
	for i := range k {
		k[i] /= s
	}
	return k
}

// SegmentMask returns the hard per-pixel segment weights.
func SegmentMask(p *Prepared) []float32 {
	m := make([]float32, p.W*p.H)
	for i, l := range p.Labels.L {
		m[i] = p.SegValues[l]
	}
	return m
}

// MaskCPU builds the soft transition mask (before height blending).
// The renderers call it without wrap: a transition from the corners is not
// tileable, and wrapping would bleed the opposite border into the edges.
func MaskCPU(p *Prepared, radius float64, wrap bool) []float32 {
	return blurCPU(SegmentMask(p), p.W, p.H, radius, wrap)
}

// blurCPU is a separable gaussian blur matching the GPU blur pass.
func blurCPU(src []float32, w, h int, radius float64, wrap bool) []float32 {
	k := gaussKernel(radius)
	r := len(k) / 2
	m := append([]float32(nil), src...)
	if r == 0 {
		return m
	}
	tmp := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var s float32
			for i := -r; i <= r; i++ {
				s += k[i+r] * m[y*w+wrapOrClamp(x+i, w, wrap)]
			}
			tmp[y*w+x] = s
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var s float32
			for i := -r; i <= r; i++ {
				s += k[i+r] * tmp[wrapOrClamp(y+i, h, wrap)*w+x]
			}
			m[y*w+x] = s
		}
	}
	return m
}

func wrapOrClamp(v, n int, wrap bool) int {
	if wrap {
		return ((v % n) + n) % n
	}
	return min(max(v, 0), n-1)
}

// ShadowCPU returns the blurred, offset shadow caster mask (B coverage).
func ShadowCPU(p *Prepared, wrap bool) []float32 {
	if p.Shadow.Strength <= 0 {
		return nil
	}
	return blurCPU(SegmentMask(p), p.W, p.H, p.Shadow.Radius, wrap)
}

// shadowOffset rounds the shadow offset to whole pixels, as the GPU does.
func shadowOffset(s Shadow) (int, int) {
	return int(math.Round(s.OffsetX)), int(math.Round(s.OffsetY))
}

// heightWeight applies height based blending to the mask value m.
func heightWeight(m, hA, hB, depth float32) float32 {
	if depth <= 0 || m <= 0 || m >= 1 {
		return m
	}
	a := hA + (1 - m)
	b := hB + m
	ma := max(a, b) - depth
	wa := max(a-ma, 0)
	wb := max(b-ma, 0)
	return wb / (wa + wb)
}

// RenderCPU is the reference implementation of the GPU shaders.
func RenderCPU(p *Prepared, j *Job) *Result {
	w, h := p.W, p.H
	mask := MaskCPU(p, p.Radius, false)
	shadow := ShadowCPU(p, false)
	ox, oy := shadowOffset(p.Shadow)
	strength := float32(p.Shadow.Strength)
	var a, b [pbr.NumMaps]*pbr.Image
	for _, m := range pbr.Maps {
		a[m] = p.A.Resolved(m, w, h, j.Tileable)
		b[m] = p.B.Resolved(m, w, h, j.Tileable)
	}
	res := &Result{Mask: pbr.NewImage(w, h)}
	for _, m := range pbr.Maps {
		res.Maps[m] = pbr.NewImage(w, h)
	}
	depth := float32(j.HeightBlend)
	for i := 0; i < w*h; i++ {
		o := i * 4
		t := heightWeight(mask[i], a[pbr.Height].Pix[o], b[pbr.Height].Pix[o], depth)
		lerp := func(x, y float32) float32 { return x + (y-x)*t }
		set := func(img *pbr.Image, r, g, bl, al float32) {
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = r, g, bl, al
		}
		pa, pb := a[pbr.Albedo].Pix[o:o+4], b[pbr.Albedo].Pix[o:o+4]
		set(res.Maps[pbr.Albedo], lerp(pa[0], pb[0]), lerp(pa[1], pb[1]), lerp(pa[2], pb[2]), lerp(pa[3], pb[3]))
		for _, m := range []pbr.Map{pbr.Roughness, pbr.Metallic, pbr.Height, pbr.AO} {
			v := lerp(a[m].Pix[o], b[m].Pix[o])
			if m == pbr.AO && shadow != nil {
				x, y := i%w, i/w
				s := shadow[wrapOrClamp(y-oy, h, false)*w+wrapOrClamp(x-ox, w, false)]
				v *= 1 - strength*s*(1-t)
			}
			set(res.Maps[m], v, v, v, 1)
		}
		na, nb := a[pbr.Normal].Pix[o:o+3], b[pbr.Normal].Pix[o:o+3]
		var n [3]float32
		var l float32
		for c := 0; c < 3; c++ {
			n[c] = lerp(na[c]*2-1, nb[c]*2-1)
			l += n[c] * n[c]
		}
		l = float32(math.Sqrt(float64(l)))
		if l < 1e-6 {
			n, l = [3]float32{0, 0, 1}, 1
		}
		set(res.Maps[pbr.Normal], n[0]/l*0.5+0.5, n[1]/l*0.5+0.5, n[2]/l*0.5+0.5, 1)
		set(res.Mask, t, t, t, 1)
	}
	return res
}
