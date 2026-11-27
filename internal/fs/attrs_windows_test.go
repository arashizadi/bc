//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDrives_ListsTheSystemDriveWithoutProbing(t *testing.T) {
	sys := strings.ToUpper(os.Getenv("SystemDrive")) + `\`
	for _, d := range Drives() {
		if strings.EqualFold(d.Root, sys) {
			if d.Kind != "fixed" || !d.Ready {
				t.Fatalf("system drive = %+v", d)
			}
			return
		}
	}
	t.Fatalf("system drive %s missing from %+v", sys, Drives())
}

// SetOffline marks a file like an online-only placeholder (FILE_ATTRIBUTE_OFFLINE can be
// set directly; the cloud attributes only by a sync provider).
func SetOffline(t *testing.T, path string) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, a|windows.FILE_ATTRIBUTE_OFFLINE); err != nil {
		t.Skipf("cannot set the offline attribute: %v", err)
	}
}

func TestReadDir_MarksOnlineOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "cloud.docx")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "local.txt"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	SetOffline(t, f)
	entries, err := ReadDir(dir, true, SortName, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if want := e.Name == "cloud.docx"; e.CloudOnly != want {
			t.Fatalf("%s CloudOnly=%v", e.Name, e.CloudOnly)
		}
	}
}
