package blend

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/Raildex/texture-tool/pbr"
	"github.com/Raildex/texture-tool/segment"
)

// Prepared holds everything the renderers need: the loaded sets, the
// output size, the segmentation and the per-segment B weight.
type Prepared struct {
	W, H      int
	Radius    float64 // blur radius in output pixels (job radius × scale)
	Shadow    Shadow  // shadow with radius and offset in output pixels
	A, B      *pbr.Set
	Labels    *segment.Labels
	SegValues []float32
}

// Result is the blended texture set plus the final transition mask.
type Result struct {
	Maps [pbr.NumMaps]*pbr.Image
	Mask *pbr.Image
}

// Normalize parses enum fields into their canonical spelling.
func (j *Job) Normalize() error {
	m, err := segment.ParseMethod(string(j.Segmentation.Method))
	if err != nil {
		return err
	}
	j.Segmentation.Method = m
	mp, err := pbr.ParseMap(j.Segmentation.Map)
	if err != nil {
		return err
	}
	j.Segmentation.Map = mp.String()
	var cs []Corner
	for _, c := range j.Transition.Corners {
		pc, err := ParseCorner(string(c))
		if err != nil {
			return err
		}
		cs = appendUnique(cs, pc)
	}
	j.Transition.Corners = cs
	j.Segmentation.Source = strings.ToLower(j.Segmentation.Source)
	j.Backend = strings.ToLower(j.Backend)
	if j.Output.Format == "" {
		j.Output.Format = "png"
	}
	return j.Validate()
}

// LoadSets loads both texture sets and resolves the output size.
func LoadSets(j *Job) (a, b *pbr.Set, w, h int, err error) {
	if a, err = j.A.Load(); err != nil {
		return nil, nil, 0, 0, fmt.Errorf("set A: %w", err)
	}
	if b, err = j.B.Load(); err != nil {
		return nil, nil, 0, 0, fmt.Errorf("set B: %w", err)
	}
	w, h = j.Width, j.Height
	if w <= 0 || h <= 0 {
		aw, ah := a.Size()
		bw, bh := b.Size()
		w, h = aw, ah
		if bw*bh > w*h {
			w, h = bw, bh
		}
		if j.Width > 0 && h > 0 { // only width given: keep aspect
			h, w = int(math.Round(float64(h)*float64(j.Width)/float64(w))), j.Width
		} else if j.Height > 0 && w > 0 {
			w, h = int(math.Round(float64(w)*float64(j.Height)/float64(h))), j.Height
		}
	}
	if w <= 0 || h <= 0 {
		w, h = 1024, 1024
	}
	if s := j.Scale; s > 0 && s != 1 {
		w = max(1, int(math.Round(float64(w)*s)))
		h = max(1, int(math.Round(float64(h)*s)))
	}
	return a, b, w, h, nil
}

// Segment runs the configured segmentation on the chosen source map,
// resampled to w×h.
func Segment(j *Job, a, b *pbr.Set, w, h int) (*segment.Labels, error) {
	src := a
	if j.Segmentation.Source == "b" {
		src = b
	}
	mp, err := pbr.ParseMap(j.Segmentation.Map)
	if err != nil {
		return nil, err
	}
	if src.Maps[mp] == nil {
		return nil, fmt.Errorf("set %s has no %s map to segment (only defaults)", strings.ToUpper(j.Segmentation.Source), mp)
	}
	img := src.Resolved(mp, w, h, j.Tileable)
	feat, dims, err := img.Features(j.Segmentation.Channel)
	if err != nil {
		return nil, err
	}
	p := j.Segmentation.Params
	p.Wrap = j.Tileable
	if s := j.Scale; s > 0 && s < 1 && p.WorkSize > 0 {
		p.WorkSize = max(16, int(float64(p.WorkSize)*s))
	}
	return segment.Run(j.Segmentation.Method, &segment.Field{W: w, H: h, Dims: dims, F: feat}, p)
}

// Prepare loads, segments and computes the per-segment weights.
func Prepare(j *Job) (*Prepared, error) {
	if err := j.Normalize(); err != nil {
		return nil, err
	}
	a, b, w, h, err := LoadSets(j)
	if err != nil {
		return nil, err
	}
	labels, err := Segment(j, a, b, w, h)
	if err != nil {
		return nil, err
	}
	return &Prepared{
		W: w, H: h, A: a, B: b,
		Radius:    j.Radius * scaleOr1(j.Scale),
		Shadow:    scaledShadow(j.Shadow, scaleOr1(j.Scale)),
		Labels:    labels,
		SegValues: SegmentValues(labels, j.Transition, j.Tileable),
	}, nil
}

func scaledShadow(s Shadow, k float64) Shadow {
	s.Radius *= k
	s.OffsetX *= k
	s.OffsetY *= k
	return s
}

func scaleOr1(s float64) float64 {
	if s <= 0 {
		return 1
	}
	return s
}

// SegmentValues assigns every segment a weight (1 = set B, 0 = set A).
// A segment belongs to B when its centroid's distance to the nearest
// selected corner, normalised by the image diagonal and randomly jittered,
// is below Coverage.
func SegmentValues(l *segment.Labels, t Transition, wrap bool) []float32 {
	diag := math.Hypot(float64(l.W), float64(l.H))
	vals := make([]float32, l.N)
	for i, c := range l.Centroids(wrap) {
		d := math.Inf(1)
		for _, corner := range t.Corners {
			cx, cy := corner.Position()
			d = math.Min(d, math.Hypot(c[0]-cx*float64(l.W), c[1]-cy*float64(l.H))/diag)
		}
		if len(t.Corners) == 0 {
			d = 1
		}
		d += t.Jitter * (hash01(t.Seed, i) - 0.5)
		if d < t.Coverage {
			vals[i] = 1
		}
		if t.Invert {
			vals[i] = 1 - vals[i]
		}
	}
	return vals
}

// hash01 returns a deterministic pseudo random number in [0,1).
func hash01(seed int64, i int) float64 {
	x := uint64(seed)*0x9E3779B97F4A7C15 ^ uint64(i+1)*0xBF58476D1CE4E5B9
	x ^= x >> 30
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 27
	x *= 0x94D049BB133111EB
	x ^= x >> 31
	return float64(x>>11) / float64(1<<53)
}

// Run executes the whole pipeline with the configured backend.
// The GPU backend must be called from the main OS thread.
func Run(j *Job) (*Result, *Prepared, error) {
	p, err := Prepare(j)
	if err != nil {
		return nil, nil, err
	}
	var r *Result
	if j.Backend == "cpu" {
		r = RenderCPU(p, j)
	} else {
		r, err = RenderGPU(p, j)
		if err != nil {
			return nil, p, fmt.Errorf("gpu: %w (use the cpu backend as fallback)", err)
		}
	}
	return r, p, nil
}

// LabelsImage renders labels with random colours for previews.
func LabelsImage(l *segment.Labels) *pbr.Image {
	img := pbr.NewImage(l.W, l.H)
	for i, v := range l.L {
		img.Pix[i*4] = float32(0.25 + 0.75*hash01(11, int(v)))
		img.Pix[i*4+1] = float32(0.25 + 0.75*hash01(23, int(v)))
		img.Pix[i*4+2] = float32(0.25 + 0.75*hash01(37, int(v)))
		img.Pix[i*4+3] = 1
	}
	return img
}

// Save writes the result maps; it returns the written paths by name.
func Save(r *Result, p *Prepared, o Output) (map[string]string, error) {
	ext := "." + strings.TrimPrefix(strings.ToLower(o.Format), ".")
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	name := func(s string) string {
		if o.Prefix == "" {
			return filepath.Join(o.Dir, s+ext)
		}
		return filepath.Join(o.Dir, o.Prefix+"_"+s+ext)
	}
	out := map[string]string{}
	write := func(key string, img *pbr.Image, so pbr.SaveOptions) error {
		path := name(key)
		if so.Bits16 && ext != ".png" {
			so.Bits16 = false
		}
		if err := img.Save(path, so); err != nil {
			return err
		}
		out[key] = path
		return nil
	}
	for _, m := range pbr.Maps {
		so := pbr.SaveOptions{}
		switch m {
		case pbr.Roughness, pbr.Metallic, pbr.AO:
			so.Gray = true
		case pbr.Height:
			so.Gray, so.Bits16 = true, true
		case pbr.Normal:
			so.NoAlpha = true
		}
		if err := write(m.String(), r.Maps[m], so); err != nil {
			return out, err
		}
	}
	if o.SaveORMH {
		packed := pbr.PackORMH(r.Maps[pbr.AO], r.Maps[pbr.Roughness], r.Maps[pbr.Metallic], r.Maps[pbr.Height])
		// always PNG: the height lives in the alpha channel
		path := strings.TrimSuffix(name("ormh"), ext) + ".png"
		if err := packed.Save(path, pbr.SaveOptions{Bits16: true}); err != nil {
			return out, err
		}
		out["ormh"] = path
	}
	if o.SaveMask && r.Mask != nil {
		if err := write("mask", r.Mask, pbr.SaveOptions{Gray: true}); err != nil {
			return out, err
		}
	}
	if o.SaveLabels && p != nil && p.Labels != nil {
		if err := write("segments", LabelsImage(p.Labels), pbr.SaveOptions{NoAlpha: true}); err != nil {
			return out, err
		}
	}
	return out, nil
}
