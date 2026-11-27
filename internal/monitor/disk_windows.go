//go:build windows

package monitor

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func diskUsage() (string, uint64, uint64) {
	wd, _ := os.Getwd()
	if wd == "" {
		wd = `C:\`
	}
	vol := filepath.VolumeName(wd)
	root := vol + `\`
	if vol == "" {
		root = `C:\`
	}
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return root, 0, 0
	}
	var freeBytes, totalBytes, totalFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeBytes, &totalBytes, &totalFreeBytes); err != nil {
		return root, 0, 0
	}
	return root, totalBytes / 1024 / 1024, freeBytes / 1024 / 1024
}
