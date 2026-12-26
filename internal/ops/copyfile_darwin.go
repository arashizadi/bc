//go:build darwin

package ops

import (
	"os"

	"golang.org/x/sys/unix"
)

// platformCopy clones the file on APFS (instant, no extra space until either copy changes,
// and it keeps extended attributes such as the quarantine flag). Other file systems fall
// back to the portable copy.
func (r *runner) platformCopy(src, dst string, info os.FileInfo) (handled bool, err error) {
	// A clone cannot be interrupted, so honor a pause or cancel before it starts.
	if err := r.checkpoint(); err != nil {
		return true, err
	}
	if err := unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW); err != nil {
		return false, nil
	}
	r.addBytes(info.Size())
	if r.syncWrites {
		if err := syncFile(dst); err != nil {
			return true, err
		}
	}
	return true, nil
}
