package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExecuteTask_OverwriteAncestorOfSourceIsRejected(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	inner := filepath.Join(proj, "proj")
	mustMkdir(t, inner)
	mustWrite(t, filepath.Join(proj, "keep.txt"), "keep")
	mustWrite(t, filepath.Join(inner, "a.txt"), "a")

	err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{inner}, Target: root, ConflictPolicy: ConflictOverwrite})
	if err == nil {
		t.Fatal("expected error when overwrite target contains the source")
	}
	if _, err := os.Stat(filepath.Join(proj, "keep.txt")); err != nil {
		t.Fatalf("existing data was destroyed: %v", err)
	}
}

func TestExecuteTask_CopyDirIntoItselfIsRejected(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	sub := filepath.Join(a, "sub")
	mustMkdir(t, sub)

	done := make(chan error, 1)
	go func() { done <- ExecuteTask(Task{Type: TaskCopy, Sources: []string{a}, Target: sub}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error copying a directory into its own subdirectory")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("copy into itself did not terminate")
	}
}

func TestExecuteTask_CaseOnlyTargetDoesNotDeleteSource(t *testing.T) {
	if !caseInsensitiveFS() {
		t.Skip("case-insensitive file system only")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "Dir")
	mustMkdir(t, dir)
	src := filepath.Join(dir, "file.txt")
	mustWrite(t, src, "data")

	_ = ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: filepath.Join(root, "dir"), ConflictPolicy: ConflictOverwrite})
	got, err := os.ReadFile(src)
	if err != nil || string(got) != "data" {
		t.Fatalf("source lost: content=%q err=%v", got, err)
	}
}

func TestExecuteTask_OverwriteKeepsOriginalOnFailure(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(src, "a.txt"), "new")
	mustWrite(t, filepath.Join(dst, "a.txt"), "old")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{filepath.Join(src, "a.txt")}, Target: dst, ConflictPolicy: ConflictOverwrite}, Control{Ctx: ctx})
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("expected cancel, got %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "a.txt"))
	if string(got) != "old" {
		t.Fatalf("existing destination should be untouched, got %q", got)
	}
	entries, _ := os.ReadDir(dst)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestExecuteTask_OverwriteDirectoryReplacesContent(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "d")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustMkdir(t, filepath.Join(dst, "d"))
	mustWrite(t, filepath.Join(src, "new.txt"), "n")
	mustWrite(t, filepath.Join(dst, "d", "old.txt"), "o")

	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "d", "new.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "d", "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old content should be replaced, err=%v", err)
	}
	entries, _ := os.ReadDir(dst)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestExecuteTask_CopySameFolderKeepBoth(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.txt")
	mustWrite(t, src, "x")
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: root, ConflictPolicy: ConflictRename}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "a (1).txt")); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteTask_AskPolicyUsesCallback(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(src, "a.txt"), "new")
	mustWrite(t, filepath.Join(dst, "a.txt"), "old")
	asked := 0
	err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{filepath.Join(src, "a.txt")}, Target: dst, ConflictPolicy: ConflictAsk},
		Control{Ask: func(string, string) (ConflictPolicy, error) { asked++; return ConflictOverwrite, nil }})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "a.txt"))
	if asked != 1 || string(got) != "new" {
		t.Fatalf("asked=%d content=%q", asked, got)
	}
}

func TestExecuteTask_PauseBlocksAndProgressReports(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "big.bin")
	if err := os.WriteFile(src, make([]byte, 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "out")
	mustMkdir(t, dst)
	gate := NewPauseGate()
	gate.SetPaused(true)
	var last Progress
	done := make(chan error, 1)
	go func() {
		done <- ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst}, Control{Pause: gate, Progress: func(p Progress) { last = p }})
	}()
	select {
	case <-done:
		t.Fatal("task finished while paused")
	case <-time.After(150 * time.Millisecond):
	}
	gate.SetPaused(false)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if last.DoneBytes != 3<<20 || last.TotalBytes != 3<<20 || last.DoneItems != 1 {
		t.Fatalf("unexpected final progress %+v", last)
	}
}

func TestRenamePath_DoesNotClobber(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.txt")
	b := filepath.Join(root, "b.txt")
	mustWrite(t, a, "A")
	mustWrite(t, b, "B")
	if err := RenamePath(a, b); !errors.Is(err, ErrExists) {
		t.Fatalf("expected ErrExists, got %v", err)
	}
	got, _ := os.ReadFile(b)
	if string(got) != "B" {
		t.Fatalf("b.txt clobbered: %q", got)
	}
	if caseInsensitiveFS() {
		if err := RenamePath(a, filepath.Join(root, "A.txt")); err != nil {
			t.Fatalf("case-only rename should be allowed: %v", err)
		}
	}
}

func TestValidateSource_RejectsRootsAndRelative(t *testing.T) {
	roots := []string{"/", "relative/path", "__bm_my_computer__", ""}
	if runtime.GOOS == "windows" {
		roots = append(roots, `C:\`, `D:\`)
	}
	for _, p := range roots {
		if err := ValidateSource(p); err == nil {
			t.Errorf("ValidateSource(%q) should fail", p)
		}
		if err := DeletePath(p); err == nil {
			t.Errorf("DeletePath(%q) should fail", p)
		}
	}
}

func TestIsCrossDevice(t *testing.T) {
	if runtime.GOOS == "windows" {
		if !isCrossDevice(&os.LinkError{Op: "rename", Err: errNotSameDevice}) {
			t.Fatal("ERROR_NOT_SAME_DEVICE not detected")
		}
	}
	if isCrossDevice(errors.New("permission denied")) {
		t.Fatal("false positive")
	}
}

func TestNextAvailableName_DotfilesAndDirs(t *testing.T) {
	root := t.TempDir()
	dot := filepath.Join(root, ".bashrc")
	mustWrite(t, dot, "")
	if got := filepath.Base(nextAvailableName(dot)); got != ".bashrc (1)" {
		t.Fatalf("dotfile: %q", got)
	}
	d := filepath.Join(root, "my.folder")
	mustMkdir(t, d)
	if got := filepath.Base(nextAvailableName(d)); got != "my.folder (1)" {
		t.Fatalf("dir: %q", got)
	}
}

func TestExecuteTask_CrossDriveMove(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	tmp := os.TempDir()
	other := ""
	for _, d := range []string{`D:\`, `E:\`, `C:\`} {
		if !strings.EqualFold(filepath.VolumeName(tmp), filepath.VolumeName(d)) {
			if probe, err := os.MkdirTemp(d, "bc-xdev-"); err == nil {
				other = probe
				break
			}
		}
	}
	if other == "" {
		t.Skip("no second writable drive")
	}
	defer os.RemoveAll(other)
	src := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, src, "x")
	if err := ExecuteTask(Task{Type: TaskMove, Sources: []string{src}, Target: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be removed after cross-drive move")
	}
}

func TestCreateIn_ConfinedToBase(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	mustMkdir(t, base)
	if err := CreateIn(base, "a/b/c.txt", false); err != nil {
		t.Fatal(err)
	}
	if err := CreateIn(base, "d/e", true); err != nil {
		t.Fatal(err)
	}
	if err := CreateIn(base, "../escape.txt", false); err == nil {
		t.Fatal("create outside base must fail")
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("file escaped the base folder")
	}
	if err := CreateIn(base, "a/b/c.txt", false); err == nil {
		t.Fatal("create must not truncate an existing file")
	}
}

func TestRenameIn_RejectsEscapeAndClobber(t *testing.T) {
	base := t.TempDir()
	mustWrite(t, filepath.Join(base, "a.txt"), "A")
	mustWrite(t, filepath.Join(base, "b.txt"), "B")
	if err := RenameIn(base, "a.txt", "b.txt"); !errors.Is(err, ErrExists) {
		t.Fatalf("expected ErrExists, got %v", err)
	}
	if err := RenameIn(base, "a.txt", "../out.txt"); err == nil {
		t.Fatal("rename outside base must fail")
	}
	if err := RenameIn(base, "a.txt", "c.txt"); err != nil {
		t.Fatal(err)
	}
}
