// Package trash moves files to the platform's recoverable trash instead of deleting them
// (RFC E3): the Recycle Bin on Windows, ~/.Trash on macOS, and the freedesktop.org Trash
// specification elsewhere.
package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrUnavailable means the item cannot be trashed (for example it lives on a different
// file system than the trash); the caller may offer a permanent delete instead.
var ErrUnavailable = errors.New("trash is not available for this item")

// Problem is an item that cannot go to the trash, with a short reason for the user.
type Problem struct {
	Path   string
	Reason string
}

// BatchError reports the items of a MoveAll call that are still in place.
type BatchError struct {
	Failed []string
	Err    error
}

func (e *BatchError) Error() string {
	return fmt.Sprintf("%d item(s) were not moved to the trash: %v", len(e.Failed), e.Err)
}

func (e *BatchError) Unwrap() error { return e.Err }

// Move sends path to the trash.
func Move(path string) error {
	return MoveAll([]string{path})
}

// MoveAll sends every path to the trash, in a single shell operation where the platform
// has one (Windows). Items that are still present afterwards are reported in a
// *BatchError; the others were trashed.
func MoveAll(paths []string) error {
	abs := make([]string, 0, len(paths))
	for _, p := range paths {
		a, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if filepath.Dir(a) == a {
			return fmt.Errorf("refusing to trash root %s", a)
		}
		if _, err := os.Lstat(a); err != nil {
			return err
		}
		abs = append(abs, a)
	}
	if len(abs) == 0 {
		return nil
	}
	return moveAll(abs)
}

// Check reports the items that cannot be moved to the trash and would be deleted
// permanently if forced. It changes nothing on disk. An empty result means every item is
// expected to be recoverable.
func Check(paths []string) []Problem {
	var out []Problem
	for _, p := range paths {
		a, err := filepath.Abs(p)
		if err != nil {
			out = append(out, Problem{Path: p, Reason: err.Error()})
			continue
		}
		if reason := unrecyclable(a); reason != "" {
			out = append(out, Problem{Path: p, Reason: reason})
		}
	}
	return out
}

// largerThan reports whether the files under path add up to more than limit bytes. It
// stops as soon as the answer is known, and gives up (false) after budget.
func largerThan(path string, limit int64, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	var total int64
	over := false
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if time.Now().After(deadline) {
			return filepath.SkipAll
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
			if total > limit {
				over = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	return over
}

// stillPresent returns the paths that exist after a trash operation.
func stillPresent(paths []string) []string {
	var left []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			left = append(left, p)
		}
	}
	return left
}

// shortList joins up to three names for an error message.
func shortList(paths []string) string {
	names := make([]string, 0, 3)
	for i, p := range paths {
		if i == 3 {
			names = append(names, fmt.Sprintf("+%d more", len(paths)-3))
			break
		}
		names = append(names, filepath.Base(p))
	}
	return strings.Join(names, ", ")
}
