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

func setAttr(t *testing.T, path string, attr uint32) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, a|attr); err != nil {
		t.Fatal(err)
	}
}

func TestReadDir_HidesHiddenAndSystemItems(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"visible.txt", "desktop.ini", "secret.txt", ".dot"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "AppData"), 0o755); err != nil {
		t.Fatal(err)
	}
	setAttr(t, filepath.Join(dir, "desktop.ini"), windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM)
	setAttr(t, filepath.Join(dir, "secret.txt"), windows.FILE_ATTRIBUTE_SYSTEM)
	setAttr(t, filepath.Join(dir, "AppData"), windows.FILE_ATTRIBUTE_HIDDEN)
	names := func(show bool) []string {
		es, err := ReadDir(dir, show, SortName, true)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Name)
		}
		return out
	}
	if got := names(false); len(got) != 1 || got[0] != "visible.txt" {
		t.Fatalf("hidden off: %v", got)
	}
	if got := names(true); len(got) != 5 {
		t.Fatalf("hidden on should show everything: %v", got)
	}
}
