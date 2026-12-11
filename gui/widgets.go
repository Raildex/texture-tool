package gui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// floatSlider is a labelled slider bound to a float64.
func floatSlider(v *float64, lo, hi, step float64) fyne.CanvasObject {
	val := widget.NewLabel(fmtFloat(*v))
	s := widget.NewSlider(lo, hi)
	s.Step = step
	s.SetValue(*v)
	s.OnChanged = func(f float64) {
		*v = f
		val.SetText(fmtFloat(f))
	}
	val.Alignment = fyne.TextAlignLeading
	return container.NewBorder(nil, nil, nil, container.NewGridWrap(fyne.NewSize(64, 36), val), s)
}

// float32Slider is floatSlider for float32 fields.
func float32Slider(v *float32, lo, hi, step float64) fyne.CanvasObject {
	f := float64(*v)
	val := widget.NewLabel(fmtFloat(f))
	s := widget.NewSlider(lo, hi)
	s.Step = step
	s.SetValue(f)
	s.OnChanged = func(f float64) {
		*v = float32(f)
		val.SetText(fmtFloat(f))
	}
	val.Alignment = fyne.TextAlignLeading
	return container.NewBorder(nil, nil, nil, container.NewGridWrap(fyne.NewSize(64, 36), val), s)
}

func fmtFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// intEntry is an entry bound to an int.
func intEntry(v *int) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(strconv.Itoa(*v))
	e.Validator = func(s string) error {
		_, err := strconv.Atoi(strings.TrimSpace(s))
		return err
	}
	e.OnChanged = func(s string) {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			*v = n
		}
	}
	return e
}

// int64Entry is an entry bound to an int64.
func int64Entry(v *int64) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(strconv.FormatInt(*v, 10))
	e.OnChanged = func(s string) {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			*v = n
		}
	}
	return e
}

// stringEntry is an entry bound to a string.
func stringEntry(v *string, placeholder string) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(*v)
	e.SetPlaceHolder(placeholder)
	e.OnChanged = func(s string) { *v = strings.TrimSpace(s) }
	return e
}

// vec3Entry edits an r,g,b triplet.
func vec3Entry(v *[3]float32, onChange func()) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(fmt.Sprintf("%g, %g, %g", v[0], v[1], v[2]))
	e.OnChanged = func(s string) {
		parts := strings.Split(s, ",")
		if len(parts) != 3 {
			return
		}
		var out [3]float32
		for i, p := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
			if err != nil {
				return
			}
			out[i] = float32(f)
		}
		*v = out
		if onChange != nil {
			onChange()
		}
	}
	return e
}

// colorField edits an albedo colour with a swatch, an r,g,b entry and a picker.
func colorField(v *[3]float32, win fyne.Window) fyne.CanvasObject {
	sw := canvas.NewRectangle(toColor(*v))
	sw.SetMinSize(fyne.NewSize(28, 28))
	sw.CornerRadius = 4
	var entry *widget.Entry
	entry = vec3Entry(v, func() {
		sw.FillColor = toColor(*v)
		sw.Refresh()
	})
	pick := widget.NewButtonWithIcon("", theme.ColorPaletteIcon(), func() {
		d := dialog.NewColorPicker("Default albedo", "Colour used when the albedo map is missing", func(c color.Color) {
			r, g, b, _ := c.RGBA()
			entry.SetText(fmt.Sprintf("%.3f, %.3f, %.3f", float64(r)/65535, float64(g)/65535, float64(b)/65535))
		}, win)
		d.Advanced = true
		d.SetColor(toColor(*v))
		d.Show()
	})
	return container.NewBorder(nil, nil, sw, pick, entry)
}

func toColor(v [3]float32) color.Color {
	q := func(f float32) uint8 { return uint8(min(max(f, 0), 1)*255 + 0.5) }
	return color.NRGBA{q(v[0]), q(v[1]), q(v[2]), 255}
}

// pathField is an entry with a browse button for a file or folder.
func pathField(v *string, placeholder string, folder bool, win fyne.Window, onChange func()) (fyne.CanvasObject, *widget.Entry) {
	e := widget.NewEntry()
	e.SetText(*v)
	e.SetPlaceHolder(placeholder)
	e.OnChanged = func(s string) {
		*v = strings.TrimSpace(s)
		if onChange != nil {
			onChange()
		}
	}
	browse := widget.NewButtonWithIcon("", theme.FolderOpenIcon(), func() {
		if folder {
			d := dialog.NewFolderOpen(func(u fyne.ListableURI, err error) {
				if err == nil && u != nil {
					e.SetText(u.Path())
				}
			}, win)
			d.Show()
			return
		}
		d := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
			if err == nil && r != nil {
				e.SetText(r.URI().Path())
				r.Close()
			}
		}, win)
		d.SetFilter(storage.NewExtensionFileFilter([]string{".png", ".jpg", ".jpeg", ".tga", ".tif", ".tiff", ".bmp", ".webp", ".gif"}))
		d.Show()
	})
	clear := widget.NewButtonWithIcon("", theme.ContentClearIcon(), func() { e.SetText("") })
	return container.NewBorder(nil, nil, nil, container.NewHBox(browse, clear), e), e
}

// selectString is a select bound to a string-like value.
func selectString(options []string, labels []string, current string, set func(string)) *widget.Select {
	s := widget.NewSelect(labels, nil)
	for i, o := range options {
		if o == current {
			s.SetSelectedIndex(i)
		}
	}
	s.OnChanged = func(string) {
		if i := s.SelectedIndex(); i >= 0 {
			set(options[i])
		}
	}
	return s
}
