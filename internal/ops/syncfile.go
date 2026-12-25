//go:build windows || darwin

package ops

import (
	"errors"
	"os"
)

// syncFile flushes a finished copy to disk (used before a move deletes its source).
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrPermission) {
		// The copy of a read-only file (such as everything in .git/objects) is read-only
		// too, and flushing needs write access: allow it for the moment.
		info, serr := os.Stat(path)
		if serr != nil {
			return err
		}
		if cerr := os.Chmod(path, info.Mode().Perm()|0o200); cerr != nil {
			return err
		}
		defer os.Chmod(path, info.Mode().Perm()) // after the file is closed
		f, err = os.OpenFile(path, os.O_RDWR, 0)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
