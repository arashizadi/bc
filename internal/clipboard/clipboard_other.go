//go:build !windows

package clipboard

import (
	"os"
	"os/exec"
	"runtime"
)

func write(text string) error {
	if runtime.GOOS == "darwin" {
		return runWith(text, []string{"pbcopy"})
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if err := runWith(text, []string{"wl-copy"}); err == nil {
			return nil
		}
	}
	return runWith(text, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
}

func read() (string, error) {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		cmd = exec.Command("pbpaste")
	case os.Getenv("WAYLAND_DISPLAY") != "":
		cmd = exec.Command("wl-paste", "--no-newline")
	default:
		cmd = exec.Command("xclip", "-selection", "clipboard", "-o")
	}
	out, err := cmd.Output()
	return string(out), err
}
