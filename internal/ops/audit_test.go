package ops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// within fails the test when f does not return quickly (an endless copy).
func within(t *testing.T, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("did not finish")
		return nil
	}
}

// linkDir makes a folder link: a junction on Windows (which needs no privilege).
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("no junctions here: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestMoveAcrossDrives_ReadOnlyFile(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "a.txt"), filepath.Join(t.TempDir(), "a.txt")
	mustWrite(t, src, "data")
	if err := os.Chmod(src, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dst, 0o644); os.Chmod(src, 0o644) })
	r := newRunner(Control{})
	r.syncWrites = true // what a move to another drive does
	if err := r.copyPath(src, dst); err != nil {
		t.Fatalf("read-only files must survive a move across drives: %v", err)
	}
	if info, err := os.Stat(dst); err != nil || info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("the copy should be read-only too: %v %v", info.Mode(), err)
	}
}

func TestCopyFile_NeverTouchesAnExistingFile(t *testing.T) {
	for _, platform := range []bool{true, false} {
		platformCopyEnabled = platform
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		mustWrite(t, src, "new")
		mustWrite(t, dst, "theirs")
		info, _ := os.Stat(src)
		if err := newRunner(Control{}).copyFile(src, dst, info); !errors.Is(err, fs.ErrExist) {
			t.Errorf("platform=%v: err = %v, want \"exists\"", platform, err)
		}
		if b, _ := os.ReadFile(dst); string(b) != "theirs" {
			t.Errorf("platform=%v: the file that took the name is now %q", platform, b)
		}
	}
	platformCopyEnabled = true
}

func TestCopy_FolderLinks(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	mustMkdir(t, filepath.Join(src, "sub"))
	mustWrite(t, filepath.Join(src, "sub", "a.txt"), "a")
	mustMkdir(t, filepath.Join(root, "other"))
	mustWrite(t, filepath.Join(root, "other", "b.txt"), "b")
	linkDir(t, filepath.Join(root, "other"), filepath.Join(src, "elsewhere"))
	linkDir(t, src, filepath.Join(src, "sub", "back")) // a loop
	dst := filepath.Join(t.TempDir(), "out")
	mustMkdir(t, dst)
	var notes []string
	err := within(t, func() error {
		return ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}, Control{Note: func(s string) { notes = append(notes, s) }})
	})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "src", "elsewhere", "b.txt")); err != nil || string(b) != "b" {
		t.Fatalf("content behind the link: %q %v", b, err)
	}
	if runtime.GOOS == "windows" && (len(notes) != 1 || !strings.Contains(notes[0], "back")) {
		t.Fatalf("the looping link should be reported: %v", notes)
	}
}

func TestCopy_IntoItselfThroughALink(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	mustMkdir(t, filepath.Join(a, "sub"))
	mustWrite(t, filepath.Join(a, "f.txt"), "f")
	link := filepath.Join(root, "link")
	linkDir(t, filepath.Join(a, "sub"), link)
	err := within(t, func() error { return ExecuteTask(Task{Type: TaskCopy, Sources: []string{a}, Target: link}) })
	if err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Fatalf("err = %v", err)
	}
	// The same file through a link is the same file.
	mustWrite(t, filepath.Join(a, "sub", "x.txt"), "x")
	err = ExecuteTask(Task{Type: TaskMove, Sources: []string{filepath.Join(a, "sub", "x.txt")}, Target: link, ConflictPolicy: ConflictOverwrite})
	if err == nil {
		t.Fatal("moving a file onto itself should be refused")
	}
	if b, _ := os.ReadFile(filepath.Join(a, "sub", "x.txt")); string(b) != "x" {
		t.Fatalf("file lost: %q", b)
	}
}

func TestReplace_LockedOldVersionStillFinishesTheMove(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to delete open files")
	}
	src, dst := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(src, "app.exe"), "v2")
	mustMkdir(t, filepath.Join(dst, "x"))
	old := filepath.Join(dst, "app.exe")
	mustWrite(t, old, "v1")
	// Go opens files so that they can be renamed and deleted; a file in a folder that is
	// some process's working directory cannot be removed, so fake the failure instead.
	le := &LeftoverError{Dst: old, Path: old + ".old", Err: errors.New("in use")}
	var notes []string
	r := newRunner(Control{Note: func(s string) { notes = append(notes, s) }})
	if !r.leftover(le) || len(notes) != 1 || !strings.Contains(notes[0], ".old") {
		t.Fatalf("a leftover is a remark, not a failure: %v", notes)
	}
	if r.leftover(errors.New("other")) || r.leftover(nil) {
		t.Fatal("only leftovers count")
	}
}

func TestCancel_DoesNotWaitForTheSizeOfTheTree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := treeSize(ctx, t.TempDir()); n != 0 {
		t.Fatalf("size = %d", n)
	}
}
