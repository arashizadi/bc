//go:build windows

package trash

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// shFileOpStruct mirrors SHFILEOPSTRUCTW.
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete          = 0x0003
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
	// fofWantNukeWarning makes the shell ask before it destroys an item it cannot recycle.
	// Without it, FOF_NOCONFIRMATION deletes such items permanently and silently. bc checks
	// recyclability itself first (Check); this is the backstop for cases it cannot see.
	fofWantNukeWarning = 0x4000

	// maxShellPath is the longest path SHFileOperation accepts.
	maxShellPath = 259
)

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// moveAll sends every item to the Recycle Bin with one SHFileOperation call.
func moveAll(abs []string) error {
	// pFrom is a list of NUL-terminated paths ending with an extra NUL.
	var from []uint16
	for _, p := range abs {
		u, err := windows.UTF16FromString(p)
		if err != nil {
			return err
		}
		from = append(from, u...)
	}
	from = append(from, 0)
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	left := stillPresent(abs)
	switch {
	case len(left) == 0:
		return nil
	case r != 0:
		return &BatchError{Failed: left, Err: fmt.Errorf("%w: SHFileOperation failed (0x%x) for %s", ErrUnavailable, r, shortList(left))}
	case op.fAnyOperationsAborted != 0:
		return &BatchError{Failed: left, Err: fmt.Errorf("%w: canceled for %s", ErrUnavailable, shortList(left))}
	}
	return &BatchError{Failed: left, Err: fmt.Errorf("%w: still present: %s", ErrUnavailable, shortList(left))}
}

// unrecyclable explains why Windows would delete abs permanently instead of recycling it,
// or returns "" when it is expected to land in the Recycle Bin.
func unrecyclable(abs string) string {
	if len(abs) > maxShellPath {
		return "path is longer than the Recycle Bin supports"
	}
	if policyNoRecycle() {
		return "the Recycle Bin is turned off by policy"
	}
	root, err := volumePath(abs)
	if err != nil {
		return "" // unknown: the shell decides, and warns before destroying anything
	}
	r16, _ := windows.UTF16PtrFromString(root)
	switch windows.GetDriveType(r16) {
	case windows.DRIVE_REMOTE:
		return "network drive (no Recycle Bin)"
	case windows.DRIVE_REMOVABLE:
		return "removable drive (no Recycle Bin)"
	case windows.DRIVE_CDROM:
		return "optical drive"
	case windows.DRIVE_RAMDISK:
		return "RAM disk (no Recycle Bin)"
	}
	if strings.HasPrefix(root, `\\`) && !strings.HasPrefix(root, `\\?\`) {
		return "network share (no Recycle Bin)"
	}
	guid := volumeGUID(root)
	if guid == "" {
		return ""
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket\Volume\`+guid, registry.QUERY_VALUE)
	if err != nil {
		return "" // never configured: defaults apply (enabled)
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("NukeOnDelete"); err == nil && v != 0 {
		return "the Recycle Bin is turned off for this drive"
	}
	if mb, _, err := k.GetIntegerValue("MaxCapacity"); err == nil && mb > 0 && largerThan(abs, int64(mb)<<20, time.Second) {
		return fmt.Sprintf("larger than this drive's Recycle Bin (%d MB)", mb)
	}
	return ""
}

// policyNoRecycle reports the "Do not move deleted files to the Recycle Bin" policy.
func policyNoRecycle() bool {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetIntegerValue("NoRecycleFiles")
		k.Close()
		if err == nil && v != 0 {
			return true
		}
	}
	return false
}

// volumePath returns the mount point holding abs ("C:\", a mounted folder, or a share root).
func volumePath(abs string) (string, error) {
	p16, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p16, &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}

// volumeGUID returns "{...}" for a local volume mount point, or "".
func volumeGUID(root string) string {
	r16, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(r16, &buf[0], uint32(len(buf))); err != nil {
		return ""
	}
	name := windows.UTF16ToString(buf) // \\?\Volume{GUID}\
	i, j := strings.IndexByte(name, '{'), strings.IndexByte(name, '}')
	if i < 0 || j < i {
		return ""
	}
	return name[i : j+1]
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
