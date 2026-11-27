//go:build !windows

package ops

import "os"

// syncDir flushes a folder's entries, so files created in it survive a power cut.
func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}
