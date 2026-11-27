//go:build windows || darwin

package ops

import "os"

// syncFile flushes a finished copy to disk (used before a move deletes its source).
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
