//go:build darwin

package trash

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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
		ext := filepath.Ext(base)
		dst = filepath.Join(dir, fmt.Sprintf("%s %s%s", strings.TrimSuffix(base, ext), time.Now().Format("15.04.05"), ext))
	}
	if err := os.Rename(abs, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}
