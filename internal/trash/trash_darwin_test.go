//go:build darwin

package trash

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMove_SameNameTwice uses a home folder of its own, so the real Trash stays untouched.
func TestMove_SameNameTwice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	src := t.TempDir()
	want := map[string]bool{"one": true, "two": true, "three": true}
	for text := range want {
		p := filepath.Join(src, "notes.txt")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Move(p); err != nil {
			t.Fatal(err)
		}
	}
	items, err := list()
	if err != nil || len(items) != len(want) {
		t.Fatalf("items = %v, %v", items, err)
	}
	for _, it := range items {
		b, err := os.ReadFile(filepath.Join(home, ".Trash", it.Name))
		if err != nil || !want[string(b)] {
			t.Fatalf("%s holds %q, %v", it.Name, b, err)
		}
		delete(want, string(b))
	}
}
