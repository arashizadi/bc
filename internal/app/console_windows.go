//go:build windows

package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// ownConsole gives a shell a console window of its own instead of sharing bc's.
func ownConsole(cmd *exec.Cmd) {
	switch strings.ToLower(filepath.Base(cmd.Path)) {
	case "pwsh.exe", "powershell.exe", "cmd.exe":
		if cmd.SysProcAttr == nil { // not for a batch file, which runs through cmd.exe too
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
		}
	}
}
