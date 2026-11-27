//go:build !windows

package fs

import "os"

func attrsOf(os.FileInfo) (offline, hidden, system bool) { return false, false, false }

// IsCloudOnly reports a cloud placeholder whose content is not on this computer. Only
// Windows exposes this through file attributes.
func IsCloudOnly(os.FileInfo) bool { return false }

// Drive is a mount root with its type.
type Drive struct {
	Root  string
	Kind  string
	Ready bool
}

// Drives returns the file system root.
func Drives() []Drive {
	return []Drive{{Root: string(os.PathSeparator), Kind: "fixed", Ready: true}}
}

// isHiddenOnDisk is false here: Unix hides dot-names, which ReadDir checks itself.
func isHiddenOnDisk(os.FileInfo) bool { return false }
