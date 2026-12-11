package blend

import (
	"fmt"
	"math"

	"github.com/go-gl/gl/v3.3-core/gl"

	"github.com/Raildex/texture-tool/internal/glutil"
	"github.com/Raildex/texture-tool/pbr"
)

// RenderGPU runs the mask, blur and blend passes with OpenGL 3.3 core in a
// hidden GLFW window. It must be called from the main OS thread (lock it
// with runtime.LockOSThread in an init function).
func RenderGPU(p *Prepared, j *Job) (res *Result, err error) {
	ctx, err := glutil.NewContext()
	if err != nil {
		return nil, err
	}
	defer ctx.Close()

	var maxTex int32
	gl.GetIntegerv(gl.MAX_TEXTURE_SIZE, &maxTex)
	if p.W > int(maxTex) || p.H > int(maxTex) {
		return nil, fmt.Errorf("output %dx%d exceeds GL_MAX_TEXTURE_SIZE %d", p.W, p.H, maxTex)
	}

	progMask, err := glutil.Program(vertexShader, maskShader)
	if err != nil {
		return nil, fmt.Errorf("mask shader: %w", err)
	}
	defer gl.DeleteProgram(progMask)
	progBlur, err := glutil.Program(vertexShader, blurShader)
	if err != nil {
		return nil, fmt.Errorf("blur shader: %w", err)
	}
	defer gl.DeleteProgram(progBlur)
	progBlend, err := glutil.Program(vertexShader, blendShader)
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
	labelTex := track(glutil.NewTexture(w, h, gl.R32I, gl.RED_INTEGER, gl.INT, gl.Ptr(p.Labels.L), false, false))
	const lutW = 4096
	n := max(len(p.SegValues), 1)
	lutH := (n + lutW - 1) / lutW
	lut := make([]float32, lutW*lutH)
	copy(lut, p.SegValues)
	lutTex := track(glutil.NewTexture(lutW, int32(lutH), gl.R32F, gl.RED, gl.FLOAT, gl.Ptr(lut), false, false))

	newMask := func() uint32 { return track(glutil.NewTexture(w, h, gl.R32F, gl.RED, gl.FLOAT, nil, false, false)) }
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
		gl.Uniform1i(glutil.Uniform(prog, name), int32(unit))
	}

	// pass 1: segment weights
	if err := target(segTex); err != nil {
		return nil, err
	}
	gl.UseProgram(progMask)
	bind(progMask, 0, "uLabels", labelTex)
	bind(progMask, 1, "uLut", lutTex)
	gl.Uniform1i(glutil.Uniform(progMask, "uLutW"), lutW)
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
		gl.Uniform1i(glutil.Uniform(progBlur, "uRadius"), r)
		gl.Uniform1f(glutil.Uniform(progBlur, "uSigma"), float32(math.Max(radius/2, 0.3)))
		gl.Uniform1i(glutil.Uniform(progBlur, "uWrap"), wrap)
		for i, step := range [][3]uint32{{src, tmpTex, 0}, {tmpTex, dst, 1}} {
			if err := target(step[1]); err != nil {
				return 0, err
			}
			bind(progBlur, 0, "uSrc", step[0])
			if i == 0 {
				gl.Uniform2i(glutil.Uniform(progBlur, "uDir"), 1, 0)
			} else {
				gl.Uniform2i(glutil.Uniform(progBlur, "uDir"), 0, 1)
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
		outs[i] = track(glutil.NewTexture(w, h, gl.RGBA32F, gl.RGBA, gl.FLOAT, nil, false, false))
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
	gl.Uniform2f(glutil.Uniform(progBlend, "uSize"), float32(w), float32(h))
	gl.Uniform1f(glutil.Uniform(progBlend, "uDepth"), float32(j.HeightBlend))
	ox, oy := shadowOffset(p.Shadow)
	gl.Uniform1f(glutil.Uniform(progBlend, "uShadowStrength"), float32(p.Shadow.Strength))
	gl.Uniform2i(glutil.Uniform(progBlend, "uShadowOffset"), int32(ox), int32(oy))
	gl.Uniform1i(glutil.Uniform(progBlend, "uWrap"), wrap)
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
	return glutil.NewTexture(int32(img.W), int32(img.H), gl.RGBA32F, gl.RGBA, gl.FLOAT, gl.Ptr(img.Pix), true, wrap)
}
