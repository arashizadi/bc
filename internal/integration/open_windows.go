//go:build windows

package integration

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// openWithOS opens path through ShellExecute so cmd.exe never parses the file name.
func openWithOS(path string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, dir, windows.SW_SHOWNORMAL)
}
