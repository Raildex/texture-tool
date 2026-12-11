package glutil

import (
	"os"

	"github.com/go-gl/glfw/v3.4/glfw"
)

// preferPlatform picks X11 when no Wayland session is present, so headless
// runs under Xvfb don't try (and complain about) Wayland first.
func preferPlatform() {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		glfw.InitHint(glfw.PlatformHint, int(glfw.PlatformX11))
	}
}
