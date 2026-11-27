//go:build !windows

package monitor

import (
	"os"
	"syscall"
)

func diskUsage() (string, uint64, uint64) {
	path, _ := os.Getwd()
	if path == "" {
		path = "."
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return path, 0, 0
	}
	total := st.Blocks * uint64(st.Bsize) / 1024 / 1024
	free := st.Bavail * uint64(st.Bsize) / 1024 / 1024
	return path, total, free
}
