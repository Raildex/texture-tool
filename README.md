# texture-tool

Blend two PBR texture sets (albedo, roughness, normal, metallic, height,
ambient occlusion) into one. Set A is the bottom layer and set B is the top
layer, which grows into set A from one or more corners. The transition follows
a segmentation of one of the maps, so whole bricks, stones or tiles switch over
instead of a plain gradient. A radius softens the segment borders. You can also
let the height maps decide which surface wins inside the transition. Set B can
also cast a soft shadow onto set A, which is added to the AO map.

Inputs can be PNG, JPEG, TGA (raw or RLE), TIFF, BMP, GIF or WebP.

The blending runs on the GPU (OpenGL 3.3 core shaders). A CPU reference
backend gives the same result. A Fyne GUI and a CLI both drive the same engine.

## Build

Requires Go 1.26+ and a C compiler (cgo is used for OpenGL/GLFW).

| OS | Extra packages |
|----|----------------|
| Debian/Ubuntu | `sudo apt install gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev` |
| Fedora | `sudo dnf install gcc libXcursor-devel libXrandr-devel mesa-libGL-devel libXi-devel libXinerama-devel libXxf86vm-devel wayland-devel libxkbcommon-devel` |
| macOS | Xcode command line tools |
| Windows | a MinGW-w64 gcc (e.g. MSYS2 or TDM-GCC) on `PATH` |

```sh
go build -o texture-tool ./cmd/texture-tool
```

## GUI

```sh
./texture-tool              # or: ./texture-tool gui [job.json]
```

* **Texture sets**: pick a folder per set (maps are detected by file name:
  `albedo/diffuse/basecolor/color`, `roughness/rough`, `normal/nrm/nor`,
  `metallic/metalness/metal`, `height/displacement/disp/bump`,
  `ao/occlusion/ambientocclusion`, `ormh`). You can also set or override each
  map individually. A missing map uses the default value you set below the map
  list, e.g. metallic = 0.
* **ORMH packed texture**: R = AO, G = roughness, B = metallic, A = height. It
  fills whichever of those four maps has no separate file.
* **Segmentation**: the method, which set and map to segment, the channel
  (luminance, RGB, R, G, B, A) and the method's parameters.
* **Transition**: the corners (any combination), coverage, gradient start, jitter, seed,
  radius, height blend, shadow (strength, radius, offset), invert and tileable.
* **Preview segmentation** runs only the segmentation, on the CPU, and shows
  the segments and the soft mask. **Preview blend** renders on the GPU at the
  chosen preview size. **Export** writes the full-size maps.
* **Save job / Load job** store all settings as JSON. The CLI reads the same
  file.
* **3D tab**: a PBR preview of the blend result (or of set A or set B) on a cube
  or a plane. Drag to orbit and scroll to zoom. The environment is a built-in
  preset (sky, studio, sunset, night) or your own equirectangular `.hdr`, PNG
  or JPEG. You can set the environment's rotation and intensity, exposure, a sun
  light, tiling, parallax depth from the height map, DirectX normal maps, and
  the background and its blur. The view refreshes after every "Preview blend".

## CLI

```sh
# blend, auto-detecting maps in two folders
./texture-tool blend -a stones/ -b moss/ -method brick -map height \
    -corners tl,br -coverage 0.45 -jitter 0.2 -radius 6 -height-blend 0.2 \
    -out result/ -mask -labels

# individual maps, a packed ORMH texture and defaults for missing ones
./texture-tool blend -a-albedo a_col.tga -a-ormh a_ormh.png -a-default-metallic 0 \
    -b ground/ -b-default-roughness 0.8 -b-default-ao 1 -method slic -seg-segments 300 -out result/

# set B casts a shadow onto set A (written into the AO map)
./texture-tool blend -a bricks/ -b moss/ -shadow 0.7 -shadow-radius 10 -shadow-x 3 -shadow-y 5 -out result/

# save the settings as a job, then reuse it and override some flags
./texture-tool blend ... -write-job job.json -only-write-job
./texture-tool blend -job job.json -corners bl -seed 7

./texture-tool segment -job job.json     # only the segmentation preview
./texture-tool detect stones/            # show which maps were detected
./texture-tool render -dir result/ -mesh cube -env studio -o cube.png   # 3D PBR preview image
./texture-tool blend -h                  # all flags
```

Output: `<prefix>_albedo.png`, `_roughness.png`, `_normal.png`, `_metallic.png`,
`_height.png` (16-bit) and `_ao.png`. With `-ormh` it also writes a packed
`_ormh.png` (16-bit, always PNG because height is in alpha). With `-mask` and
`-labels` it also writes `_mask.png` and `_segments.png`.

**Headless servers:** the GPU backend opens a hidden GLFW window, so it needs a
display. Run it with `xvfb-run ./texture-tool blend ...`, or use `-backend cpu`.

## Segmentation methods

| Method | Key parameters |
|--------|----------------|
| `felzenszwalb` – Felzenszwalb-Huttenlocher graph segmentation | `-seg-scale`, `-seg-sigma`, `-seg-min-size` |
| `slic` – Simple Linear Iterative Clustering | `-seg-segments`, `-seg-compactness`, `-seg-iterations` |
| `quickshift` – Quick shift mode seeking | `-seg-kernel`, `-seg-max-dist`, `-seg-ratio` |
| `watershed` – marker-based watershed on the gradient | `-seg-segments` (markers), `-seg-compactness` |
| `brick` – fits a staggered brick pattern to the joints | `-seg-rows`, `-seg-cols` (0 = auto), `-seg-min/max-rows/cols` |
| `grid` – fits a regular grid to the joints | same as brick |

Brick and grid fit look for rows and columns whose joints (mortar lines, tile
gaps) line up with edges in the image. Brick fit gives every row its own
horizontal offset. `-seg-work-size` (default 512) sets the resolution the
segmentation runs at. The labels are then scaled back up.

## How the transition works

1. The chosen map is segmented.
2. A gradient runs from 100% on the selected corners to 0% at the point
   farthest from them. When two adjacent corners are selected, their whole
   edge counts as 100%, so top-left + top-right covers the entire top.
   `gradient-start` remaps the gradient so the transition only happens
   between that value and 100%. Below it everything stays set A.
3. Each segment takes the remapped gradient value at its centroid. It belongs
   to set B when that value, plus `jitter × random(seed)`, is above
   `1 - coverage`. Segments touching a selected corner or edge are always
   set B. Segments that wrap around a tileable border are split first.
4. On the GPU, the per-segment weights become a mask. A separable Gaussian with
   the given radius softens it.
5. Optionally, the height maps adjust the mask (`height-blend` is the blend
   depth). Then all maps are mixed. Normals are blended as vectors and
   renormalised.
6. Shadow: the segment mask of set B is blurred with the shadow radius and
   shifted by the offset. Where set A is visible, AO is multiplied by
   `1 - strength × shadow`.

## 3D preview

The preview uses the metallic/roughness PBR model. Direct light comes from a
sun with a GGX specular term (Cook-Torrance, Smith geometry, Schlick Fresnel).
Image-based lighting comes from the environment: diffuse uses an irradiance
map convolved on the CPU, and specular uses the environment's mip chain chosen
by roughness, with an analytic split-sum BRDF. Albedo is treated as sRGB.
Normal maps default to OpenGL style (green up). Parallax occlusion mapping uses
the height map. Output is ACES tone mapped with 4× MSAA.

It renders in a separate process (`texture-tool preview-server`) that the GUI
talks to over a pipe, so its OpenGL context is independent of Fyne's.

## Layout

```
pbr/        texture sets, map detection, defaults, float image I/O
segment/    the six segmentation algorithms
blend/      job description, transition weights, GPU (OpenGL) and CPU renderers
render3d/   3D PBR preview renderer, environments (.hdr loader, presets), preview server
internal/glutil/  shared OpenGL helpers
cli/        command line front end
gui/        Fyne front end (runs blends through the CLI in a child process)
cmd/texture-tool/
```

The `blend` package does not depend on the GUI. Other Go programs can call
`blend.Prepare` + `blend.RenderGPU`/`RenderCPU` + `blend.Save` directly. The
GPU renderer must run on the main OS thread.
