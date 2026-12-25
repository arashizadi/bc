package fs

import (
	"os"
	"path/filepath"
	"sync"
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

	old := time.Now().Add(-time.Hour) // nothing happened in other lately
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}
	w.Watch(other) // dir is no longer watched
	_ = os.WriteFile(filepath.Join(dir, "late.txt"), []byte("x"), 0o644)
	select {
	case got := <-w.Changes:
		t.Fatalf("unwatched folder reported: %q", got)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestWatcher_SteadyWritesAreStillReported(t *testing.T) {
	dir := t.TempDir()
	w, err := NewWatcher(300 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(dir)
	stop := time.After(6 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond) // never quiet for as long as the debounce
	defer tick.Stop()
	for i := 0; ; i++ {
		select {
		case <-w.Changes:
			return
		case <-stop:
			t.Fatal("steady writes kept the change from being reported")
		case <-tick.C:
			_ = os.WriteFile(filepath.Join(dir, "log.txt"), make([]byte, i), 0o644)
		}
	}
}

func TestWatcher_ReplacedFolderIsWatchedAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "build")
	mk := func() {
		// Windows frees the name only when the last handle of the old folder is closed.
		var err error
		for range 100 {
			if err = os.Mkdir(dir, 0o755); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(err)
	}
	mk()
	w, err := NewWatcher(50 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(dir)
	reported := func(what string) {
		t.Helper()
		select {
		case <-w.Changes:
		case <-time.After(5 * time.Second):
			t.Fatal(what, "was not reported")
		}
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	reported("removing the folder")
	mk()
	w.Watch(dir)
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	reported("a file in the new folder")
}

// Changing the watched folders while events pour in used to deadlock.
func TestWatcher_ChangesOfFoldersDuringEvents(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	w, err := NewWatcher(10 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(a)
	stop := make(chan struct{})
	var writers sync.WaitGroup
	defer writers.Wait() // or they would put files back while the test's folders are removed
	defer close(stop)
	for i := range 4 {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = os.WriteFile(filepath.Join(a, string(rune('a'+i))), []byte("x"), 0o644)
					_ = os.WriteFile(filepath.Join(b, string(rune('a'+i))), []byte("x"), 0o644)
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			w.Watch(b)
			w.Watch(a, b)
			w.Watch(a)
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("deadlock")
	}
}

// What happens between asking for a folder and the watch being in place is not lost.
func TestWatcher_ReportsChangesMadeBeforeTheWatchStarted(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	w, err := NewWatcher(20 * time.Millisecond)
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()

	w.applyMu.Lock() // the watch cannot start yet
	w.WatchLater(dir)
	if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0o600); err != nil {
		w.applyMu.Unlock()
		t.Fatal(err)
	}
	w.applyMu.Unlock()
	select {
	case got := <-w.Changes:
		if got != dir {
			t.Fatalf("reported %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the change was never reported")
	}
}

// Opening a folder nothing happens in must not list it a second time.
func TestWatcher_QuietFolderIsNotReported(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	w, err := NewWatcher(20 * time.Millisecond)
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	w.Watch(dir)
	select {
	case got := <-w.Changes:
		t.Fatalf("reported %q", got)
	case <-time.After(300 * time.Millisecond):
	}
}
