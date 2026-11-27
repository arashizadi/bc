package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestCopy_ManySmallFilesInParallel(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "many")
	var want int64
	for i := range 60 {
		dir := src
		if i%10 == 0 {
			dir = filepath.Join(src, "d"+strconv.Itoa(i))
		}
		mustMkdir(t, dir)
		data := make([]byte, 100+i*37)
		want += int64(len(data))
		if err := os.WriteFile(filepath.Join(dir, "f"+strconv.Itoa(i)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	var last atomic.Value
	if err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst},
		Control{Progress: func(p Progress) { last.Store(p) }}); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, filepath.Join(dst, "many")); len(got) != len(tree(t, src)) {
		t.Fatalf("copied %d entries, want %d", len(got), len(tree(t, src)))
	}
	if p := last.Load().(Progress); p.DoneBytes != want || p.TotalBytes != want || p.DoneItems != 1 {
		t.Fatalf("final progress %+v, want %d bytes", p, want)
	}
}

func TestCopy_FolderKeepsItsModificationTime(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "old")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "a.txt"), "a")
	stamp := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dst, "old"))
	if err != nil || !fi.ModTime().Equal(stamp) {
		t.Fatalf("folder time = %v (%v), want %v", fi.ModTime(), err, stamp)
	}
}

func TestCopy_FileKeepsModificationTime(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.txt")
	mustWrite(t, src, "a")
	stamp := time.Date(2021, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dst, "a.txt")); !fi.ModTime().Equal(stamp) {
		t.Fatalf("file time = %v, want %v", fi.ModTime(), stamp)
	}
}

func TestCopy_CancelLargeFileRemovesPartial(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "big.bin")
	if err := os.WriteFile(src, make([]byte, 16<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(src)
	dst := filepath.Join(root, "out.bin")
	// Call the file copy itself with a canceled context, so the cancel is seen inside the
	// copy (CopyFile2's progress callback on Windows, the chunk loop elsewhere).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := newRunner(Control{Ctx: ctx})
	if err := r.copyFile(src, dst, info); !errors.Is(err, ErrCanceled) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("partial copy left behind: %v", err)
	}
}

func TestCopy_PausedCopyWaits(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "f.bin")
	if err := os.WriteFile(src, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	gate := NewPauseGate()
	gate.SetPaused(true)
	done := make(chan error, 1)
	go func() {
		done <- ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}, Control{Pause: gate})
	}()
	select {
	case err := <-done:
		t.Fatalf("copy ran while paused: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	gate.SetPaused(false)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "f.bin")); err != nil || fi.Size() != 1<<20 {
		t.Fatalf("copy incomplete: %v %v", fi, err)
	}
}

func TestCopy_WindowsKeepsMarkOfTheWebAndAttributes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("alternate data streams and attributes are NTFS features")
	}
	root := t.TempDir()
	src := filepath.Join(root, "setup.exe")
	mustWrite(t, src, "MZ")
	const zone = "[ZoneTransfer]\r\nZoneId=3\r\nHostUrl=https://example.com/setup.exe\r\n"
	if err := os.WriteFile(src+":Zone.Identifier", []byte(zone), 0o644); err != nil {
		t.Skipf("alternate data streams unavailable: %v", err)
	}
	setHidden(t, src)
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "setup.exe") + ":Zone.Identifier")
	if err != nil || string(got) != zone {
		t.Fatalf("Mark-of-the-Web lost: %q %v", got, err)
	}
	if !isHidden(t, filepath.Join(dst, "setup.exe")) {
		t.Fatal("hidden attribute lost")
	}
}
