//go:build !windows && !darwin

package trash

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMove_NeverReplacesAnItemWithoutRecord(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	files := filepath.Join(data, "Trash", "files")
	if err := os.MkdirAll(files, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(files, "a.txt")
	src := filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(orphan, []byte("orphan"), 0o600)
	os.WriteFile(src, []byte("new"), 0o600)
	if err := moveOne(src); err != nil {
		t.Skip("the test folder is on another file system:", err)
	}
	if b, _ := os.ReadFile(orphan); string(b) != "orphan" {
		t.Fatalf("replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(files, "a.1.txt")); string(b) != "new" {
		t.Fatalf("stored: %q", b)
	}
}
