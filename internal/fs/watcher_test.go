package fs

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestWatcher_CoalescesChangesPerFolder(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	w, err := NewWatcher(250 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(dir)
	const files = 40
	for i := range files {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+".txt"), []byte("x"), 0o644); err != nil {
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
	// Windows may report a file once more when it reaches the disk, so a late one is fine.
	reports := 1
	for end := time.After(time.Second); end != nil; {
		select {
		case got := <-w.Changes:
			if got != filepath.Clean(dir) {
				t.Fatalf("change reported for %q", got)
			}
			reports++
		case <-end:
			end = nil
		}
	}
	if reports > files/10 {
		t.Fatalf("%d files were reported in %d parts", files, reports)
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
	case <-time.After(700 * time.Millisecond):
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

// A renamed folder is not told about it; its parent is.
func TestWatcher_FolderSwappedForAnother(t *testing.T) {
	top := t.TempDir()
	dir, spare := filepath.Join(top, "a"), filepath.Join(top, "b")
	for _, d := range []string{dir, spare} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w, err := NewWatcher(20 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(top, dir)
	reported := func(want, what string) {
		t.Helper()
		for end := time.After(5 * time.Second); ; {
			select {
			case got := <-w.Changes:
				if got == want {
					return
				}
			case <-end:
				t.Fatal(what, "was not reported")
			}
		}
	}
	reported(dir, "the folder's creation") // it is new, so it is listed once more
	if err := os.Rename(dir, filepath.Join(top, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(spare, dir); err != nil {
		t.Fatal(err)
	}
	reported(dir, "the swap")
	w.Watch(top, dir)
	time.Sleep(100 * time.Millisecond)
	for len(w.Changes) > 0 {
		<-w.Changes
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	reported(dir, "a file in the new folder")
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

// TestWatcher_LargeFolder covers folders with more entries than the system can watch.
func TestWatcher_LargeFolder(t *testing.T) {
	newWatcher := func(t *testing.T) *Watcher {
		w, err := NewWatcher(20 * time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		w.limit, w.pollEvery = 3, 30*time.Millisecond
		return w
	}
	fill := func(t *testing.T, dir, prefix string, n int) {
		for i := range n {
			if err := os.WriteFile(filepath.Join(dir, prefix+string(rune('a'+i))), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	polled := func(w *Watcher, dir string) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		_, ok := w.polled[dir]
		return ok
	}
	wait := func(t *testing.T, w *Watcher, dir string) {
		t.Helper()
		select {
		case got := <-w.Changes:
			if got != dir {
				t.Fatalf("change reported for %q", got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no change reported")
		}
	}
	quiet := func(dir string) { // nothing happened in dir lately
		old := time.Now().Add(-time.Hour)
		_ = os.Chtimes(dir, old, old)
	}

	t.Run("large from the start", func(t *testing.T) {
		dir := t.TempDir()
		fill(t, dir, "", 5)
		quiet(dir)
		w := newWatcher(t)
		w.Watch(dir)
		if !polled(w, dir) {
			t.Fatal("a large folder must be polled")
		}
		fill(t, dir, "new", 1)
		wait(t, w, dir)
		quiet(dir)
		wait(t, w, dir)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		wait(t, w, dir)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Removing the folder may have been noticed half-way, so forgetting it takes a turn.
		for end := time.Now().Add(5 * time.Second); polled(w, dir); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				break
			}
		}
		w.Watch(dir)
		fill(t, dir, "again", 1)
		wait(t, w, dir)
	})
	t.Run("grows while watched", func(t *testing.T) {
		dir := t.TempDir()
		quiet(dir)
		w := newWatcher(t)
		w.Watch(dir)
		if polled(w, dir) {
			t.Fatal("a small folder must be watched")
		}
		fill(t, dir, "", 5)
		wait(t, w, dir)
		for end := time.Now().Add(5 * time.Second); !polled(w, dir); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the folder outgrew the limit and must be polled")
			}
		}
		quiet(dir)
		wait(t, w, dir)
		w.Watch()
		if polled(w, dir) {
			t.Fatal("a folder that is no longer shown must not be polled")
		}
	})
}
