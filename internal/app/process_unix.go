//go:build !windows

package app

import (
	"errors"
	"syscall"
)

// processAlive reports whether a process with this ID is running. When unsure (no
// permission to signal it), it answers true, so recovery leaves the files alone.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
