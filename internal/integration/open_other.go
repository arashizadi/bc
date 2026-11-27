//go:build !windows

package integration

import (
	"fmt"
	"os/exec"
	"runtime"
)

func openerCommands(path string) []*exec.Cmd {
	if runtime.GOOS == "darwin" {
		return []*exec.Cmd{exec.Command("open", "--", path)}
	}
	return []*exec.Cmd{
		exec.Command("xdg-open", path),
		exec.Command("gio", "open", "--", path),
	}
}

func openWithOS(path string) error {
	var lastErr error
	for _, cmd := range openerCommands(path) {
		if err := cmd.Start(); err != nil {
			lastErr = err
			continue
		}
		// Reap the opener in the background so it does not linger as a zombie.
		go func() { _ = cmd.Wait() }()
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no opener command available")
	}
	return lastErr
}
