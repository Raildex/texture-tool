// Package cli implements the command line front end. It only wires flags
// into a blend.Job; all work is done by the blend package.
package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Raildex/texture-tool/blend"
	"github.com/Raildex/texture-tool/pbr"
	"github.com/Raildex/texture-tool/render3d"
)

// Usage is the top level help text.
const Usage = `texture-tool: blend two PBR texture sets along a segmentation

Commands:
  gui [job.json]   start the graphical interface (default)
  blend [flags]    blend two sets and write the result
  segment [flags]  only run the segmentation and write a preview
  detect DIR       list the maps detected in a directory
  render [flags]   render a 3D PBR preview (cube or plane) of a texture set

Run "texture-tool blend -h" for all flags. A JSON job (as written by
-write-job or the GUI) can be loaded with -job; flags override it.

Example:
  texture-tool blend -a stones/ -b moss/ -method brick -map height \
      -corners tl,br -coverage 0.45 -radius 6 -shadow 0.6 -out result/
`

// Blend runs the "blend" command.
func Blend(args []string) error {
	j, _, opts, err := parse("blend", args)
	if err != nil {
		return err
	}
	if opts.writeJob != "" {
		if err := j.Save(opts.writeJob); err != nil {
			return err
		}
		logf(opts.quiet, "wrote job %s", opts.writeJob)
		if opts.onlyJob {
			return nil
		}
	}
	t0 := time.Now()
	p, err := blend.Prepare(&j)
	if err != nil {
		return err
	}
	logf(opts.quiet, "size %dx%d, %s produced %d segments (%.2fs)",
		p.W, p.H, j.Segmentation.Method.Description(), p.Labels.N, time.Since(t0).Seconds())
	t1 := time.Now()
	var r *blend.Result
	if j.Backend == "cpu" {
		r = blend.RenderCPU(p, &j)
	} else {
		r, err = blend.RenderGPU(p, &j)
		if err != nil {
			return fmt.Errorf("gpu: %w (try -backend cpu)", err)
		}
	}
	logf(opts.quiet, "blended on %s (%.2fs)", strings.ToUpper(orDefault(j.Backend, "gpu")), time.Since(t1).Seconds())
	files, err := blend.Save(r, p, j.Output)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		logf(opts.quiet, "  %-9s %s", k, files[k])
	}
	return nil
}

// Segment runs only the segmentation and writes a colourised label image.
func Segment(args []string) error {
	j, _, opts, err := parse("segment", args)
	if err != nil {
		return err
	}
	p, err := blend.Prepare(&j)
	if err != nil {
		return err
	}
	o := j.Output
	path := o.Dir + string(os.PathSeparator) + strings.TrimPrefix(o.Prefix+"_segments.png", "_")
	if err := blend.LabelsImage(p.Labels).Save(path, pbr.SaveOptions{NoAlpha: true}); err != nil {
		return err
	}
	logf(opts.quiet, "%d segments -> %s", p.Labels.N, path)
	return nil
}

// Detect prints the maps found in a directory.
func Detect(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: texture-tool detect DIR")
	}
	spec := pbr.NewSetSpec()
	spec.Dir = args[0]
	found, ormh, err := spec.Resolve()
	if err != nil {
		return err
	}
	for _, m := range pbr.Maps {
		v := found[m]
		if v == "" && ormh != "" && (m == pbr.AO || m == pbr.Roughness || m == pbr.Metallic || m == pbr.Height) {
			v = ormh + " (packed)"
		}
		if v == "" {
			v = "(missing: default value is used)"
		}
		fmt.Printf("%-10s %s\n", m, v)
	}
	return nil
}

// Render draws a 3D PBR preview of a texture set to an image file.
func Render(args []string) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	spec := pbr.NewSetSpec()
	v := render3d.DefaultView()
	fs.StringVar(&spec.Dir, "dir", "", "folder of the texture set (e.g. a blend output folder)")
	for _, m := range pbr.Maps {
		fs.StringVar(spec.Path(m), m.String(), "", m.String()+" map")
	}
	fs.StringVar(&spec.ORMH, "ormh", "", "packed ORMH map")
	env := fs.String("env", "sky", "environment: "+strings.Join(render3d.EnvPresets, ", ")+" or an image/.hdr file")
	out := fs.String("o", "preview.png", "output image")
	fs.StringVar(&v.Mesh, "mesh", v.Mesh, "cube or plane")
	fs.IntVar(&v.Width, "w", v.Width, "width")
	fs.IntVar(&v.Height, "h", v.Height, "height")
	fs.Float64Var(&v.Yaw, "yaw", v.Yaw, "camera yaw in degrees")
	fs.Float64Var(&v.Pitch, "pitch", v.Pitch, "camera pitch in degrees")
	fs.Float64Var(&v.Distance, "distance", v.Distance, "camera distance")
	fs.Float64Var(&v.EnvRotation, "env-rotation", v.EnvRotation, "environment rotation in degrees")
	fs.Float64Var(&v.EnvIntensity, "env-intensity", v.EnvIntensity, "environment light intensity")
	fs.Float64Var(&v.Exposure, "exposure", v.Exposure, "exposure")
	fs.Float64Var(&v.Sun, "sun", v.Sun, "sun light strength (0 = off)")
	fs.Float64Var(&v.Tiling, "tiling", v.Tiling, "texture repeats per face")
	fs.Float64Var(&v.HeightScale, "parallax", v.HeightScale, "parallax depth from the height map (0 = off)")
	fs.BoolVar(&v.FlipGreen, "directx", v.FlipGreen, "normal maps are DirectX style (green down)")
	fs.BoolVar(&v.Background, "background", v.Background, "draw the environment as background")
	fs.Float64Var(&v.BackgroundBlur, "background-blur", v.BackgroundBlur, "background blur 0..1")
	if err := fs.Parse(args); err != nil {
		return err
	}
	r, err := render3d.NewRenderer()
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.LoadSet(spec); err != nil {
		return err
	}
	e, err := render3d.LoadEnv(*env)
	if err != nil {
		return err
	}
	r.SetEnv(e)
	img, err := r.Render(v)
	if err != nil {
		return err
	}
	return pbr.FromImage(img).Save(*out, pbr.SaveOptions{NoAlpha: true})
}

type options struct {
	writeJob string
	onlyJob  bool
	quiet    bool
}

func logf(quiet bool, format string, a ...any) {
	if !quiet {
		fmt.Printf(format+"\n", a...)
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// parse builds the job: defaults, then the -job file, then flags.
func parse(name string, args []string) (blend.Job, *flag.FlagSet, options, error) {
	j := blend.DefaultJob()
	for i, a := range args {
		a = strings.TrimLeft(a, "-")
		var path string
		if strings.HasPrefix(a, "job=") {
			path = strings.TrimPrefix(a, "job=")
		} else if a == "job" && i+1 < len(args) {
			path = args[i+1]
		}
		if path != "" {
			var err error
			if j, err = blend.LoadJob(path); err != nil {
				return j, nil, options{}, err
			}
		}
	}

	var o options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.String("job", "", "load a JSON job file (flags given as well override it)")
	fs.StringVar(&o.writeJob, "write-job", "", "write the effective job as JSON to this file")
	fs.BoolVar(&o.onlyJob, "only-write-job", false, "with -write-job: do not blend")
	fs.BoolVar(&o.quiet, "q", false, "quiet")

	for _, s := range []struct {
		key  string
		spec *pbr.SetSpec
	}{{"a", &j.A}, {"b", &j.B}} {
		up := strings.ToUpper(s.key)
		fs.StringVar(&s.spec.Dir, s.key, s.spec.Dir, "directory of set "+up+" (maps detected by file name)")
		for _, m := range pbr.Maps {
			fs.StringVar(s.spec.Path(m), s.key+"-"+m.String(), *s.spec.Path(m), fmt.Sprintf("%s map of set %s (overrides the directory)", m, up))
		}
		fs.StringVar(&s.spec.ORMH, s.key+"-ormh", s.spec.ORMH, "packed map of set "+up+": R=AO, G=roughness, B=metallic, A=height (separate maps win)")
		d := &s.spec.Defaults
		fs.Var((*vec3)(&d.Albedo), s.key+"-default-albedo", "albedo r,g,b used when set "+up+" has no albedo map")
		fs.Var((*float32Value)(&d.Roughness), s.key+"-default-roughness", "roughness used when missing")
		fs.Var((*vec3)(&d.Normal), s.key+"-default-normal", "encoded normal r,g,b used when missing")
		fs.Var((*float32Value)(&d.Metallic), s.key+"-default-metallic", "metallic used when missing")
		fs.Var((*float32Value)(&d.Height), s.key+"-default-height", "height used when missing")
		fs.Var((*float32Value)(&d.AO), s.key+"-default-ao", "ambient occlusion used when missing")
	}

	sg := &j.Segmentation
	fs.StringVar((*string)(&sg.Method), "method", string(sg.Method), "segmentation: felzenszwalb, slic, quickshift, watershed, brick, grid")
	fs.StringVar(&sg.Source, "source", sg.Source, "set whose map is segmented: a or b")
	fs.StringVar(&sg.Map, "map", sg.Map, "map to segment: albedo, roughness, normal, metallic, height")
	fs.StringVar((*string)(&sg.Channel), "channel", string(sg.Channel), "channel of the map: luma, rgb, r, g, b, a")
	sp := &sg.Params
	fs.IntVar(&sp.WorkSize, "seg-work-size", sp.WorkSize, "segment at most at this resolution (0 = full)")
	fs.Float64Var(&sp.Sigma, "seg-sigma", sp.Sigma, "pre-smoothing sigma")
	fs.Float64Var(&sp.Scale, "seg-scale", sp.Scale, "felzenszwalb: scale (larger = bigger segments)")
	fs.IntVar(&sp.MinSize, "seg-min-size", sp.MinSize, "felzenszwalb/quickshift: minimum segment size in pixels")
	fs.IntVar(&sp.Segments, "seg-segments", sp.Segments, "slic/watershed: approximate number of segments")
	fs.Float64Var(&sp.Compactness, "seg-compactness", sp.Compactness, "slic/watershed: compactness")
	fs.IntVar(&sp.Iterations, "seg-iterations", sp.Iterations, "slic: iterations")
	fs.Float64Var(&sp.KernelSize, "seg-kernel", sp.KernelSize, "quickshift: kernel size")
	fs.Float64Var(&sp.MaxDist, "seg-max-dist", sp.MaxDist, "quickshift: maximum link distance")
	fs.Float64Var(&sp.Ratio, "seg-ratio", sp.Ratio, "quickshift: colour/space ratio")
	fs.IntVar(&sp.Rows, "seg-rows", sp.Rows, "brick/grid: number of rows (0 = auto)")
	fs.IntVar(&sp.Cols, "seg-cols", sp.Cols, "brick/grid: number of columns (0 = auto)")
	fs.IntVar(&sp.MinRows, "seg-min-rows", sp.MinRows, "brick/grid: auto search minimum rows")
	fs.IntVar(&sp.MaxRows, "seg-max-rows", sp.MaxRows, "brick/grid: auto search maximum rows")
	fs.IntVar(&sp.MinCols, "seg-min-cols", sp.MinCols, "brick/grid: auto search minimum columns")
	fs.IntVar(&sp.MaxCols, "seg-max-cols", sp.MaxCols, "brick/grid: auto search maximum columns")

	t := &j.Transition
	fs.Var((*cornersValue)(&t.Corners), "corners", "corners where set B starts, comma separated: tl,tr,bl,br")
	fs.Float64Var(&t.Coverage, "coverage", t.Coverage, "share of the gradient taken by set B, from the corners outwards (0..1)")
	fs.Float64Var(&t.GradientStart, "gradient-start", t.GradientStart, "remap the gradient so the transition only happens between this value and 100% (0..0.99)")
	fs.Float64Var(&t.Jitter, "jitter", t.Jitter, "random variation of the per-segment threshold")
	fs.Int64Var(&t.Seed, "seed", t.Seed, "random seed")
	fs.BoolVar(&t.Invert, "invert", t.Invert, "swap the roles of A and B in the transition")

	fs.Float64Var(&j.Radius, "radius", j.Radius, "softening radius of segment borders in pixels")
	fs.Float64Var(&j.Shadow.Strength, "shadow", j.Shadow.Strength, "shadow of set B onto set A, added to the AO map (0 = off, 1 = full)")
	fs.Float64Var(&j.Shadow.Radius, "shadow-radius", j.Shadow.Radius, "shadow softness/reach in pixels")
	fs.Float64Var(&j.Shadow.OffsetX, "shadow-x", j.Shadow.OffsetX, "shadow offset in pixels (+ = right)")
	fs.Float64Var(&j.Shadow.OffsetY, "shadow-y", j.Shadow.OffsetY, "shadow offset in pixels (+ = down)")
	fs.Float64Var(&j.HeightBlend, "height-blend", j.HeightBlend, "height based blend depth (0 = off, e.g. 0.2)")
	fs.Float64Var(&j.Scale, "scale", j.Scale, "scale the output size and radius (e.g. 0.25 for a quick preview)")
	fs.Var(&sizeValue{&j.Width, &j.Height}, "size", "output size WxH (default: largest input)")
	fs.BoolVar(&j.Tileable, "tileable", j.Tileable, "treat textures as tileable (wrap borders)")
	fs.StringVar(&j.Backend, "backend", j.Backend, "gpu (OpenGL) or cpu")
	fs.StringVar(&j.Output.Dir, "out", j.Output.Dir, "output directory")
	fs.StringVar(&j.Output.Prefix, "prefix", j.Output.Prefix, "output file name prefix")
	fs.StringVar(&j.Output.Format, "format", j.Output.Format, "output format: png or jpg")
	fs.BoolVar(&j.Output.SaveMask, "mask", j.Output.SaveMask, "also write the transition mask")
	fs.BoolVar(&j.Output.SaveORMH, "ormh", j.Output.SaveORMH, "also write a packed ORMH map (R=AO, G=roughness, B=metallic, A=height)")
	fs.BoolVar(&j.Output.SaveLabels, "labels", j.Output.SaveLabels, "also write the colourised segmentation")

	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(os.Stdout)
			fmt.Fprintf(os.Stdout, "Usage: texture-tool %s [flags]\n\n", name)
			fs.PrintDefaults()
			os.Exit(0)
		}
		return j, fs, o, err
	}
	if fs.NArg() > 0 {
		return j, fs, o, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return j, fs, o, j.Normalize()
}

type float32Value float32

func (v *float32Value) String() string { return strconv.FormatFloat(float64(*v), 'g', -1, 32) }
func (v *float32Value) Set(s string) error {
	f, err := strconv.ParseFloat(s, 32)
	*v = float32Value(f)
	return err
}

type vec3 [3]float32

func (v *vec3) String() string { return fmt.Sprintf("%g,%g,%g", v[0], v[1], v[2]) }
func (v *vec3) Set(s string) error {
	parts := strings.Split(s, ",")
	if len(parts) == 1 { // grey value
		parts = []string{parts[0], parts[0], parts[0]}
	}
	if len(parts) != 3 {
		return fmt.Errorf("want r,g,b")
	}
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return err
		}
		v[i] = float32(f)
	}
	return nil
}

type cornersValue []blend.Corner

func (v *cornersValue) String() string {
	s := make([]string, len(*v))
	for i, c := range *v {
		s[i] = string(c)
	}
	return strings.Join(s, ",")
}
func (v *cornersValue) Set(s string) error {
	cs, err := blend.ParseCorners(s)
	*v = cs
	return err
}

type sizeValue struct{ w, h *int }

func (v *sizeValue) String() string {
	if v.w == nil {
		return ""
	}
	return fmt.Sprintf("%dx%d", *v.w, *v.h)
}
func (v *sizeValue) Set(s string) error {
	if _, err := fmt.Sscanf(strings.ToLower(s), "%dx%d", v.w, v.h); err != nil {
		n, err2 := strconv.Atoi(s)
		if err2 != nil {
			return fmt.Errorf("want WxH")
		}
		*v.w, *v.h = n, n
	}
	return nil
}
