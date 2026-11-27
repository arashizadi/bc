//go:build windows

package fs

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	attrRecallOnDataAccess = 0x00400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	attrRecallOnOpen       = 0x00040000 // FILE_ATTRIBUTE_RECALL_ON_OPEN
)

// attrsOf reads the Windows attributes bc cares about from a FileInfo.
func attrsOf(info os.FileInfo) (offline, hidden, system bool) {
	d, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false, false, false
	}
	a := d.FileAttributes
	offline = a&(attrRecallOnDataAccess|attrRecallOnOpen|windows.FILE_ATTRIBUTE_OFFLINE) != 0
	return offline, a&windows.FILE_ATTRIBUTE_HIDDEN != 0, a&windows.FILE_ATTRIBUTE_SYSTEM != 0
}

// IsCloudOnly reports a cloud placeholder (OneDrive, iCloud, Dropbox "online-only" files):
// its content is not on this computer, and reading it downloads it.
func IsCloudOnly(info os.FileInfo) bool {
	offline, _, _ := attrsOf(info)
	return offline
}

// Drive is a drive letter with its type.
type Drive struct {
	Root  string // "C:\"
	Kind  string // "fixed", "removable", "network", "cdrom", "ramdisk", ""
	Ready bool   // false for network drives, which are not probed (they can hang)
}

// Drives lists the drive letters Windows reports, without touching the drives: probing an
// offline mapped drive can stall for many seconds.
func Drives() []Drive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		r16, _ := windows.UTF16PtrFromString(root)
		kind := ""
		switch windows.GetDriveType(r16) {
		case windows.DRIVE_FIXED:
			kind = "fixed"
		case windows.DRIVE_REMOVABLE:
			kind = "removable"
		case windows.DRIVE_REMOTE:
			kind = "network"
		case windows.DRIVE_CDROM:
			kind = "cdrom"
		case windows.DRIVE_RAMDISK:
			kind = "ramdisk"
		case windows.DRIVE_NO_ROOT_DIR:
			continue
		}
		out = append(out, Drive{Root: root, Kind: kind, Ready: kind != "network"})
	}
	return out
}

// isHiddenOnDisk reports the hidden or system attribute (how Explorer decides what to hide).
func isHiddenOnDisk(info os.FileInfo) bool {
	_, hidden, system := attrsOf(info)
	return hidden || system
}
