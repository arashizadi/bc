// Package trash moves files to the platform's recoverable trash instead of deleting them
// (RFC E3): the Recycle Bin on Windows, ~/.Trash on macOS, and the freedesktop.org Trash
// specification elsewhere.
package trash

import (
	"errors"
	"fmt"
	"path/filepath"
)

// ErrUnavailable means the item cannot be trashed (for example it lives on a different
// file system than the trash); the caller may offer a permanent delete instead.
var ErrUnavailable = errors.New("trash is not available for this item")

// Move sends path to the trash.
func Move(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if filepath.Dir(abs) == abs {
		return fmt.Errorf("refusing to trash root %s", abs)
	}
	return moveToTrash(abs)
}
