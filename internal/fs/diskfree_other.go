//go:build !windows

package fs

import "golang.org/x/sys/unix"

// DiskFree returns the bytes the current user may still write to the disk holding path.
func DiskFree(path string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
