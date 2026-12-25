//go:build darwin

package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// unrecyclable explains why abs cannot be moved into ~/.Trash, or returns "".
func unrecyclable(abs string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "no home folder: " + err.Error()
	}
	if !sameDevice(filepath.Dir(abs), filepath.Join(home, ".Trash")) {
		return "on a different drive than the Trash"
	}
	return ""
}

// moveOne renames abs into ~/.Trash, choosing a unique name like Finder does.
func moveOne(abs string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".Trash")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	base := filepath.Base(abs)
	dst := filepath.Join(dir, base)
	if _, err := os.Lstat(dst); err == nil {
		dst = trashName(dir, base, time.Now())
	}
	// Never replace an item in the trash, not even one bc may not see or that arrives now.
	for range 100 {
		err = unix.RenameatxNp(unix.AT_FDCWD, abs, unix.AT_FDCWD, dst, unix.RENAME_EXCL)
		if !errors.Is(err, unix.EEXIST) {
			break
		}
		dst = trashName(dir, base, time.Now())
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}
