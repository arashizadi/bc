package ops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDelete_TreeWithProgressAndDone(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "d")
	mustMkdir(t, filepath.Join(d, "sub"))
	mustWrite(t, filepath.Join(d, "a.txt"), "12345")
	mustWrite(t, filepath.Join(d, "sub", "b.txt"), "123")
	f := filepath.Join(root, "f.txt")
	mustWrite(t, f, "xy")
	var last Progress
	var done []string
	err := DeleteWithControl([]string{d, f}, Control{
		Progress: func(p Progress) { last = p },
		Done:     func(s string) { done = append(done, s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{d, f} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s still exists", p)
		}
	}
	if last.DoneBytes != 10 || last.TotalBytes != 10 || last.DoneItems != 2 || len(done) != 2 {
		t.Fatalf("progress=%+v done=%v", last, done)
	}
}

func TestDelete_CancelStopsBetweenFiles(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "d")
	mustMkdir(t, d)
	for _, n := range []string{"a", "b", "c"} {
		mustWrite(t, filepath.Join(d, n), n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := DeleteWithControl([]string{d}, Control{Ctx: ctx}); !errors.Is(err, ErrCanceled) {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(d); len(entries) != 3 {
		t.Fatalf("a canceled delete must stop before removing anything: %v", entries)
	}
}

func TestDelete_PauseBlocks(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	mustWrite(t, f, "x")
	gate := NewPauseGate()
	gate.SetPaused(true)
	done := make(chan error, 1)
	go func() { done <- DeleteWithControl([]string{f}, Control{Pause: gate}) }()
	select {
	case <-done:
		t.Fatal("delete ran while paused")
	case <-time.After(100 * time.Millisecond):
	}
	gate.SetPaused(false)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDelete_LinkIsRemovedNotItsTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	mustMkdir(t, target)
	mustWrite(t, filepath.Join(target, "precious.txt"), "keep")
	link := filepath.Join(root, "link")
	if runtime.GOOS == "windows" {
		// A directory junction: Lstat may report it as a folder, so it must not be entered.
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("mklink /J failed: %v %s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if err := DeleteWithControl([]string{link}, Control{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("link should be gone: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(target, "precious.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("the link's target must be untouched: %q %v", b, err)
	}
}

func TestDelete_ReadOnlyFile(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "ro.txt")
	mustWrite(t, f, "x")
	if err := os.Chmod(f, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := DeleteWithControl([]string{f}, Control{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f); !os.IsNotExist(err) {
		t.Fatal("read-only file should be deleted")
	}
}

func TestDelete_RefusesRoots(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	if err := DeleteWithControl([]string{root}, Control{}); err == nil {
		t.Fatal("deleting a root must be refused")
	}
}

func TestVerifyCopies_ComparesEveryFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "d")
	mustMkdir(t, filepath.Join(src, "sub"))
	mustWrite(t, filepath.Join(src, "a.bin"), "aaaa")
	mustWrite(t, filepath.Join(src, "sub", "b.bin"), "bbbb")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	if err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}, Control{Verify: true}); err != nil {
		t.Fatal(err)
	}
	r := newRunner(Control{})
	mustWrite(t, filepath.Join(root, "x"), "one")
	mustWrite(t, filepath.Join(root, "y"), "two")
	if err := r.verifyCopy(filepath.Join(root, "x"), filepath.Join(root, "y")); err == nil {
		t.Fatal("different contents must fail verification")
	}
}
