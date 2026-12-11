// Package blend merges two PBR texture sets into one. The transition is
// driven by a segmentation of one of the maps; whole segments switch from
// set A to set B depending on their distance to a chosen corner. The final
// mixing runs on the GPU (OpenGL 3.3 core) with a CPU reference fallback.
package blend

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/Raildex/texture-tool/pbr"
	"github.com/Raildex/texture-tool/segment"
)

// Corner selects where set B starts to take over.
type Corner string

const (
	TopLeft     Corner = "top-left"
	TopRight    Corner = "top-right"
	BottomLeft  Corner = "bottom-left"
	BottomRight Corner = "bottom-right"
)

// Corners lists all corners in UI order.
var Corners = []Corner{TopLeft, TopRight, BottomLeft, BottomRight}

// ParseCorner accepts names like "top-left", "tl" or "topleft".
func ParseCorner(s string) (Corner, error) {
	s = strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(s))
	switch s {
	case "topleft", "tl":
		return TopLeft, nil
	case "topright", "tr":
		return TopRight, nil
	case "bottomleft", "bl":
		return BottomLeft, nil
	case "bottomright", "br":
		return BottomRight, nil
	}
	return "", fmt.Errorf("unknown corner %q", s)
}

// ParseCorners parses a comma separated list such as "tl,br".
func ParseCorners(s string) ([]Corner, error) {
	var out []Corner
	for _, part := range strings.Split(s, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		c, err := ParseCorner(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = appendUnique(out, c)
	}
	return out, nil
}

func appendUnique(cs []Corner, c Corner) []Corner {
	for _, x := range cs {
		if x == c {
			return cs
		}
	}
	return append(cs, c)
}

// Position returns the corner in normalised image coordinates (y down).
func (c Corner) Position() (x, y float64) {
	switch c {
	case TopRight:
		return 1, 0
	case BottomLeft:
		return 0, 1
	case BottomRight:
		return 1, 1
	}
	return 0, 0
}

// Segmentation selects the algorithm and the image it runs on.
type Segmentation struct {
	Method  segment.Method `json:"method"`
	Source  string         `json:"source"`  // "a" or "b": the set whose map is segmented
	Map     string         `json:"map"`     // albedo, roughness, normal, metallic, height
	Channel pbr.Channel    `json:"channel"` // luma, rgb, r, g, b, a
	Params  segment.Params `json:"params"`
}

// Transition controls how segments are assigned to set B.
type Transition struct {
	// Corners from which set B grows (one or more). A segment uses the
	// distance to the nearest selected corner.
	Corners []Corner `json:"corners"`
	// Coverage is how much of the (remapped) gradient set B takes, from the
	// corners outwards (0 = nothing, 0.5 = half, 1 = everything).
	Coverage float64 `json:"coverage"`
	// GradientStart remaps the gradient: the transition between bottom (0%)
	// and top (100%) only happens between GradientStart and 100%.
	GradientStart float64 `json:"gradientStart"`
	// Jitter randomises the per-segment threshold so the border is ragged.
	Jitter float64 `json:"jitter"`
	Seed   int64   `json:"seed"`
	// Invert swaps the roles: set A grows from the corner instead.
	Invert bool `json:"invert,omitempty"`
}

// Shadow makes the top set (B) cast a soft shadow onto the bottom set (A).
// The shadow is written into the ambient occlusion map of the result.
type Shadow struct {
	Strength float64 `json:"strength"` // 0 = off, 1 = fully occluded next to B
	Radius   float64 `json:"radius"`   // softness / reach in output pixels
	OffsetX  float64 `json:"offsetX"`  // shift in output pixels (+x = right)
	OffsetY  float64 `json:"offsetY"`  // shift in output pixels (+y = down)
}

// Output controls what is written and where.
type Output struct {
	Dir        string `json:"dir"`
	Prefix     string `json:"prefix"`
	Format     string `json:"format"`     // png or jpg (height is always 16 bit png when png)
	SaveMask   bool   `json:"saveMask"`   // also write the transition mask
	SaveLabels bool   `json:"saveLabels"` // also write a colourised segmentation
	SaveORMH   bool   `json:"saveORMH"`   // also write a packed AO/roughness/metallic/height map
}

// Job is a complete blend description. It is what the CLI reads from
// JSON and what the GUI writes before calling the engine.
type Job struct {
	A            pbr.SetSpec  `json:"a"`
	B            pbr.SetSpec  `json:"b"`
	Segmentation Segmentation `json:"segmentation"`
	Transition   Transition   `json:"transition"`
	// Radius in output pixels used to soften the segment borders.
	Radius float64 `json:"radius"`
	// HeightBlend > 0 lets the height maps decide the exact transition
	// (higher surface wins). The value is the blend depth in height units.
	HeightBlend float64 `json:"heightBlend"`
	// Shadow of the top set onto the bottom set (added to the AO map).
	Shadow Shadow `json:"shadow"`
	// Width/Height of the result; 0 = largest input size.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Scale resizes the output (and radius / segmentation work size) by a
	// factor; used for quick previews. 0 means 1.
	Scale float64 `json:"scale,omitempty"`
	// Tileable makes blurring and segmentation wrap around the borders.
	Tileable bool   `json:"tileable"`
	Backend  string `json:"backend"` // gpu or cpu
	Output   Output `json:"output"`
}

// DefaultJob returns a job with sensible defaults.
func DefaultJob() Job {
	return Job{
		A: pbr.NewSetSpec(),
		B: pbr.NewSetSpec(),
		Segmentation: Segmentation{
			Method:  segment.Felzenszwalb,
			Source:  "a",
			Map:     "height",
			Channel: pbr.ChanLuma,
			Params:  segment.DefaultParams(),
		},
		Transition: Transition{Corners: []Corner{TopLeft}, Coverage: 0.5, Jitter: 0.25, Seed: 1},
		Radius:     4,
		Shadow:     Shadow{Strength: 0, Radius: 8, OffsetX: 2, OffsetY: 3},
		Tileable:   true,
		Backend:    "gpu",
		Output:     Output{Dir: "out", Prefix: "blend", Format: "png"},
	}
}

// LoadJob reads a JSON job file on top of the defaults.
func LoadJob(path string) (Job, error) {
	j := DefaultJob()
	data, err := os.ReadFile(path)
	if err != nil {
		return j, err
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return j, fmt.Errorf("%s: %w", path, err)
	}
	return j, nil
}

// Save writes the job as indented JSON.
func (j Job) Save(path string) error {
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Validate checks enumerations and ranges.
func (j *Job) Validate() error {
	if _, err := segment.ParseMethod(string(j.Segmentation.Method)); err != nil {
		return err
	}
	if _, err := pbr.ParseMap(j.Segmentation.Map); err != nil {
		return err
	}
	if s := strings.ToLower(j.Segmentation.Source); s != "a" && s != "b" {
		return fmt.Errorf("segmentation source must be a or b, got %q", j.Segmentation.Source)
	}
	if len(j.Transition.Corners) == 0 {
		return fmt.Errorf("select at least one corner")
	}
	for _, c := range j.Transition.Corners {
		if _, err := ParseCorner(string(c)); err != nil {
			return err
		}
	}
	if j.Radius < 0 || j.Radius > 512 {
		return fmt.Errorf("radius must be within 0..512")
	}
	if j.Shadow.Radius < 0 || j.Shadow.Radius > 512 {
		return fmt.Errorf("shadow radius must be within 0..512")
	}
	if b := strings.ToLower(j.Backend); b != "" && b != "gpu" && b != "cpu" {
		return fmt.Errorf("backend must be gpu or cpu")
	}
	if math.IsNaN(j.Transition.Coverage) {
		return fmt.Errorf("invalid coverage")
	}
	if g := j.Transition.GradientStart; g < 0 || g >= 1 || math.IsNaN(g) {
		return fmt.Errorf("gradient start must be within 0..1 (exclusive)")
	}
	return nil
}
