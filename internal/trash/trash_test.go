package trash

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMove_RefusesRoot(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	if err := Move(root); err == nil {
		t.Fatal("trashing a root must be refused")
	}
}

// TestMove_RealTrash sends a temp file to the real trash. It is opt-in on Windows and macOS
// (BC_TEST_REAL_TRASH=1) because it leaves an item in the user's Recycle Bin / Trash.
func TestMove_RealTrash(t *testing.T) {
	if runtime.GOOS != "linux" && os.Getenv("BC_TEST_REAL_TRASH") != "1" {
		t.Skip("set BC_TEST_REAL_TRASH=1 to exercise the platform trash")
	}
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_DATA_HOME", t.TempDir())
	}
	f := filepath.Join(t.TempDir(), "bc-trash-test.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Move(f); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("file still present after trashing")
	}
	if runtime.GOOS == "linux" {
		info, _ := os.ReadFile(filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "info", "bc-trash-test.txt.trashinfo"))
		if !strings.Contains(string(info), "Path=") || !strings.Contains(string(info), "DeletionDate=") {
			t.Fatalf("trashinfo = %q", info)
		}
	}
}
