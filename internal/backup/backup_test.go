package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSet_AddOpenRestore(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(f, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := New(root, "replace")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(f, []byte("old")); err != nil {
		t.Fatal(err)
	}
	again, err := Open(s.Dir)
	if err != nil || len(again.Entries) != 1 || again.Entries[0].Original != f {
		t.Fatalf("open: %+v %v", again, err)
	}
	if done, _, err := again.Restore(); err != nil || len(done) != 1 {
		t.Fatalf("restore: %v %v", done, err)
	}
	if b, _ := os.ReadFile(f); string(b) != "old" {
		t.Fatalf("restored %q", b)
	}
}

func TestSet_RejectsBackupNamesWithSeparators(t *testing.T) {
	s := &Set{Dir: t.TempDir(), Entries: []Entry{{Original: filepath.Join(t.TempDir(), "x"), Backup: "../evil"}}}
	if _, _, err := s.Restore(); err == nil {
		t.Fatal("a manifest pointing outside its folder must be refused")
	}
}

func TestNew_UniqueFoldersAndPrune(t *testing.T) {
	root := t.TempDir()
	a, _ := New(root, "x")
	b, _ := New(root, "x")
	if a.Dir == b.Dir {
		t.Fatal("two sets in the same second need different folders")
	}
	old := filepath.Join(root, "20200101-000000-x")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	Prune(root, 10, 24*time.Hour)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("sets older than maxAge should be removed")
	}
	Prune(root, 1, 24*time.Hour)
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatalf("keep=1 should leave one set, got %d", len(entries))
	}
}
