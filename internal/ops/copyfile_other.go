//go:build !windows && !darwin

package ops

import "os"

// platformCopy has no special path here: the portable copy's io.CopyN already lets Linux
// use copy_file_range (reflinks on Btrfs and XFS, server-side copies on NFS 4.2/SMB).
func (r *runner) platformCopy(string, string, os.FileInfo) (handled bool, err error) {
	return false, nil
}
