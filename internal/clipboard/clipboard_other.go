//go:build !windows

package clipboard

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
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
	cmd.Env = clipboardEnv(cmd.Environ())
	out, err := cmd.Output()
	return string(out), err
}

// clipboardEnv returns env for a clipboard tool. pbcopy and pbpaste take text for Mac Roman
// unless the locale says UTF-8, and a terminal may not set one.
func clipboardEnv(env []string) []string {
	if runtime.GOOS != "darwin" {
		return env
	}
	return append(env, "LC_ALL=en_US.UTF-8")
}

// runWith pipes text into the first available command.
func runWith(text string, cmds ...[]string) error {
	for _, c := range cmds {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(path, c[1:]...)
		cmd.Env = clipboardEnv(cmd.Environ())
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	return ErrUnavailable
}
