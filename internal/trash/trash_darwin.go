//go:build darwin

package trash

import (
	"errors"
	"os"
	"path/filepath"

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
	return moveInto(dir, abs, func(from, to string) error {
		err := unix.RenameatxNp(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_EXCL)
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
			return errNoExclusive // the volume does not have it
		}
		return err
	})
}
