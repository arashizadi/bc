//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Watches that end while their folders disappear used to close handles that were not
// theirs any more. The number of open handles must come back to where it was, and handles
// opened meanwhile must stay open.
func TestWatcher_ClosesOnlyItsOwnHandles(t *testing.T) {
	top := t.TempDir()
	handles := func() uint32 {
		var n uint32
		if err := getProcessHandleCount(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	round := func() {
		w, err := NewWatcher(time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		var mine []windows.Handle
		for i := range 30 {
			dir := filepath.Join(top, string(rune('a'+i%5)))
			_ = os.Mkdir(dir, 0o700)
			w.Watch(dir)
			_ = os.WriteFile(filepath.Join(dir, "x"), nil, 0o600)
			go os.RemoveAll(dir)
			w.Watch(top)
			h, err := windows.CreateEvent(nil, 1, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			mine = append(mine, h)
		}
		for _, h := range mine {
			if err := windows.CloseHandle(h); err != nil {
				t.Fatalf("someone else closed a handle: %v", err)
			}
		}
	}
	round() // threads and the like are created once
	before := handles()
	for range 20 {
		round()
	}
	for end := time.Now().Add(5 * time.Second); handles() > before+20; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("handles grew from %d to %d", before, handles())
		}
	}
}

func getProcessHandleCount(n *uint32) error {
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount").
		Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(n)))
	if r == 0 {
		return err
	}
	return nil
}
