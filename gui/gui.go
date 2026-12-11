// Package gui is the Fyne front end. It edits a blend.Job; segmentation
// previews run in-process on the CPU, while blending runs the same binary's
// CLI ("blend" command) in a child process so the GPU work gets its own
// OpenGL context and main thread, independent of Fyne's.
package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Raildex/texture-tool/blend"
	"github.com/Raildex/texture-tool/pbr"
	"github.com/Raildex/texture-tool/segment"
)

type ui struct {
	app      fyne.App
	win      fyne.Window
	job      blend.Job
	scale    float64 // preview scale
	form     *fyne.Container
	previews map[string]*canvas.Image
	tabs     *container.AppTabs
	status   *widget.Label
	progress *widget.ProgressBarInfinite
	buttons  []*widget.Button

	resultDir string // folder of the last preview blend (for the 3D view)
	view3d    *preview3D
	tab3D     *container.TabItem
}

var previewNames = []string{"albedo", "normal", "roughness", "metallic", "height", "ao", "mask", "segments"}

// Run opens the main window and blocks until it is closed.
func Run() { run(blend.DefaultJob()) }

// RunWithJob opens the main window with a job file loaded.
func RunWithJob(path string) error {
	j, err := blend.LoadJob(path)
	if err != nil {
		return err
	}
	run(j)
	return nil
}

func run(job blend.Job) {
	a := app.NewWithID("io.github.raildex.texturetool")
	u := &ui{app: a, job: job, scale: 0.5, previews: map[string]*canvas.Image{}}
	u.win = a.NewWindow("PBR Texture Blender")
	u.win.Resize(fyne.NewSize(1400, 900))

	u.form = container.NewStack(u.buildForm())
	u.status = widget.NewLabel("Choose two texture sets, then preview.")
	u.status.Truncation = fyne.TextTruncateEllipsis
	u.progress = widget.NewProgressBarInfinite()
	u.progress.Stop()
	u.progress.Hide()

	u.tabs = container.NewAppTabs()
	for _, n := range previewNames {
		img := canvas.NewImageFromResource(nil)
		img.FillMode = canvas.ImageFillContain
		img.ScaleMode = canvas.ImageScaleFastest
		u.previews[n] = img
		bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
		u.tabs.Append(container.NewTabItem(mapLabel(n), container.NewStack(bg, img)))
	}

	u.view3d = newPreview3D(u)
	u.tab3D = container.NewTabItem("3D", u.view3d.content())
	u.tabs.Append(u.tab3D)
	u.tabs.OnSelected = func(t *container.TabItem) {
		if t == u.tab3D {
			u.view3d.activate()
		}
	}
	u.win.SetOnClosed(func() {
		u.view3d.close()
		if u.resultDir != "" {
			os.RemoveAll(u.resultDir)
		}
	})

	segBtn := widget.NewButtonWithIcon("Preview segmentation", theme.ViewRefreshIcon(), u.previewSegmentation)
	blendBtn := widget.NewButtonWithIcon("Preview blend", theme.MediaPlayIcon(), func() { u.runBlend(false) })
	blendBtn.Importance = widget.HighImportance
	exportBtn := widget.NewButtonWithIcon("Export", theme.DocumentSaveIcon(), func() { u.runBlend(true) })
	u.buttons = []*widget.Button{segBtn, blendBtn, exportBtn}
	scaleSel := widget.NewSelect([]string{"25%", "50%", "100%"}, func(s string) {
		switch s {
		case "25%":
			u.scale = 0.25
		case "50%":
			u.scale = 0.5
		default:
			u.scale = 1
		}
	})
	scaleSel.SetSelected("50%")

	toolbar := container.NewHBox(
		widget.NewButtonWithIcon("Load job", theme.FolderOpenIcon(), u.loadJob),
		widget.NewButtonWithIcon("Save job", theme.DocumentSaveIcon(), u.saveJob),
		layout.NewSpacer(),
		widget.NewLabel("Preview size"), scaleSel,
		segBtn, blendBtn, exportBtn,
	)
	right := container.NewBorder(nil, container.NewBorder(nil, nil, nil, nil, container.NewVBox(u.progress, u.status)), nil, nil, u.tabs)
	split := container.NewHSplit(u.form, right)
	split.Offset = 0.38
	u.win.SetContent(container.NewBorder(toolbar, nil, nil, nil, split))
	u.win.ShowAndRun()
}

func (u *ui) buildForm() fyne.CanvasObject {
	acc := widget.NewAccordion(
		widget.NewAccordionItem("Texture sets", container.NewAppTabs(
			container.NewTabItem("Set A (bottom)", u.setPanel(&u.job.A)),
			container.NewTabItem("Set B (top, grows from the corners)", u.setPanel(&u.job.B)),
		)),
		widget.NewAccordionItem("Segmentation", u.segmentationPanel()),
		widget.NewAccordionItem("Transition", u.transitionPanel()),
		widget.NewAccordionItem("Output", u.outputPanel()),
	)
	acc.MultiOpen = true
	acc.Open(0)
	acc.Open(1)
	acc.Open(2)
	return container.NewVScroll(acc)
}

func (u *ui) rebuildForm() {
	u.form.Objects = []fyne.CanvasObject{u.buildForm()}
	u.form.Refresh()
}

func mapLabel(n string) string {
	if n == "ao" {
		return "AO"
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

func (u *ui) setPanel(spec *pbr.SetSpec) fyne.CanvasObject {
	entries := map[pbr.Map]*widget.Entry{}
	var ormhEntry *widget.Entry
	detect := func() {
		found := [pbr.NumMaps]string{}
		dirORMH := ""
		if spec.Dir != "" {
			found, dirORMH, _ = pbr.DetectDirPacked(spec.Dir)
		}
		ormh := spec.ORMH
		if ormh == "" {
			ormh = dirORMH
		}
		if ormhEntry != nil {
			if dirORMH != "" {
				ormhEntry.SetPlaceHolder("detected: " + filepath.Base(dirORMH))
			} else {
				ormhEntry.SetPlaceHolder("optional: R=AO, G=roughness, B=metallic, A=height")
			}
		}
		for m, e := range entries {
			packed := m == pbr.AO || m == pbr.Roughness || m == pbr.Metallic || m == pbr.Height
			switch {
			case found[m] != "":
				e.SetPlaceHolder("detected: " + filepath.Base(found[m]))
			case packed && ormh != "":
				e.SetPlaceHolder("from ORMH: " + filepath.Base(ormh))
			default:
				e.SetPlaceHolder("missing: default value is used")
			}
		}
	}
	dirField, _ := pathField(&spec.Dir, "folder with the maps (auto-detected by name)", true, u.win, detect)
	form := widget.NewForm(widget.NewFormItem("Folder", dirField))
	for _, m := range pbr.Maps {
		obj, e := pathField(spec.Path(m), "", false, u.win, nil)
		entries[m] = e
		form.Append(mapLabel(m.String()), obj)
	}
	ormhField, oe := pathField(&spec.ORMH, "", false, u.win, detect)
	ormhEntry = oe
	form.Append("ORMH (packed)", ormhField)
	detect()

	d := &spec.Defaults
	defaults := widget.NewForm(
		widget.NewFormItem("Albedo", colorField(&d.Albedo, u.win)),
		widget.NewFormItem("Roughness", float32Slider(&d.Roughness, 0, 1, 0.01)),
		widget.NewFormItem("Normal", vec3Entry(&d.Normal, nil)),
		widget.NewFormItem("Metallic", float32Slider(&d.Metallic, 0, 1, 0.01)),
		widget.NewFormItem("Height", float32Slider(&d.Height, 0, 1, 0.01)),
		widget.NewFormItem("AO", float32Slider(&d.AO, 0, 1, 0.01)),
	)
	return container.NewVBox(form, widget.NewLabelWithStyle("Defaults for missing maps", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), defaults)
}

func (u *ui) segmentationPanel() fyne.CanvasObject {
	sg := &u.job.Segmentation
	params := container.NewVBox()
	refresh := func() {
		params.Objects = []fyne.CanvasObject{u.paramsForm(sg.Method)}
		params.Refresh()
	}
	methods := make([]string, len(segment.Methods))
	labels := make([]string, len(segment.Methods))
	for i, m := range segment.Methods {
		methods[i], labels[i] = string(m), m.Description()
	}
	method := selectString(methods, labels, string(sg.Method), func(s string) {
		sg.Method = segment.Method(s)
		refresh()
	})
	source := selectString([]string{"a", "b"}, []string{"Set A", "Set B"}, sg.Source, func(s string) { sg.Source = s })
	maps := make([]string, len(pbr.Maps))
	for i, m := range pbr.Maps {
		maps[i] = m.String()
	}
	mp := selectString(maps, maps, sg.Map, func(s string) { sg.Map = s })
	chans := make([]string, len(pbr.Channels))
	for i, c := range pbr.Channels {
		chans[i] = string(c)
	}
	ch := selectString(chans, []string{"Luminance", "RGB (colour)", "Red", "Green", "Blue", "Alpha"}, string(sg.Channel), func(s string) { sg.Channel = pbr.Channel(s) })

	p := &sg.Params
	form := widget.NewForm(
		widget.NewFormItem("Method", method),
		widget.NewFormItem("Segment", container.NewGridWithColumns(2, source, mp)),
		widget.NewFormItem("Channel", ch),
		widget.NewFormItem("Work size", intEntry(&p.WorkSize)),
		widget.NewFormItem("Smoothing σ", floatSlider(&p.Sigma, 0, 5, 0.1)),
	)
	form.Items[3].HintText = "segmentation resolution (0 = full)"
	refresh()
	return container.NewVBox(form, params)
}

func (u *ui) paramsForm(m segment.Method) fyne.CanvasObject {
	p := &u.job.Segmentation.Params
	f := widget.NewForm()
	switch m {
	case segment.Felzenszwalb:
		f.Append("Scale", floatSlider(&p.Scale, 10, 3000, 10))
		f.Append("Min size", intEntry(&p.MinSize))
	case segment.SLIC:
		f.Append("Segments", intEntry(&p.Segments))
		f.Append("Compactness", floatSlider(&p.Compactness, 0.1, 50, 0.1))
		f.Append("Iterations", intEntry(&p.Iterations))
	case segment.Quickshift:
		f.Append("Kernel size", floatSlider(&p.KernelSize, 1, 20, 0.5))
		f.Append("Max distance", floatSlider(&p.MaxDist, 1, 100, 1))
		f.Append("Colour ratio", floatSlider(&p.Ratio, 0.05, 1, 0.05))
		f.Append("Min size", intEntry(&p.MinSize))
	case segment.Watershed:
		f.Append("Markers", intEntry(&p.Segments))
		f.Append("Compactness", floatSlider(&p.Compactness, 0, 20, 0.1))
	case segment.Brick, segment.Grid:
		f.Append("Rows (0 = auto)", intEntry(&p.Rows))
		f.Append("Columns (0 = auto)", intEntry(&p.Cols))
		f.Append("Auto rows", container.NewGridWithColumns(2, intEntry(&p.MinRows), intEntry(&p.MaxRows)))
		f.Append("Auto columns", container.NewGridWithColumns(2, intEntry(&p.MinCols), intEntry(&p.MaxCols)))
	}
	return f
}

func (u *ui) transitionPanel() fyne.CanvasObject {
	t := &u.job.Transition
	checks := map[blend.Corner]*widget.Check{}
	update := func() {
		var cs []blend.Corner
		for _, c := range blend.Corners {
			if checks[c].Checked {
				cs = append(cs, c)
			}
		}
		t.Corners = cs
	}
	for _, c := range blend.Corners {
		label := strings.ReplaceAll(string(c), "-", " ")
		chk := widget.NewCheck(strings.ToUpper(label[:1])+label[1:], nil)
		for _, sel := range t.Corners {
			if sel == c {
				chk.SetChecked(true)
			}
		}
		chk.OnChanged = func(bool) { update() }
		checks[c] = chk
	}
	corners := container.NewGridWithColumns(2,
		checks[blend.TopLeft], checks[blend.TopRight],
		checks[blend.BottomLeft], checks[blend.BottomRight])

	seed := int64Entry(&t.Seed)
	reseed := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), func() {
		seed.SetText(fmt.Sprint(t.Seed + 1))
	})
	form := widget.NewForm(
		widget.NewFormItem("Corners", corners),
		widget.NewFormItem("Coverage", floatSlider(&t.Coverage, 0, 1, 0.01)),
		widget.NewFormItem("Gradient start", floatSlider(&t.GradientStart, 0, 0.99, 0.01)),
		widget.NewFormItem("Jitter", floatSlider(&t.Jitter, 0, 1, 0.01)),
		widget.NewFormItem("Seed", container.NewBorder(nil, nil, nil, reseed, seed)),
		widget.NewFormItem("Radius (px)", floatSlider(&u.job.Radius, 0, 64, 0.5)),
		widget.NewFormItem("Height blend", floatSlider(&u.job.HeightBlend, 0, 1, 0.01)),
		widget.NewFormItem("Shadow", floatSlider(&u.job.Shadow.Strength, 0, 1, 0.01)),
		widget.NewFormItem("Shadow radius", floatSlider(&u.job.Shadow.Radius, 0, 64, 0.5)),
		widget.NewFormItem("Shadow offset", container.NewGridWithColumns(2,
			floatSlider(&u.job.Shadow.OffsetX, -32, 32, 1), floatSlider(&u.job.Shadow.OffsetY, -32, 32, 1))),
		widget.NewFormItem("", widget.NewCheck("Invert (A grows from the corners)", func(b bool) { t.Invert = b })),
		widget.NewFormItem("", widget.NewCheck("Tileable (wrap borders)", func(b bool) { u.job.Tileable = b })),
	)
	form.Items[0].HintText = "two adjacent corners cover their whole edge"
	form.Items[1].HintText = "share of the gradient taken by set B, from the corners outwards"
	form.Items[2].HintText = "the transition only happens between this value and 100%"
	form.Items[6].HintText = "0 = off; higher surfaces win inside the transition"
	form.Items[7].HintText = "set B casts a shadow onto set A, written into the AO map (0 = off)"
	form.Items[9].HintText = "x (+ right), y (+ down) in pixels"
	form.Items[10].Widget.(*widget.Check).SetChecked(t.Invert)
	form.Items[11].Widget.(*widget.Check).SetChecked(u.job.Tileable)
	return form
}

func (u *ui) outputPanel() fyne.CanvasObject {
	o := &u.job.Output
	dir, _ := pathField(&o.Dir, "output folder", true, u.win, nil)
	size := widget.NewEntry()
	size.SetPlaceHolder("auto (largest input), e.g. 2048x2048")
	if u.job.Width > 0 {
		size.SetText(fmt.Sprintf("%dx%d", u.job.Width, u.job.Height))
	}
	size.OnChanged = func(s string) {
		var w, h int
		if _, err := fmt.Sscanf(strings.ToLower(strings.TrimSpace(s)), "%dx%d", &w, &h); err == nil {
			u.job.Width, u.job.Height = w, h
		} else {
			u.job.Width, u.job.Height = 0, 0
		}
	}
	format := selectString([]string{"png", "jpg"}, []string{"PNG (16 bit height)", "JPEG"}, o.Format, func(s string) { o.Format = s })
	backend := selectString([]string{"gpu", "cpu"}, []string{"GPU (OpenGL)", "CPU (reference)"}, u.job.Backend, func(s string) { u.job.Backend = s })
	mask := widget.NewCheck("Write mask", func(b bool) { o.SaveMask = b })
	mask.SetChecked(o.SaveMask)
	labels := widget.NewCheck("Write segments", func(b bool) { o.SaveLabels = b })
	labels.SetChecked(o.SaveLabels)
	ormh := widget.NewCheck("Write packed ORMH", func(b bool) { o.SaveORMH = b })
	ormh.SetChecked(o.SaveORMH)
	return widget.NewForm(
		widget.NewFormItem("Folder", dir),
		widget.NewFormItem("Prefix", stringEntry(&o.Prefix, "file name prefix")),
		widget.NewFormItem("Size", size),
		widget.NewFormItem("Format", format),
		widget.NewFormItem("Backend", backend),
		widget.NewFormItem("", container.NewHBox(mask, labels, ormh)),
	)
}

func (u *ui) loadJob() {
	d := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
		if err != nil || r == nil {
			return
		}
		r.Close()
		j, err := blend.LoadJob(r.URI().Path())
		if err != nil {
			dialog.ShowError(err, u.win)
			return
		}
		u.job = j
		u.rebuildForm()
		u.setStatus("Loaded " + r.URI().Path())
	}, u.win)
	d.SetFilter(storage.NewExtensionFileFilter([]string{".json"}))
	d.Show()
}

func (u *ui) saveJob() {
	d := dialog.NewFileSave(func(w fyne.URIWriteCloser, err error) {
		if err != nil || w == nil {
			return
		}
		w.Close()
		if err := u.job.Save(w.URI().Path()); err != nil {
			dialog.ShowError(err, u.win)
			return
		}
		u.setStatus("Saved " + w.URI().Path())
	}, u.win)
	d.SetFileName("job.json")
	d.Show()
}

func (u *ui) setStatus(s string) { u.status.SetText(s) }

func (u *ui) setBusy(busy bool, msg string) {
	for _, b := range u.buttons {
		if busy {
			b.Disable()
		} else {
			b.Enable()
		}
	}
	if busy {
		u.progress.Show()
		u.progress.Start()
	} else {
		u.progress.Stop()
		u.progress.Hide()
	}
	u.setStatus(msg)
}
