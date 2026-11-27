//go:build !windows

package trash

import (
	"os"
	"path/filepath"
	"syscall"
)

// moveAll trashes each item in turn (the trash is a folder, so each move is a rename).
func moveAll(abs []string) error {
	var failed []string
	var first error
	for _, p := range abs {
		if err := moveOne(p); err != nil {
			failed = append(failed, p)
			if first == nil {
				first = err
			}
		}
	}
	if len(failed) > 0 {
		return &BatchError{Failed: failed, Err: first}
	}
	return nil
}

// sameDevice reports whether a and b are on the same file system; a missing path is
// compared through its nearest existing parent. Unknown answers count as "same".
func sameDevice(a, b string) bool {
	da, okA := deviceOf(a)
	db, okB := deviceOf(b)
	return !okA || !okB || da == db
}

func deviceOf(p string) (uint64, bool) {
	for {
		fi, err := os.Lstat(p)
		if err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				return uint64(st.Dev), true //nolint:unconvert // int32 on some platforms
			}
			return 0, false
		}
		parent := filepath.Dir(p)
		if parent == p {
			return 0, false
		}
		p = parent
	}
}
