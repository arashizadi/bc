//go:build !windows && !darwin

package trash

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// trashDir follows the freedesktop.org Trash specification ($XDG_DATA_HOME/Trash).
func trashDir() (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(data, "Trash"), nil
}

// unrecyclable explains why abs cannot be moved into the home trash, or returns "".
func unrecyclable(abs string) string {
	dir, err := trashDir()
	if err != nil {
		return "no trash folder: " + err.Error()
	}
	if !sameDevice(filepath.Dir(abs), dir) {
		return "on a different drive than the trash"
	}
	return ""
}

// moveOne writes the .trashinfo record first (as the spec requires), then renames
// the item into Trash/files. Items on another file system are reported as unavailable.
func moveOne(abs string) error {
	dir, err := trashDir()
	if err != nil {
		return err
	}
	files, info := filepath.Join(dir, "files"), filepath.Join(dir, "info")
	for _, d := range []string{files, info} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(abs)
	name := base
	var infoFile *os.File
	for i := 1; ; i++ {
		f, err := os.OpenFile(filepath.Join(info, name+".trashinfo"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if _, lerr := os.Lstat(filepath.Join(files, name)); os.IsNotExist(lerr) {
				infoFile = f
				break
			}
			// An item without its record is still someone's data: never replace it.
			f.Close()
			_ = os.Remove(f.Name())
		} else if !os.IsExist(err) {
			return err
		}
		ext := filepath.Ext(base)
		name = strings.TrimSuffix(base, ext) + "." + strconv.Itoa(i) + ext
	}
	escaped := (&url.URL{Path: abs}).EscapedPath()
	_, err = fmt.Fprintf(infoFile, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", escaped, time.Now().Format("2006-01-02T15:04:05"))
	infoFile.Close()
	if err != nil {
		_ = os.Remove(infoFile.Name())
		return err
	}
	if err := os.Rename(abs, filepath.Join(files, name)); err != nil {
		_ = os.Remove(infoFile.Name())
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}
