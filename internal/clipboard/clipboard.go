// Package clipboard writes text to the system clipboard: the Win32 clipboard on Windows,
// pbcopy on macOS, and wl-copy, xclip or xsel elsewhere. Over SSH the local machine's
// clipboard is the wrong one; callers use OSC 52 through the terminal instead.
package clipboard

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// ErrUnavailable means no clipboard tool or API was found.
var ErrUnavailable = errors.New("no system clipboard available")

// Write puts text on the system clipboard.
func Write(text string) error {
	return write(strings.ReplaceAll(text, "\x00", ""))
}

// Remote reports whether bc runs in an SSH session, where the system clipboard belongs to
// the server rather than the user's computer.
func Remote() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

// runWith pipes text into the first available command.
func runWith(text string, cmds ...[]string) error {
	for _, c := range cmds {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(path, c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	return ErrUnavailable
}
