package trash

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestore_ToOriginalOrFolderWithoutReplacing(t *testing.T) {
	bin := t.TempDir()
	home := t.TempDir()
	data := filepath.Join(bin, "R1")
	if err := os.WriteFile(data, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(home, "docs", "a.txt")
	it := Item{ID: filepath.Join(bin, "I1"), Name: "a.txt", OriginalPath: orig, data: data}
	got, err := Restore(it, "")
	if err != nil || got != orig {
		t.Fatalf("restore = %q, %v", got, err)
	}
	// A second item with the same origin must not replace the first.
	data2 := filepath.Join(bin, "R2")
	if err := os.WriteFile(data2, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Restore(Item{Name: "a.txt", OriginalPath: orig, data: data2}, "")
	if err != nil || got != filepath.Join(home, "docs", "a (restored).txt") {
		t.Fatalf("second restore = %q, %v", got, err)
	}
	if _, err := Restore(Item{Name: "z", data: data2}, ""); err != ErrNoOriginal {
		t.Fatalf("unknown origin needs a folder: %v", err)
	}
}

func TestSortNewest(t *testing.T) {
	now := time.Now()
	items := []Item{{Name: "old", Deleted: now.Add(-time.Hour)}, {Name: "new", Deleted: now}, {Name: "mid", Deleted: now.Add(-time.Minute)}}
	sortNewest(items)
	if items[0].Name != "new" || items[2].Name != "old" {
		t.Fatalf("order = %v", items)
	}
}
