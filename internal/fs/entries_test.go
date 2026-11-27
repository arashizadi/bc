package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadDir_HiddenAndSortName(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "b.txt"), "b")
	mustWrite(t, filepath.Join(dir, "a.txt"), "a")
	mustWrite(t, filepath.Join(dir, ".hidden"), "h")

	entries, err := ReadDir(dir, false, SortName, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 visible entries, got %d", len(entries))
	}
	if entries[0].Name != "a.txt" || entries[1].Name != "b.txt" {
		t.Fatalf("unexpected order: %v, %v", entries[0].Name, entries[1].Name)
	}

	entries, err = ReadDir(dir, true, SortName, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected hidden included, got %d", len(entries))
	}
}

func TestReadDir_SortSizeDesc(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "small.txt"), "1")
	mustWrite(t, filepath.Join(dir, "big.txt"), "123456")

	entries, err := ReadDir(dir, true, SortSize, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].Name != "big.txt" {
		t.Fatalf("expected big first, got %s", entries[0].Name)
	}
}

func TestReadDir_SortTimeAsc(t *testing.T) {
	dir := t.TempDir()
	oldFile := filepath.Join(dir, "old.txt")
	newFile := filepath.Join(dir, "new.txt")
	mustWrite(t, oldFile, "o")
	time.Sleep(10 * time.Millisecond)
	mustWrite(t, newFile, "n")

	entries, err := ReadDir(dir, true, SortTime, true)
	if err != nil {
		t.Fatal(err)
	}
	if entries[0].Name != "old.txt" {
		t.Fatalf("expected old first by mod time asc, got %s", entries[0].Name)
	}
}

func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadDir_FollowsDirectoryLinks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	entries, err := ReadDir(root, true, SortName, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name == "link" {
			if !e.IsDir || !e.IsLink {
				t.Fatalf("link entry = %+v, want dir link", e)
			}
			return
		}
	}
	t.Fatal("link entry missing")
}
