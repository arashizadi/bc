//go:build windows

package trash

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// The Recycle Bin keeps each deleted item as a pair in <drive>:\$Recycle.Bin\<user SID>\:
// $R<id><ext> is the item itself, $I<id><ext> holds where it came from and when:
//
//	int64 version (1: Vista-8.1, 2: Windows 10+), int64 size, int64 FILETIME deletion time,
//	v1: 260 UTF-16 characters of path; v2: int32 length, then that many UTF-16 characters.

// binRoots lists the current user's Recycle Bin folders on every local drive.
func binRoots() []string {
	var sid string
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		sid = u.User.Sid.String()
	}
	if sid == "" {
		return nil
	}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		r16, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(r16) != windows.DRIVE_FIXED {
			continue // removable and network drives have no Recycle Bin
		}
		dir := filepath.Join(root, "$Recycle.Bin", sid)
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

func list() ([]Item, error) {
	var items []Item
	for _, dir := range binRoots() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "$I") {
				continue
			}
			info := filepath.Join(dir, e.Name())
			it, err := parseInfo(info)
			if err != nil {
				continue
			}
			it.data = filepath.Join(dir, "$R"+e.Name()[2:])
			fi, err := os.Lstat(it.data)
			if err != nil {
				continue // the data is gone (emptied); not restorable
			}
			it.IsDir = fi.IsDir()
			items = append(items, it)
		}
	}
	return items, nil
}

func parseInfo(path string) (Item, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Item{}, err
	}
	if len(b) < 24 {
		return Item{}, errors.New("short $I file")
	}
	version := binary.LittleEndian.Uint64(b[0:8])
	size := int64(binary.LittleEndian.Uint64(b[8:16]))
	ft := windows.Filetime{LowDateTime: binary.LittleEndian.Uint32(b[16:20]), HighDateTime: binary.LittleEndian.Uint32(b[20:24])}
	var chars []uint16
	switch version {
	case 1:
		raw := b[24:]
		for i := 0; i+1 < len(raw) && i < 520; i += 2 {
			chars = append(chars, binary.LittleEndian.Uint16(raw[i:]))
		}
	case 2:
		if len(b) < 28 {
			return Item{}, errors.New("short $I file")
		}
		n := int(binary.LittleEndian.Uint32(b[24:28]))
		raw := b[28:]
		for i := 0; i < n && 2*i+1 < len(raw); i++ {
			chars = append(chars, binary.LittleEndian.Uint16(raw[2*i:]))
		}
	default:
		return Item{}, errors.New("unknown $I version")
	}
	for i, c := range chars {
		if c == 0 {
			chars = chars[:i]
			break
		}
	}
	orig := string(utf16.Decode(chars))
	return Item{
		ID: path, Name: filepath.Base(orig), OriginalPath: orig,
		Deleted: time.Unix(0, ft.Nanoseconds()), Size: size,
	}, nil
}

// cleanup removes the $I record once the item was restored or purged.
func cleanup(it Item) { _ = os.Remove(it.ID) }
