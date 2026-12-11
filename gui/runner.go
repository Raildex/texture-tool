package gui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"github.com/Raildex/texture-tool/blend"
	"github.com/Raildex/texture-tool/pbr"
)

// previewSegmentation runs the segmentation in-process (CPU only) and
// shows the segments and the soft transition mask.
func (u *ui) previewSegmentation() {
	j := u.job
	j.Scale = u.scale
	u.setBusy(true, "Segmenting…")
	go func() {
		t0 := time.Now()
		p, err := blend.Prepare(&j)
		var seg, mask image.Image
		if err == nil {
			seg = blend.LabelsImage(p.Labels).ToImage(pbr.SaveOptions{NoAlpha: true})
			m := blend.MaskCPU(p, p.Radius, false)
			img := pbr.NewImage(p.W, p.H)
			for i, v := range m {
				img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = v, v, v, 1
			}
			mask = img.ToImage(pbr.SaveOptions{Gray: true})
		}
		fyne.Do(func() {
			if err != nil {
				u.setBusy(false, "Segmentation failed")
				dialog.ShowError(err, u.win)
				return
			}
			u.show("segments", seg)
			u.show("mask", mask)
			u.tabs.SelectIndex(indexOf(previewNames, "segments"))
			u.setBusy(false, fmt.Sprintf("%s: %d segments at %dx%d (%.2fs)",
				j.Segmentation.Method.Description(), p.Labels.N, p.W, p.H, time.Since(t0).Seconds()))
		})
	}()
}

// runBlend writes the job to a temporary file and runs "<self> blend" in a
// child process. Previews go to a temporary folder at the preview scale;
// exports go to the configured output folder at full size.
func (u *ui) runBlend(export bool) {
	j := u.job
	if err := j.Normalize(); err != nil {
		dialog.ShowError(err, u.win)
		return
	}
	tmp, err := os.MkdirTemp("", "texture-tool-")
	if err != nil {
		dialog.ShowError(err, u.win)
		return
	}
	outDir := j.Output.Dir
	if export {
		if outDir == "" {
			dialog.ShowError(fmt.Errorf("choose an output folder first"), u.win)
			os.RemoveAll(tmp)
			return
		}
		if abs, err := filepath.Abs(outDir); err == nil {
			outDir = abs
		}
		j.Output.Dir = outDir
	} else {
		j.Scale = u.scale
		j.Output = blend.Output{Dir: tmp, Prefix: "preview", Format: "png", SaveMask: true, SaveLabels: true}
	}
	jobPath := filepath.Join(tmp, "job.json")
	if err := j.Save(jobPath); err != nil {
		dialog.ShowError(err, u.win)
		os.RemoveAll(tmp)
		return
	}
	msg := "Blending preview on " + strings.ToUpper(orDefault(j.Backend, "gpu")) + "…"
	if export {
		msg = "Exporting to " + outDir + "…"
	}
	u.setBusy(true, msg)

	go func() {
		keep := false // a successful preview stays on disk for the 3D view
		defer func() {
			if !keep {
				os.RemoveAll(tmp)
			}
		}()
		t0 := time.Now()
		out, err := runSelf("blend", "-job", jobPath)
		var imgs map[string]image.Image
		if err == nil && !export {
			keep = true
			imgs = map[string]image.Image{}
			for _, n := range previewNames {
				path := filepath.Join(tmp, "preview_"+n+".png")
				if img, lerr := decode(path); lerr == nil {
					imgs[n] = img
				}
			}
		}
		fyne.Do(func() {
			if err != nil {
				u.setBusy(false, "Blend failed")
				dialog.ShowError(fmt.Errorf("%v\n\n%s", err, strings.TrimSpace(out)), u.win)
				return
			}
			for n, img := range imgs {
				u.show(n, img)
			}
			if export {
				u.setBusy(false, fmt.Sprintf("Exported to %s (%.1fs)", outDir, time.Since(t0).Seconds()))
				dialog.ShowInformation("Export finished", strings.TrimSpace(out), u.win)
			} else {
				if old := u.resultDir; old != "" {
					os.RemoveAll(old)
				}
				u.resultDir = tmp
				if u.tabs.Selected() != u.tab3D {
					u.tabs.SelectIndex(indexOf(previewNames, "albedo"))
				}
				u.setBusy(false, fmt.Sprintf("Preview ready (%.1fs)", time.Since(t0).Seconds()))
				u.view3d.resultChanged()
			}
		})
	}()
}

func runSelf(args ...string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(exe, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err = cmd.Run()
	return buf.String(), err
}

func decode(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

func (u *ui) show(name string, img image.Image) {
	c := u.previews[name]
	if c == nil || img == nil {
		return
	}
	c.Resource = nil
	c.Image = img
	c.Refresh()
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return 0
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
