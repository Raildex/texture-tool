package blend

import (
	"fmt"
	"math"
	"strings"
	"unsafe"

	"github.com/go-gl/gl/v3.3-core/gl"
	"github.com/go-gl/glfw/v3.4/glfw"

	"github.com/Raildex/texture-tool/pbr"
)

// RenderGPU runs the mask, blur and blend passes with OpenGL 3.3 core in a
// hidden GLFW window. It must be called from the main OS thread (lock it
// with runtime.LockOSThread in an init function).
func RenderGPU(p *Prepared, j *Job) (res *Result, err error) {
	ctx, err := newContext()
	if err != nil {
		return nil, err
	}
	defer ctx.close()

	var maxTex int32
	gl.GetIntegerv(gl.MAX_TEXTURE_SIZE, &maxTex)
	if p.W > int(maxTex) || p.H > int(maxTex) {
		return nil, fmt.Errorf("output %dx%d exceeds GL_MAX_TEXTURE_SIZE %d", p.W, p.H, maxTex)
	}

	progMask, err := program(vertexShader, maskShader)
	if err != nil {
		return nil, fmt.Errorf("mask shader: %w", err)
	}
	defer gl.DeleteProgram(progMask)
	progBlur, err := program(vertexShader, blurShader)
	if err != nil {
		return nil, fmt.Errorf("blur shader: %w", err)
	}
	defer gl.DeleteProgram(progBlur)
	progBlend, err := program(vertexShader, blendShader)
	if err != nil {
		return nil, fmt.Errorf("blend shader: %w", err)
	}
	defer gl.DeleteProgram(progBlend)

	var vao uint32
	gl.GenVertexArrays(1, &vao)
	gl.BindVertexArray(vao)
	defer gl.DeleteVertexArrays(1, &vao)

	var textures []uint32
	defer func() {
		if len(textures) > 0 {
			gl.DeleteTextures(int32(len(textures)), &textures[0])
		}
	}()
	track := func(t uint32) uint32 { textures = append(textures, t); return t }

	w, h := int32(p.W), int32(p.H)

	// segment labels (R32I) and the per-segment weight table (R32F)
	labelTex := track(newTexture(w, h, gl.R32I, gl.RED_INTEGER, gl.INT, gl.Ptr(p.Labels.L), false, false))
	const lutW = 4096
	n := max(len(p.SegValues), 1)
	lutH := (n + lutW - 1) / lutW
	lut := make([]float32, lutW*lutH)
	copy(lut, p.SegValues)
	lutTex := track(newTexture(lutW, int32(lutH), gl.R32F, gl.RED, gl.FLOAT, gl.Ptr(lut), false, false))

	newMask := func() uint32 { return track(newTexture(w, h, gl.R32F, gl.RED, gl.FLOAT, nil, false, false)) }
	segTex, tmpTex := newMask(), newMask()

	fbo := uint32(0)
	gl.GenFramebuffers(1, &fbo)
	defer gl.DeleteFramebuffers(1, &fbo)
	gl.BindFramebuffer(gl.FRAMEBUFFER, fbo)
	gl.Viewport(0, 0, w, h)

	target := func(tex ...uint32) error {
		bufs := make([]uint32, len(tex))
		for i, t := range tex {
			gl.FramebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0+uint32(i), gl.TEXTURE_2D, t, 0)
			bufs[i] = gl.COLOR_ATTACHMENT0 + uint32(i)
		}
		for i := len(tex); i < 8; i++ {
			gl.FramebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0+uint32(i), gl.TEXTURE_2D, 0, 0)
		}
		gl.DrawBuffers(int32(len(bufs)), &bufs[0])
		if s := gl.CheckFramebufferStatus(gl.FRAMEBUFFER); s != gl.FRAMEBUFFER_COMPLETE {
			return fmt.Errorf("framebuffer incomplete: 0x%x", s)
		}
		return nil
	}
	bind := func(prog uint32, unit int, name string, tex uint32) {
		gl.ActiveTexture(gl.TEXTURE0 + uint32(unit))
		gl.BindTexture(gl.TEXTURE_2D, tex)
		gl.Uniform1i(uniform(prog, name), int32(unit))
	}

	// pass 1: segment weights
	if err := target(segTex); err != nil {
		return nil, err
	}
	gl.UseProgram(progMask)
	bind(progMask, 0, "uLabels", labelTex)
	bind(progMask, 1, "uLut", lutTex)
	gl.Uniform1i(uniform(progMask, "uLutW"), lutW)
	gl.DrawArrays(gl.TRIANGLES, 0, 3)

	// the transition mask never wraps: a transition from the corners is not
	// tileable, and wrapping would bleed the opposite border into the edges
	wrap := int32(0)
	// separable gaussian blur src -> dst (via tmpTex); radius 0 returns src
	blur := func(src uint32, radius float64) (uint32, error) {
		r := int32(math.Ceil(radius))
		if r <= 0 {
			return src, nil
		}
		dst := newMask()
		gl.UseProgram(progBlur)
		gl.Uniform1i(uniform(progBlur, "uRadius"), r)
		gl.Uniform1f(uniform(progBlur, "uSigma"), float32(math.Max(radius/2, 0.3)))
		gl.Uniform1i(uniform(progBlur, "uWrap"), wrap)
		for i, step := range [][3]uint32{{src, tmpTex, 0}, {tmpTex, dst, 1}} {
			if err := target(step[1]); err != nil {
				return 0, err
			}
			bind(progBlur, 0, "uSrc", step[0])
			if i == 0 {
				gl.Uniform2i(uniform(progBlur, "uDir"), 1, 0)
			} else {
				gl.Uniform2i(uniform(progBlur, "uDir"), 0, 1)
			}
			gl.DrawArrays(gl.TRIANGLES, 0, 3)
		}
		return dst, nil
	}

	// pass 2+3: soft transition mask
	maskTex, err := blur(segTex, p.Radius)
	if err != nil {
		return nil, err
	}
	// pass 4+5: shadow caster (coverage of the top set)
	shadowTex := segTex
	if p.Shadow.Strength > 0 {
		if shadowTex, err = blur(segTex, p.Shadow.Radius); err != nil {
			return nil, err
		}
	}

	// pass 6: blend
	const numOut = int(pbr.NumMaps) + 1 // maps + mask
	outs := make([]uint32, numOut)
	for i := range outs {
		outs[i] = track(newTexture(w, h, gl.RGBA32F, gl.RGBA, gl.FLOAT, nil, false, false))
	}
	if err := target(outs...); err != nil {
		return nil, err
	}
	// upload all inputs first: creating a texture binds it to the active unit
	var inputs [2][pbr.NumMaps]uint32
	for si, set := range []*pbr.Set{p.A, p.B} {
		for _, m := range pbr.Maps {
			inputs[si][m] = track(setTexture(set, m, j.Tileable))
		}
	}
	gl.UseProgram(progBlend)
	bind(progBlend, 0, "uMask", maskTex)
	bind(progBlend, 1, "uShadow", shadowTex)
	unit := 2
	for si := range inputs {
		for _, m := range pbr.Maps {
			bind(progBlend, unit, fmt.Sprintf("u%c%d", 'A'+si, int(m)), inputs[si][m])
			unit++
		}
	}
	gl.Uniform2f(uniform(progBlend, "uSize"), float32(w), float32(h))
	gl.Uniform1f(uniform(progBlend, "uDepth"), float32(j.HeightBlend))
	ox, oy := shadowOffset(p.Shadow)
	gl.Uniform1f(uniform(progBlend, "uShadowStrength"), float32(p.Shadow.Strength))
	gl.Uniform2i(uniform(progBlend, "uShadowOffset"), int32(ox), int32(oy))
	gl.Uniform1i(uniform(progBlend, "uWrap"), wrap)
	gl.DrawArrays(gl.TRIANGLES, 0, 3)
	if e := gl.GetError(); e != gl.NO_ERROR {
		return nil, fmt.Errorf("GL error 0x%x", e)
	}

	// read back
	res = &Result{}
	gl.PixelStorei(gl.PACK_ALIGNMENT, 1)
	for i := 0; i < numOut; i++ {
		img := pbr.NewImage(p.W, p.H)
		gl.ReadBuffer(gl.COLOR_ATTACHMENT0 + uint32(i))
		gl.ReadPixels(0, 0, w, h, gl.RGBA, gl.FLOAT, gl.Ptr(img.Pix))
		if i < int(pbr.NumMaps) {
			res.Maps[i] = img
		} else {
			res.Mask = img
		}
	}
	if e := gl.GetError(); e != gl.NO_ERROR {
		return nil, fmt.Errorf("GL error 0x%x on read back", e)
	}
	return res, nil
}

// setTexture uploads a map at its native size, or a 1×1 texture holding the
// default value; the shader resamples with linear filtering.
func setTexture(s *pbr.Set, m pbr.Map, wrap bool) uint32 {
	img := s.Maps[m]
	if img == nil {
		v := s.Defaults.Value(m)
		img = &pbr.Image{W: 1, H: 1, Pix: v[:]}
	}
	return newTexture(int32(img.W), int32(img.H), gl.RGBA32F, gl.RGBA, gl.FLOAT, gl.Ptr(img.Pix), true, wrap)
}

func newTexture(w, h int32, internal int32, format, typ uint32, data unsafe.Pointer, linear, wrap bool) uint32 {
	var t uint32
	gl.GenTextures(1, &t)
	gl.BindTexture(gl.TEXTURE_2D, t)
	gl.PixelStorei(gl.UNPACK_ALIGNMENT, 1)
	gl.TexImage2D(gl.TEXTURE_2D, 0, internal, w, h, 0, format, typ, data)
	filter := int32(gl.NEAREST)
	if linear {
		filter = gl.LINEAR
	}
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter)
	mode := int32(gl.CLAMP_TO_EDGE)
	if wrap {
		mode = gl.REPEAT
	}
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, mode)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, mode)
	return t
}

func uniform(prog uint32, name string) int32 {
	return gl.GetUniformLocation(prog, gl.Str(name+"\x00"))
}

func compile(src string, kind uint32) (uint32, error) {
	s := gl.CreateShader(kind)
	csrc, free := gl.Strs(src + "\x00")
	gl.ShaderSource(s, 1, csrc, nil)
	free()
	gl.CompileShader(s)
	var ok int32
	gl.GetShaderiv(s, gl.COMPILE_STATUS, &ok)
	if ok == gl.FALSE {
		var n int32
		gl.GetShaderiv(s, gl.INFO_LOG_LENGTH, &n)
		log := strings.Repeat("\x00", int(n+1))
		gl.GetShaderInfoLog(s, n, nil, gl.Str(log))
		gl.DeleteShader(s)
		return 0, fmt.Errorf("compile: %s", strings.TrimRight(log, "\x00"))
	}
	return s, nil
}

func program(vs, fs string) (uint32, error) {
	v, err := compile(vs, gl.VERTEX_SHADER)
	if err != nil {
		return 0, err
	}
	defer gl.DeleteShader(v)
	f, err := compile(fs, gl.FRAGMENT_SHADER)
	if err != nil {
		return 0, err
	}
	defer gl.DeleteShader(f)
	p := gl.CreateProgram()
	gl.AttachShader(p, v)
	gl.AttachShader(p, f)
	gl.LinkProgram(p)
	var ok int32
	gl.GetProgramiv(p, gl.LINK_STATUS, &ok)
	if ok == gl.FALSE {
		var n int32
		gl.GetProgramiv(p, gl.INFO_LOG_LENGTH, &n)
		log := strings.Repeat("\x00", int(n+1))
		gl.GetProgramInfoLog(p, n, nil, gl.Str(log))
		gl.DeleteProgram(p)
		return 0, fmt.Errorf("link: %s", strings.TrimRight(log, "\x00"))
	}
	return p, nil
}

type glContext struct{ win *glfw.Window }

func newContext() (*glContext, error) {
	preferPlatform()
	if err := glfw.Init(); err != nil {
		return nil, fmt.Errorf("glfw init: %w", err)
	}
	glfw.WindowHint(glfw.Visible, glfw.False)
	glfw.WindowHint(glfw.ContextVersionMajor, 3)
	glfw.WindowHint(glfw.ContextVersionMinor, 3)
	glfw.WindowHint(glfw.OpenGLProfile, glfw.OpenGLCoreProfile)
	glfw.WindowHint(glfw.OpenGLForwardCompatible, glfw.True)
	win, err := glfw.CreateWindow(16, 16, "texture-tool", nil, nil)
	if err != nil {
		glfw.Terminate()
		return nil, fmt.Errorf("create GL 3.3 context: %w", err)
	}
	win.MakeContextCurrent()
	if err := gl.Init(); err != nil {
		win.Destroy()
		glfw.Terminate()
		return nil, fmt.Errorf("gl init: %w", err)
	}
	return &glContext{win: win}, nil
}

func (c *glContext) close() {
	glfw.DetachCurrentContext()
	c.win.Destroy()
	glfw.Terminate()
}
