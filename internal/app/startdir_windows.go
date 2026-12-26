//go:build windows

package app

import (
	"os"
	"unsafe"

	"github.com/arashizadi/bc/internal/ops"

	"golang.org/x/sys/windows"
)

// startFolder returns the folder to show first. The Start menu starts store apps in
// System32, which nobody asked for; a shell that is there did.
func startFolder(wd, home string) string {
	return chooseStartFolder(wd, home, aloneInConsole())
}

func chooseStartFolder(wd, home string, ownConsole bool) string {
	sys, err := windows.GetSystemDirectory()
	if err != nil || !ownConsole || !ops.SamePath(wd, sys) {
		return wd
	}
	if _, err := os.Stat(home); err != nil {
		return wd
	}
	return home
}

// aloneInConsole reports whether bc is the only program in its console: it was not started
// from a shell.
func aloneInConsole() bool {
	var pids [2]uint32
	n, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList").
		Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1
}
