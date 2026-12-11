package gui

import (
	"fmt"
	"image"
	"math"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Raildex/texture-tool/pbr"
	"github.com/Raildex/texture-tool/render3d"
)

// preview3D is the interactive 3D tab. Frames are rendered by a preview
// server child process (its own OpenGL context) and shown as an image.
type preview3D struct {
	u      *ui
	view   render3d.View
	source string // "result", "a" or "b"
	env    string // preset or file path

	img    *canvas.Image
	area   *orbitArea
	status *widget.Label

	mu          sync.Mutex
	client      *render3d.Client
	rendering   bool
	pending     bool
	needSet     bool
	needEnv     bool
	startFailed error
}

func newPreview3D(u *ui) *preview3D {
	p := &preview3D{u: u, view: render3d.DefaultView(), source: "result", env: "sky", needSet: true, needEnv: true}
	p.img = canvas.NewImageFromResource(nil)
	p.img.FillMode = canvas.ImageFillContain
	p.img.ScaleMode = canvas.ImageScaleFastest
	p.area = newOrbitArea(p)
	p.status = widget.NewLabel("Drag to orbit, scroll to zoom.")
	p.status.Truncation = fyne.TextTruncateEllipsis
	return p
}

func (p *preview3D) content() fyne.CanvasObject {
	v := &p.view
	changed := func() { p.request() }

	mesh := selectString([]string{"cube", "plane"}, []string{"Cube", "Plane"}, v.Mesh, func(s string) { v.Mesh = s; changed() })
	source := selectString([]string{"result", "a", "b"}, []string{"Blend result", "Set A", "Set B"}, p.source, func(s string) {
		p.source = s
		p.reloadTextures()
	})
	envNames := append(append([]string{}, render3d.EnvPresets...), "custom")
	envLabels := []string{"Sky", "Studio", "Sunset", "Night", "Custom file…"}
	var envSel *widget.Select
	envSel = selectString(envNames, envLabels, p.env, func(s string) {
		if s != "custom" {
			p.setEnv(s)
			return
		}
		d := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
			if err != nil || r == nil {
				return
			}
			r.Close()
			p.setEnv(r.URI().Path())
		}, p.u.win)
		d.SetFilter(storage.NewExtensionFileFilter([]string{".hdr", ".png", ".jpg", ".jpeg", ".tga", ".tif", ".tiff", ".bmp", ".webp"}))
		d.Show()
	})
	_ = envSel

	slider := func(label string, val *float64, lo, hi, step float64) fyne.CanvasObject {
		s := widget.NewSlider(lo, hi)
		s.Step = step
		s.SetValue(*val)
		s.OnChanged = func(f float64) { *val = f; changed() }
		return container.NewBorder(nil, nil, widget.NewLabel(label), nil, s)
	}
	flip := widget.NewCheck("DirectX normals", func(b bool) { v.FlipGreen = b; changed() })
	flip.SetChecked(v.FlipGreen)
	bg := widget.NewCheck("Background", func(b bool) { v.Background = b; changed() })
	bg.SetChecked(v.Background)
	reload := widget.NewButtonWithIcon("Reload", theme.ViewRefreshIcon(), p.reloadTextures)
	reset := widget.NewButtonWithIcon("Reset view", theme.ZoomFitIcon(), func() {
		d := render3d.DefaultView()
		v.Yaw, v.Pitch, v.Distance = d.Yaw, d.Pitch, d.Distance
		changed()
	})

	controls := container.NewVBox(
		container.NewGridWithColumns(3,
			container.NewBorder(nil, nil, widget.NewLabel("Mesh"), nil, mesh),
			container.NewBorder(nil, nil, widget.NewLabel("Show"), nil, source),
			container.NewBorder(nil, nil, widget.NewLabel("Env"), nil, envSel),
		),
		container.NewGridWithColumns(3,
			slider("Rotation", &v.EnvRotation, 0, 360, 1),
			slider("Intensity", &v.EnvIntensity, 0, 4, 0.05),
			slider("Exposure", &v.Exposure, 0.1, 4, 0.05),
			slider("Sun", &v.Sun, 0, 4, 0.05),
			slider("Tiling", &v.Tiling, 1, 8, 1),
			slider("Parallax", &v.HeightScale, 0, 0.12, 0.005),
			slider("Bg blur", &v.BackgroundBlur, 0, 1, 0.05),
			container.NewHBox(flip, bg),
			container.NewHBox(reload, reset),
		),
		p.status,
	)
	bgRect := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	// the horizontal scroll keeps the controls from forcing a wide window
	return container.NewBorder(nil, container.NewHScroll(controls), nil, nil, container.NewStack(bgRect, p.img, p.area))
}

// activate is called when the tab is shown.
func (p *preview3D) activate() { p.request() }

// resultChanged is called after a new preview blend.
func (p *preview3D) resultChanged() {
	if p.source == "result" {
		p.reloadTextures()
	}
}

func (p *preview3D) reloadTextures() {
	p.mu.Lock()
	p.needSet = true
	p.mu.Unlock()
	p.request()
}

func (p *preview3D) setEnv(name string) {
	p.mu.Lock()
	p.env = name
	p.needEnv = true
	p.mu.Unlock()
	p.request()
}

func (p *preview3D) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
}

// spec returns the texture set currently shown.
func (p *preview3D) spec() (pbr.SetSpec, bool) {
	switch p.source {
	case "a":
		return p.u.job.A, true
	case "b":
		return p.u.job.B, true
	}
	if p.u.resultDir == "" {
		return pbr.SetSpec{}, false
	}
	s := pbr.NewSetSpec()
	s.Dir = p.u.resultDir
	return s, true
}

// request schedules a render; renders are coalesced so dragging stays smooth.
func (p *preview3D) request() {
	if p.u.tabs.Selected() != p.u.tab3D {
		return
	}
	size := p.area.Size()
	scale := p.u.win.Canvas().Scale()
	view := p.view
	view.Width = int(math.Min(1600, float64(size.Width*scale)))
	view.Height = int(math.Min(1600, float64(size.Height*scale)))
	if view.Width < 16 || view.Height < 16 {
		return
	}
	spec, haveSpec := p.spec()
	if !haveSpec {
		spec = pbr.NewSetSpec()
	}
	msg := "Drag to orbit, scroll to zoom."
	if p.source == "result" && p.u.resultDir == "" {
		msg = "Run \"Preview blend\" to see the result here (showing default values)."
	}

	p.mu.Lock()
	if p.rendering {
		p.pending = true
		p.mu.Unlock()
		return
	}
	p.rendering = true
	needSet, needEnv, env := p.needSet, p.needEnv, p.env
	p.needSet, p.needEnv = false, false
	p.mu.Unlock()

	go func() {
		img, err := p.renderOnce(view, spec, needSet, needEnv, env)
		fyne.Do(func() {
			if err != nil {
				p.status.SetText("3D preview: " + firstLine(err.Error()))
			} else {
				p.status.SetText(msg)
			}
			if img != nil {
				p.img.Resource = nil
				p.img.Image = img
				p.img.Refresh()
			}
			p.mu.Lock()
			p.rendering = false
			again := p.pending
			p.pending = false
			p.mu.Unlock()
			if again {
				p.request()
			}
		})
	}()
}

func (p *preview3D) renderOnce(view render3d.View, spec pbr.SetSpec, needSet, needEnv bool, env string) (image.Image, error) {
	p.mu.Lock()
	c := p.client
	if c == nil && p.startFailed == nil {
		c, p.startFailed = render3d.StartClient()
		p.client = c
		needSet, needEnv = true, true
	}
	startErr := p.startFailed
	p.mu.Unlock()
	if startErr != nil {
		return nil, startErr
	}
	fail := func(err error) (image.Image, error) {
		// restart the server on the next request if it died
		if strings.Contains(err.Error(), "preview server") {
			p.mu.Lock()
			if p.client == c {
				c.Close()
				p.client = nil
				p.needSet, p.needEnv = true, true
			}
			p.mu.Unlock()
		}
		return nil, err
	}
	if needEnv {
		if err := c.SetEnv(env); err != nil {
			return fail(fmt.Errorf("environment: %w", err))
		}
	}
	if needSet {
		if err := c.SetTextures(spec); err != nil {
			return fail(fmt.Errorf("textures: %w", err))
		}
	}
	img, err := c.Render(view)
	if err != nil {
		return fail(err)
	}
	return img, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// orbitArea is a transparent widget on top of the image that turns drags
// into camera rotation and scrolling into zoom.
type orbitArea struct {
	widget.BaseWidget
	p *preview3D
}

func newOrbitArea(p *preview3D) *orbitArea {
	a := &orbitArea{p: p}
	a.ExtendBaseWidget(a)
	return a
}

func (a *orbitArea) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(nil))
}

func (a *orbitArea) Dragged(e *fyne.DragEvent) {
	v := &a.p.view
	v.Yaw -= float64(e.Dragged.DX) * 0.5
	v.Pitch = math.Max(-89, math.Min(89, v.Pitch+float64(e.Dragged.DY)*0.5))
	a.p.request()
}

func (a *orbitArea) DragEnd() {}

func (a *orbitArea) Scrolled(e *fyne.ScrollEvent) {
	v := &a.p.view
	v.Distance = math.Max(1, math.Min(10, v.Distance*math.Pow(0.99, float64(e.Scrolled.DY))))
	a.p.request()
}

func (a *orbitArea) Resize(s fyne.Size) {
	changed := s != a.Size()
	a.BaseWidget.Resize(s)
	if changed {
		a.p.request()
	}
}
