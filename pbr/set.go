package pbr

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Map identifies one texture of a PBR set.
type Map int

const (
	Albedo Map = iota
	Roughness
	Normal
	Metallic
	Height
	NumMaps
)

// Maps lists all maps in canonical order.
var Maps = []Map{Albedo, Roughness, Normal, Metallic, Height}

var mapNames = [NumMaps]string{"albedo", "roughness", "normal", "metallic", "height"}

func (m Map) String() string {
	if m < 0 || m >= NumMaps {
		return fmt.Sprintf("map(%d)", int(m))
	}
	return mapNames[m]
}

// ParseMap parses a map name (aliases such as "diffuse" or "metalness" are accepted).
func ParseMap(s string) (Map, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for m, al := range mapAliases {
		for _, a := range al {
			if s == a {
				return Map(m), nil
			}
		}
	}
	return 0, fmt.Errorf("unknown map %q (want albedo, roughness, normal, metallic or height)", s)
}

// Filename tokens used to detect maps in a directory and to parse names.
var mapAliases = [NumMaps][]string{
	{"albedo", "diffuse", "basecolor", "base_color", "basecolour", "color", "colour", "col", "diff", "alb"},
	{"roughness", "rough", "rgh"},
	{"normal", "normalgl", "normal_gl", "normaldx", "normal_dx", "nrm", "nor", "norm"},
	{"metallic", "metalness", "metal", "mtl", "met"},
	{"height", "displacement", "disp", "bump", "depth", "hgt"},
}

// Defaults are the constant values used when a map is not supplied.
type Defaults struct {
	Albedo    [3]float32 `json:"albedo"`
	Roughness float32    `json:"roughness"`
	Normal    [3]float32 `json:"normal"` // encoded tangent space normal (0.5,0.5,1 = flat)
	Metallic  float32    `json:"metallic"`
	Height    float32    `json:"height"`
}

// DefaultDefaults returns sensible placeholder values.
func DefaultDefaults() Defaults {
	return Defaults{
		Albedo:    [3]float32{0.5, 0.5, 0.5},
		Roughness: 0.5,
		Normal:    [3]float32{0.5, 0.5, 1},
		Metallic:  0,
		Height:    0.5,
	}
}

// Value returns the default as an RGBA value for the given map.
func (d Defaults) Value(m Map) [4]float32 {
	switch m {
	case Albedo:
		return [4]float32{d.Albedo[0], d.Albedo[1], d.Albedo[2], 1}
	case Roughness:
		return [4]float32{d.Roughness, d.Roughness, d.Roughness, 1}
	case Normal:
		return [4]float32{d.Normal[0], d.Normal[1], d.Normal[2], 1}
	case Metallic:
		return [4]float32{d.Metallic, d.Metallic, d.Metallic, 1}
	default:
		return [4]float32{d.Height, d.Height, d.Height, 1}
	}
}

// SetSpec describes where the maps of a texture set come from.
// Explicit paths win over files detected in Dir.
type SetSpec struct {
	Dir       string   `json:"dir,omitempty"`
	Albedo    string   `json:"albedo,omitempty"`
	Roughness string   `json:"roughness,omitempty"`
	Normal    string   `json:"normal,omitempty"`
	Metallic  string   `json:"metallic,omitempty"`
	Height    string   `json:"height,omitempty"`
	Defaults  Defaults `json:"defaults"`
}

// NewSetSpec returns an empty spec with default placeholder values.
func NewSetSpec() SetSpec { return SetSpec{Defaults: DefaultDefaults()} }

// Path returns the explicit path for a map.
func (s *SetSpec) Path(m Map) *string {
	switch m {
	case Albedo:
		return &s.Albedo
	case Roughness:
		return &s.Roughness
	case Normal:
		return &s.Normal
	case Metallic:
		return &s.Metallic
	default:
		return &s.Height
	}
}

// Resolve returns the final path of every map ("" when missing).
func (s SetSpec) Resolve() ([NumMaps]string, error) {
	var out [NumMaps]string
	if s.Dir != "" {
		found, err := DetectDir(s.Dir)
		if err != nil {
			return out, err
		}
		out = found
	}
	for _, m := range Maps {
		if p := *s.Path(m); p != "" {
			out[m] = p
		}
	}
	return out, nil
}

// DetectDir scans a directory for image files whose names contain map tokens.
func DetectDir(dir string) ([NumMaps]string, error) {
	var out [NumMaps]string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && isImageExt(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, m := range Maps {
		best, bestRank := "", 1<<30
		for _, n := range names {
			toks := tokens(n)
			for rank, alias := range mapAliases[m] {
				for _, t := range toks {
					if t == alias && rank < bestRank {
						best, bestRank = n, rank
					}
				}
			}
		}
		if best != "" {
			out[m] = filepath.Join(dir, best)
		}
	}
	return out, nil
}

func tokens(name string) []string {
	name = strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
	f := strings.FieldsFunc(name, func(r rune) bool {
		return r == '_' || r == '-' || r == ' ' || r == '.'
	})
	// also allow compound tokens like "normal_gl"
	n := len(f)
	for i := 0; i+1 < n; i++ {
		f = append(f, f[i]+"_"+f[i+1])
	}
	return f
}

func isImageExt(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".png", ".jpg", ".jpeg", ".tif", ".tiff", ".bmp", ".gif", ".webp":
		return true
	}
	return false
}

// Set is a loaded texture set. Missing maps are nil and replaced by Defaults.
type Set struct {
	Maps     [NumMaps]*Image
	Paths    [NumMaps]string
	Defaults Defaults
}

// Load resolves and loads all maps of the spec.
func (s SetSpec) Load() (*Set, error) {
	paths, err := s.Resolve()
	if err != nil {
		return nil, err
	}
	set := &Set{Paths: paths, Defaults: s.Defaults}
	for _, m := range Maps {
		if paths[m] == "" {
			continue
		}
		img, err := Load(paths[m])
		if err != nil {
			return nil, fmt.Errorf("%s map: %w", m, err)
		}
		set.Maps[m] = img
	}
	return set, nil
}

// Size returns the largest map size of the set (0,0 if it has no maps).
func (s *Set) Size() (w, h int) {
	for _, m := range s.Maps {
		if m != nil && m.W*m.H > w*h {
			w, h = m.W, m.H
		}
	}
	return
}

// Resolved returns the map resampled to w×h, or a constant image of the default.
func (s *Set) Resolved(m Map, w, h int, wrap bool) *Image {
	if img := s.Maps[m]; img != nil {
		return img.Resize(w, h, wrap)
	}
	img := NewImage(w, h)
	v := s.Defaults.Value(m)
	for i := 0; i < w*h; i++ {
		copy(img.Pix[i*4:i*4+4], v[:])
	}
	return img
}
