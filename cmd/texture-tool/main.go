// Command texture-tool blends two PBR texture sets.
//
//	texture-tool                 start the GUI
//	texture-tool gui [job.json]  start the GUI, optionally loading a job
//	texture-tool blend [flags]   blend on the command line
//	texture-tool segment [flags] write only the segmentation preview
//	texture-tool detect DIR      show which maps are detected in a directory
package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/Raildex/texture-tool/cli"
	"github.com/Raildex/texture-tool/gui"
)

// OpenGL (GLFW) and Fyne both need the main OS thread.
func init() { runtime.LockOSThread() }

func main() {
	args := os.Args[1:]
	cmd := "gui"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "gui":
		if len(args) > 0 {
			err = gui.RunWithJob(args[0])
		} else {
			gui.Run()
		}
	case "blend":
		err = cli.Blend(args)
	case "segment":
		err = cli.Segment(args)
	case "detect":
		err = cli.Detect(args)
	case "-h", "-help", "--help", "help":
		fmt.Print(cli.Usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, cli.Usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
