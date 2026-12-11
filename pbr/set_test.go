package pbr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectDir(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"Rock_BaseColor.png", "rock_Roughness.jpg", "rock_normal_gl.png", "rock_disp.tif", "readme.txt"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	got, err := DetectDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[Map]string{Albedo: "Rock_BaseColor.png", Roughness: "rock_Roughness.jpg", Normal: "rock_normal_gl.png", Height: "rock_disp.tif"}
	for _, m := range Maps {
		if filepath.Base(got[m]) != want[m] && !(want[m] == "" && got[m] == "") {
			t.Errorf("%s: got %q want %q", m, got[m], want[m])
		}
	}
}
