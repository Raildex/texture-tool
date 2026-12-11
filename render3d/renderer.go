package render3d

import (
	"fmt"
	"image"
	"math"

	"github.com/go-gl/gl/v3.3-core/gl"

	"github.com/Raildex/texture-tool/internal/glutil"
	"github.com/Raildex/texture-tool/pbr"
)

// View describes one preview frame.
type View struct {
	Width, Height  int
	Mesh           string  // "cube" or "plane"
	Yaw, Pitch     float64 // degrees
	Distance       float64 // camera distance
	EnvRotation    float64 // degrees
	EnvIntensity   float64
	Exposure       float64
	Sun            float64 // analytic sun light strength (0 = off)
	Tiling         float64 // texture repeats per face
	HeightScale    float64 // parallax depth (0 = off)
	FlipGreen      bool    // DirectX style normal maps
	Background     bool    // draw the environment behind the mesh
	BackgroundBlur float64 // 0..1
}

// DefaultView returns a pleasant starting view.
func DefaultView() View {
	return View{Width: 512, Height: 512, Mesh: "cube", Yaw: 35, Pitch: 25, Distance: 2.6,
		EnvIntensity: 1, Exposure: 1, Sun: 1, Tiling: 1, HeightScale: 0.03, Background: true, BackgroundBlur: 0.3}
}

// Renderer owns the GL resources. All methods must run on the thread that
// created it (the main OS thread).
type Renderer struct {
	ctx      *glutil.Context
	meshProg uint32
	bgProg   uint32
	vao      [2]uint32 // cube, plane
	vbo      [2]uint32
	counts   [2]int32
	emptyVAO uint32
	maps     [pbr.NumMaps]uint32
	env      uint32
	irr      uint32
	envLod   float32
	sunDir   [3]float64
	fbo      struct {
		w, h          int
		msaa, resolve uint32
		color, depth  uint32
		resolveTex    uint32
	}
}

// NewRenderer creates the GL context and the static resources.
func NewRenderer() (*Renderer, error) {
	ctx, err := glutil.NewContext()
	if err != nil {
		return nil, err
	}
	r := &Renderer{ctx: ctx}
	if r.meshProg, err = glutil.Program(meshVS, meshFS); err != nil {
		ctx.Close()
		return nil, fmt.Errorf("mesh shader: %w", err)
	}
	if r.bgProg, err = glutil.Program(bgVS, bgFS); err != nil {
		ctx.Close()
		return nil, fmt.Errorf("background shader: %w", err)
	}
	for i, verts := range [][]float32{cubeMesh(), planeMesh()} {
		gl.GenVertexArrays(1, &r.vao[i])
		gl.BindVertexArray(r.vao[i])
		gl.GenBuffers(1, &r.vbo[i])
		gl.BindBuffer(gl.ARRAY_BUFFER, r.vbo[i])
		gl.BufferData(gl.ARRAY_BUFFER, len(verts)*4, gl.Ptr(verts), gl.STATIC_DRAW)
		stride := int32(vertexFloats * 4)
		for a, n := range []int32{3, 3, 3, 2} {
			off := []int{0, 3, 6, 9}[a]
			gl.EnableVertexAttribArray(uint32(a))
			gl.VertexAttribPointerWithOffset(uint32(a), n, gl.FLOAT, false, stride, uintptr(off*4))
		}
		r.counts[i] = int32(len(verts) / vertexFloats)
	}
	gl.GenVertexArrays(1, &r.emptyVAO)
	// neutral set until something is loaded
	if err := r.LoadSet(pbr.NewSetSpec()); err != nil {
		return nil, err
	}
	env, err := LoadEnv("sky")
	if err != nil {
		return nil, err
	}
	r.SetEnv(env)
	return r, nil
}

// Close releases the context.
func (r *Renderer) Close() { r.ctx.Close() }

func mipmapped(img *pbr.Image) uint32 {
	t := glutil.NewTexture(int32(img.W), int32(img.H), gl.RGBA32F, gl.RGBA, gl.FLOAT, gl.Ptr(img.Pix), true, true)
	gl.GenerateMipmap(gl.TEXTURE_2D)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
	return t
}

// LoadSet uploads the maps of a texture set (missing maps use the defaults).
func (r *Renderer) LoadSet(spec pbr.SetSpec) error {
	set, err := spec.Load()
	if err != nil {
		return err
	}
	for _, m := range pbr.Maps {
		if r.maps[m] != 0 {
			gl.DeleteTextures(1, &r.maps[m])
		}
		img := set.Maps[m]
		if img == nil {
			v := set.Defaults.Value(m)
			img = &pbr.Image{W: 1, H: 1, Pix: v[:]}
		}
		r.maps[m] = mipmapped(img)
	}
	return nil
}

// SetEnv uploads an environment and its diffuse irradiance.
func (r *Renderer) SetEnv(e *Env) {
	for _, t := range []*uint32{&r.env, &r.irr} {
		if *t != 0 {
			gl.DeleteTextures(1, t)
		}
	}
	upload := func(e *Env) uint32 {
		rgba := make([]float32, e.W*e.H*4)
		for i := 0; i < e.W*e.H; i++ {
			copy(rgba[i*4:i*4+3], e.Pix[i*3:i*3+3])
			rgba[i*4+3] = 1
		}
		t := glutil.NewTexture(int32(e.W), int32(e.H), gl.RGBA16F, gl.RGBA, gl.FLOAT, gl.Ptr(rgba), true, false)
		gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT)
		gl.GenerateMipmap(gl.TEXTURE_2D)
		gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
		return t
	}
	r.env = upload(e)
	r.irr = upload(e.Irradiance(64, 32))
	r.envLod = float32(math.Floor(math.Log2(float64(max(e.W, e.H)))))
	r.sunDir = e.Sun
}

func (r *Renderer) ensureFBO(w, h int) error {
	f := &r.fbo
	if f.w == w && f.h == h && f.msaa != 0 {
		return nil
	}
	if f.msaa != 0 {
		gl.DeleteFramebuffers(1, &f.msaa)
		gl.DeleteFramebuffers(1, &f.resolve)
		gl.DeleteRenderbuffers(1, &f.color)
		gl.DeleteRenderbuffers(1, &f.depth)
		gl.DeleteTextures(1, &f.resolveTex)
	}
	f.w, f.h = w, h
	var samples int32
	gl.GetIntegerv(gl.MAX_SAMPLES, &samples)
	samples = min(samples, 4)
	gl.GenFramebuffers(1, &f.msaa)
	gl.BindFramebuffer(gl.FRAMEBUFFER, f.msaa)
	gl.GenRenderbuffers(1, &f.color)
	gl.BindRenderbuffer(gl.RENDERBUFFER, f.color)
	gl.RenderbufferStorageMultisample(gl.RENDERBUFFER, samples, gl.RGBA8, int32(w), int32(h))
	gl.FramebufferRenderbuffer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.RENDERBUFFER, f.color)
	gl.GenRenderbuffers(1, &f.depth)
	gl.BindRenderbuffer(gl.RENDERBUFFER, f.depth)
	gl.RenderbufferStorageMultisample(gl.RENDERBUFFER, samples, gl.DEPTH_COMPONENT24, int32(w), int32(h))
	gl.FramebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, f.depth)
	if s := gl.CheckFramebufferStatus(gl.FRAMEBUFFER); s != gl.FRAMEBUFFER_COMPLETE {
		return fmt.Errorf("msaa framebuffer incomplete: 0x%x", s)
	}
	f.resolveTex = glutil.NewTexture(int32(w), int32(h), gl.RGBA8, gl.RGBA, gl.UNSIGNED_BYTE, nil, false, false)
	gl.GenFramebuffers(1, &f.resolve)
	gl.BindFramebuffer(gl.FRAMEBUFFER, f.resolve)
	gl.FramebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, f.resolveTex, 0)
	if s := gl.CheckFramebufferStatus(gl.FRAMEBUFFER); s != gl.FRAMEBUFFER_COMPLETE {
		return fmt.Errorf("resolve framebuffer incomplete: 0x%x", s)
	}
	return nil
}

// Render draws one frame and returns it (top row first).
func (r *Renderer) Render(v View) (*image.NRGBA, error) {
	w, h := max(16, min(v.Width, 2048)), max(16, min(v.Height, 2048))
	if err := r.ensureFBO(w, h); err != nil {
		return nil, err
	}
	gl.BindFramebuffer(gl.FRAMEBUFFER, r.fbo.msaa)
	gl.Viewport(0, 0, int32(w), int32(h))
	gl.ClearColor(0.12, 0.12, 0.13, 1)
	gl.Clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
	gl.Enable(gl.DEPTH_TEST)
	gl.Enable(gl.CULL_FACE)

	// camera
	yaw, pitch := v.Yaw*math.Pi/180, math.Max(-89, math.Min(89, v.Pitch))*math.Pi/180
	dist := math.Max(0.5, v.Distance)
	if v.Mesh == "plane" { // the plane is twice as large as the cube
		dist *= 1.3
	}
	eye := vec3{dist * math.Cos(pitch) * math.Sin(yaw), dist * math.Sin(pitch), dist * math.Cos(pitch) * math.Cos(yaw)}
	fwd := vec3{}.sub(eye).norm()
	right := fwd.cross(vec3{0, 1, 0}).norm()
	up := right.cross(fwd)
	const fov = 40.0
	aspect := float64(w) / float64(h)
	tanY := math.Tan(fov * math.Pi / 360)
	viewProj := perspective(fov, aspect, 0.05, 100).mul(lookAt(eye, fwd, right, up))

	envRot := float32(v.EnvRotation * math.Pi / 180)
	exposure := float32(math.Max(v.Exposure, 0))
	intensity := float32(math.Max(v.EnvIntensity, 0))

	if v.Background {
		gl.DepthMask(false)
		gl.UseProgram(r.bgProg)
		p := r.bgProg
		bindTex(p, 0, "uEnv", r.env)
		gl.Uniform1f(glutil.Uniform(p, "uLod"), float32(math.Max(0, math.Min(1, v.BackgroundBlur)))*(r.envLod-1))
		gl.Uniform1f(glutil.Uniform(p, "uEnvIntensity"), intensity)
		gl.Uniform1f(glutil.Uniform(p, "uEnvRot"), envRot)
		gl.Uniform1f(glutil.Uniform(p, "uExposure"), exposure)
		gl.Uniform3f(glutil.Uniform(p, "uCamFwd"), float32(fwd[0]), float32(fwd[1]), float32(fwd[2]))
		gl.Uniform3f(glutil.Uniform(p, "uCamRight"), float32(right[0]), float32(right[1]), float32(right[2]))
		gl.Uniform3f(glutil.Uniform(p, "uCamUp"), float32(up[0]), float32(up[1]), float32(up[2]))
		gl.Uniform2f(glutil.Uniform(p, "uTan"), float32(tanY*aspect), float32(tanY))
		gl.BindVertexArray(r.emptyVAO)
		gl.DrawArrays(gl.TRIANGLES, 0, 3)
		gl.DepthMask(true)
	}

	p := r.meshProg
	gl.UseProgram(p)
	vp := viewProj.f32()
	gl.UniformMatrix4fv(glutil.Uniform(p, "uViewProj"), 1, false, &vp[0])
	for i, name := range []string{"uAlbedo", "uRoughness", "uNormalMap", "uMetallic", "uHeight", "uAO"} {
		bindTex(p, i, name, r.maps[i])
	}
	bindTex(p, 6, "uEnv", r.env)
	bindTex(p, 7, "uIrr", r.irr)
	gl.Uniform1f(glutil.Uniform(p, "uEnvLod"), r.envLod-1)
	gl.Uniform1f(glutil.Uniform(p, "uEnvIntensity"), intensity)
	gl.Uniform1f(glutil.Uniform(p, "uEnvRot"), envRot)
	gl.Uniform1f(glutil.Uniform(p, "uExposure"), exposure)
	sun := rotateY(vec3(r.sunDir), float64(envRot))
	if sun.len() == 0 {
		sun = vec3{0.4, 0.8, 0.4}
	}
	s := float32(math.Max(v.Sun, 0)) * 3
	gl.Uniform3f(glutil.Uniform(p, "uSunDir"), float32(sun[0]), float32(sun[1]), float32(sun[2]))
	gl.Uniform3f(glutil.Uniform(p, "uSunColor"), s, s*0.96, s*0.9)
	gl.Uniform3f(glutil.Uniform(p, "uCamPos"), float32(eye[0]), float32(eye[1]), float32(eye[2]))
	gl.Uniform1f(glutil.Uniform(p, "uTiling"), float32(math.Max(v.Tiling, 0.01)))
	gl.Uniform1f(glutil.Uniform(p, "uHeightScale"), float32(math.Max(v.HeightScale, 0)))
	flip := int32(0)
	if v.FlipGreen {
		flip = 1
	}
	gl.Uniform1i(glutil.Uniform(p, "uFlipGreen"), flip)
	mesh := 0
	if v.Mesh == "plane" {
		mesh = 1
		gl.Disable(gl.CULL_FACE)
	}
	gl.BindVertexArray(r.vao[mesh])
	gl.DrawArrays(gl.TRIANGLES, 0, r.counts[mesh])

	// resolve and read back
	gl.BindFramebuffer(gl.READ_FRAMEBUFFER, r.fbo.msaa)
	gl.BindFramebuffer(gl.DRAW_FRAMEBUFFER, r.fbo.resolve)
	gl.BlitFramebuffer(0, 0, int32(w), int32(h), 0, 0, int32(w), int32(h), gl.COLOR_BUFFER_BIT, gl.NEAREST)
	gl.BindFramebuffer(gl.FRAMEBUFFER, r.fbo.resolve)
	buf := make([]byte, w*h*4)
	gl.PixelStorei(gl.PACK_ALIGNMENT, 1)
	gl.ReadPixels(0, 0, int32(w), int32(h), gl.RGBA, gl.UNSIGNED_BYTE, gl.Ptr(buf))
	if e := gl.GetError(); e != gl.NO_ERROR {
		return nil, fmt.Errorf("GL error 0x%x", e)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ { // GL rows start at the bottom
		copy(img.Pix[y*w*4:(y+1)*w*4], buf[(h-1-y)*w*4:(h-y)*w*4])
	}
	return img, nil
}

func bindTex(prog uint32, unit int, name string, tex uint32) {
	gl.ActiveTexture(gl.TEXTURE0 + uint32(unit))
	gl.BindTexture(gl.TEXTURE_2D, tex)
	gl.Uniform1i(glutil.Uniform(prog, name), int32(unit))
}
