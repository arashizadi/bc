package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatcher_CoalescesChangesPerFolder(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	w, err := NewWatcher(100 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(dir)
	for i := range 5 {
		if err := os.WriteFile(filepath.Join(dir, string(rune('a'+i))+".txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(other, "ignored.txt"), []byte("x"), 0o644)

	select {
	case got := <-w.Changes:
		if got != filepath.Clean(dir) {
			t.Fatalf("change reported for %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change reported")
	}
	select {
	case got := <-w.Changes:
		t.Fatalf("burst should be coalesced, got extra event for %q", got)
	case <-time.After(400 * time.Millisecond):
	}

	w.Watch(other) // dir is no longer watched
	_ = os.WriteFile(filepath.Join(dir, "late.txt"), []byte("x"), 0o644)
	select {
	case got := <-w.Changes:
		t.Fatalf("unwatched folder reported: %q", got)
	case <-time.After(400 * time.Millisecond):
	}
}
