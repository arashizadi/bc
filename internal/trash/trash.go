// Package trash moves files to the platform's recoverable trash instead of deleting them
// (RFC E3): the Recycle Bin on Windows, ~/.Trash on macOS, and the freedesktop.org Trash
// specification elsewhere.
package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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

// errNoExclusive is returned by a rename that cannot promise to leave its target alone.
var errNoExclusive = errors.New("exclusive rename is not supported")

// moveInto moves abs into dir under a name that is free, without ever replacing an item
// that is there, not even one bc may not see or that arrives now. rename must fail with
// os.ErrExist when its target exists, or with errNoExclusive when it cannot tell.
func moveInto(dir, abs string, rename func(from, to string) error) error {
	base := filepath.Base(abs)
	dst := filepath.Join(dir, base)
	if _, err := os.Lstat(dst); err == nil {
		dst = trashName(dir, base, time.Now())
	}
	var err error
	for range 100 {
		err = rename(abs, dst)
		if errors.Is(err, errNoExclusive) {
			// Second best: look first. Only a name that is surely free will do.
			switch _, lerr := os.Lstat(dst); {
			case lerr == nil:
				err = os.ErrExist
			case errors.Is(lerr, os.ErrNotExist):
				err = os.Rename(abs, dst)
			default:
				err = lerr
			}
		}
		if !errors.Is(err, os.ErrExist) {
			break
		}
		dst = trashName(dir, base, time.Now())
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// trashName returns a path in dir for an item called base that nothing uses yet, named the
// way Finder does it ("notes 14.05.31.txt"). A rename replaces what is at its target, so
// a name that is taken would destroy an item that is already in the trash.
func trashName(dir, base string, now time.Time) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, "" // ".env" is all name
	}
	for i := 1; ; i++ {
		name := stem + " " + now.Format("15.04.05")
		if i > 1 {
			name += " " + strconv.Itoa(i)
		}
		p := filepath.Join(dir, name+ext)
		if _, err := os.Lstat(p); err != nil {
			return p
		}
	}
}
