// Package render3d draws a PBR preview of a texture set on a cube or a
// plane, lit by an environment map (image based lighting) and a sun light.
// It runs in its own process (see Server and Client) so that its OpenGL
// context never interferes with the GUI toolkit's.
package render3d

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/Raildex/texture-tool/pbr"
)

// Env is an equirectangular, linear (HDR) environment image.
type Env struct {
	W, H int
	Pix  []float32 // RGB, row 0 = straight up
	// Sun is the dominant light direction (unit vector, y up); zero if none.
	Sun [3]float64
}

// EnvPresets are the built-in environments.
var EnvPresets = []string{"sky", "studio", "sunset", "night"}

// LoadEnv loads a preset name or an image file (.hdr, .png, .jpg, .tga, ...).
// LDR images are converted from sRGB to linear.
func LoadEnv(name string) (*Env, error) {
	for _, p := range EnvPresets {
		if name == p {
			return proceduralEnv(p), nil
		}
	}
	if strings.EqualFold(filepath.Ext(name), ".hdr") || strings.EqualFold(filepath.Ext(name), ".pic") {
		return loadHDR(name)
	}
	img, err := pbr.Load(name)
	if err != nil {
		return nil, err
	}
	e := &Env{W: img.W, H: img.H, Pix: make([]float32, img.W*img.H*3)}
	for i := 0; i < img.W*img.H; i++ {
		for c := 0; c < 3; c++ {
			e.Pix[i*3+c] = float32(math.Pow(float64(img.Pix[i*4+c]), 2.2))
		}
	}
	e.findSun()
	return e, nil
}

// dir returns the direction of pixel (x, y) (y up, -z = centre of the image).
func envDir(u, v float64) [3]float64 {
	phi := (u - 0.5) * 2 * math.Pi
	theta := v * math.Pi
	return [3]float64{math.Sin(theta) * math.Sin(phi), math.Cos(theta), -math.Sin(theta) * math.Cos(phi)}
}

func proceduralEnv(name string) *Env {
	w, h := 512, 256
	e := &Env{W: w, H: h, Pix: make([]float32, w*h*3)}
	type light struct {
		dir   [3]float64
		col   [3]float64
		size  float64 // cos of angular radius
		sharp float64
	}
	var horizon, zenith, ground [3]float64
	var lights []light
	norm := func(v [3]float64) [3]float64 {
		l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
		return [3]float64{v[0] / l, v[1] / l, v[2] / l}
	}
	switch name {
	case "studio":
		horizon, zenith, ground = [3]float64{0.18, 0.18, 0.19}, [3]float64{0.05, 0.05, 0.055}, [3]float64{0.08, 0.08, 0.08}
		lights = []light{
			{norm([3]float64{-0.6, 0.6, 0.5}), [3]float64{6, 6, 5.8}, math.Cos(0.35), 8},
			{norm([3]float64{0.7, 0.3, 0.6}), [3]float64{2.5, 2.6, 3}, math.Cos(0.3), 8},
			{norm([3]float64{0.1, 0.5, -0.9}), [3]float64{3, 3, 3}, math.Cos(0.25), 8},
		}
		e.Sun = lights[0].dir
	case "sunset":
		horizon, zenith, ground = [3]float64{1.4, 0.6, 0.3}, [3]float64{0.15, 0.2, 0.45}, [3]float64{0.12, 0.08, 0.06}
		lights = []light{{norm([3]float64{0.8, 0.12, -0.6}), [3]float64{60, 30, 12}, math.Cos(0.03), 1}}
		e.Sun = lights[0].dir
	case "night":
		horizon, zenith, ground = [3]float64{0.03, 0.04, 0.08}, [3]float64{0.005, 0.008, 0.02}, [3]float64{0.01, 0.01, 0.012}
		lights = []light{{norm([3]float64{-0.3, 0.7, -0.6}), [3]float64{8, 9, 12}, math.Cos(0.02), 1}}
		e.Sun = lights[0].dir
	default: // sky
		horizon, zenith, ground = [3]float64{0.9, 1.0, 1.1}, [3]float64{0.25, 0.45, 0.9}, [3]float64{0.25, 0.22, 0.18}
		lights = []light{{norm([3]float64{0.5, 0.6, -0.6}), [3]float64{120, 110, 95}, math.Cos(0.025), 1}}
		e.Sun = lights[0].dir
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d := envDir((float64(x)+0.5)/float64(w), (float64(y)+0.5)/float64(h))
			var c [3]float64
			if d[1] >= 0 {
				t := math.Pow(d[1], 0.5)
				for i := range c {
					c[i] = horizon[i]*(1-t) + zenith[i]*t
				}
			} else {
				t := math.Min(1, -d[1]*6)
				for i := range c {
					c[i] = horizon[i]*0.5*(1-t) + ground[i]*t
				}
			}
			for _, l := range lights {
				cos := d[0]*l.dir[0] + d[1]*l.dir[1] + d[2]*l.dir[2]
				if cos > l.size {
					f := math.Min(1, (cos-l.size)/(1-l.size)*l.sharp*4)
					for i := range c {
						c[i] += l.col[i] * f
					}
				} else if name == "sky" || name == "sunset" { // glow
					g := math.Pow(math.Max(cos, 0), 64) * 0.4
					for i := range c {
						c[i] += l.col[i] * g * 0.02
					}
				}
			}
			for i := range c {
				e.Pix[(y*w+x)*3+i] = float32(c[i])
			}
		}
	}
	return e
}

// findSun picks the brightest direction of a loaded environment.
func (e *Env) findSun() {
	best, bi := float32(0), -1
	for i := 0; i < e.W*e.H; i++ {
		l := e.Pix[i*3] + e.Pix[i*3+1] + e.Pix[i*3+2]
		if l > best {
			best, bi = l, i
		}
	}
	if bi >= 0 {
		e.Sun = envDir((float64(bi%e.W)+0.5)/float64(e.W), (float64(bi/e.W)+0.5)/float64(e.H))
	}
}

// Irradiance convolves the environment with a cosine lobe into a small
// equirectangular map used for diffuse lighting.
func (e *Env) Irradiance(w, h int) *Env {
	// downsample the source first
	sw, sh := 64, 32
	src := make([]float64, sw*sh*3)
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			var c [3]float64
			n := 0
			for yy := y * e.H / sh; yy < (y+1)*e.H/sh; yy++ {
				for xx := x * e.W / sw; xx < (x+1)*e.W/sw; xx++ {
					for i := 0; i < 3; i++ {
						c[i] += float64(e.Pix[(yy*e.W+xx)*3+i])
					}
					n++
				}
			}
			for i := 0; i < 3; i++ {
				src[(y*sw+x)*3+i] = c[i] / float64(max(n, 1))
			}
		}
	}
	type sample struct {
		d [3]float64
		w float64 // solid angle
	}
	samples := make([]sample, sw*sh)
	for y := 0; y < sh; y++ {
		theta := (float64(y) + 0.5) / float64(sh) * math.Pi
		dw := (2 * math.Pi / float64(sw)) * (math.Pi / float64(sh)) * math.Sin(theta)
		for x := 0; x < sw; x++ {
			samples[y*sw+x] = sample{envDir((float64(x)+0.5)/float64(sw), (float64(y)+0.5)/float64(sh)), dw}
		}
	}
	out := &Env{W: w, H: h, Pix: make([]float32, w*h*3)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			n := envDir((float64(x)+0.5)/float64(w), (float64(y)+0.5)/float64(h))
			var c [3]float64
			for i, s := range samples {
				cos := n[0]*s.d[0] + n[1]*s.d[1] + n[2]*s.d[2]
				if cos <= 0 {
					continue
				}
				f := cos * s.w / math.Pi
				c[0] += src[i*3] * f
				c[1] += src[i*3+1] * f
				c[2] += src[i*3+2] * f
			}
			for i := 0; i < 3; i++ {
				out.Pix[(y*w+x)*3+i] = float32(c[i])
			}
		}
	}
	return out
}

// loadHDR reads a Radiance RGBE (.hdr) file.
func loadHDR(path string) (*Env, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	first := true
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("hdr: header: %w", err)
		}
		line = strings.TrimSpace(line)
		if first {
			if !strings.HasPrefix(line, "#?") {
				return nil, fmt.Errorf("hdr: not a Radiance file")
			}
			first = false
			continue
		}
		if line == "" {
			break
		}
	}
	res, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	var w, h int
	var ya, xa string
	if _, err := fmt.Sscanf(res, "%s %d %s %d", &ya, &h, &xa, &w); err != nil || ya != "-Y" || xa != "+X" {
		return nil, fmt.Errorf("hdr: unsupported orientation %q", strings.TrimSpace(res))
	}
	e := &Env{W: w, H: h, Pix: make([]float32, w*h*3)}
	line := make([]byte, w*4)
	for y := 0; y < h; y++ {
		if err := readHDRLine(r, line, w); err != nil {
			return nil, fmt.Errorf("hdr: line %d: %w", y, err)
		}
		for x := 0; x < w; x++ {
			p := line[x*4 : x*4+4]
			if p[3] == 0 {
				continue
			}
			s := math.Ldexp(1, int(p[3])-136)
			for c := 0; c < 3; c++ {
				e.Pix[(y*w+x)*3+c] = float32(float64(p[c]) * s)
			}
		}
	}
	e.findSun()
	return e, nil
}

func readHDRLine(r *bufio.Reader, out []byte, w int) error {
	head, err := r.Peek(4)
	if err != nil {
		return err
	}
	if w < 8 || w > 0x7fff || head[0] != 2 || head[1] != 2 || head[2]&0x80 != 0 {
		_, err := io.ReadFull(r, out) // flat
		return err
	}
	r.Discard(4)
	if int(head[2])<<8|int(head[3]) != w {
		return fmt.Errorf("bad scanline width")
	}
	for c := 0; c < 4; c++ {
		for x := 0; x < w; {
			n, err := r.ReadByte()
			if err != nil {
				return err
			}
			if n > 128 {
				v, err := r.ReadByte()
				if err != nil {
					return err
				}
				for k := 0; k < int(n)-128 && x < w; k++ {
					out[x*4+c] = v
					x++
				}
			} else {
				for k := 0; k < int(n) && x < w; k++ {
					v, err := r.ReadByte()
					if err != nil {
						return err
					}
					out[x*4+c] = v
					x++
				}
			}
		}
	}
	return nil
}
