package ops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecuteTask_CopyFile(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	mustMkdir(t, srcDir)
	mustMkdir(t, dstDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	mustWrite(t, srcFile, "hello")

	err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{srcFile}, Target: dstDir})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("unexpected copied content: %q", string(got))
	}
}

func TestExecuteTask_MoveFile(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	mustMkdir(t, srcDir)
	mustMkdir(t, dstDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	mustWrite(t, srcFile, "hello")

	err := ExecuteTask(Task{Type: TaskMove, Sources: []string{srcFile}, Target: dstDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(srcFile); !os.IsNotExist(err) {
		t.Fatalf("expected source removed, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "a.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteTask_RejectSamePath(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "same")
	mustMkdir(t, srcDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	mustWrite(t, srcFile, "x")

	err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{srcFile}, Target: srcDir})
	if err == nil {
		t.Fatal("expected same-path error")
	}
}

func TestExecuteTask_DefaultSkipOnConflict(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	mustMkdir(t, srcDir)
	mustMkdir(t, dstDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	dstFile := filepath.Join(dstDir, "a.txt")
	mustWrite(t, srcFile, "new")
	mustWrite(t, dstFile, "old")

	err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{srcFile}, Target: dstDir})
	if err != nil {
		t.Fatalf("expected skip behavior, got err=%v", err)
	}
	got, err := os.ReadFile(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old" {
		t.Fatalf("destination should stay unchanged, got %q", string(got))
	}
}

func TestExecuteTask_OverwritePolicy(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	mustMkdir(t, srcDir)
	mustMkdir(t, dstDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	dstFile := filepath.Join(dstDir, "a.txt")
	mustWrite(t, srcFile, "new")
	mustWrite(t, dstFile, "old")

	err := ExecuteTask(Task{
		Type:           TaskCopy,
		Sources:        []string{srcFile},
		Target:         dstDir,
		ConflictPolicy: ConflictOverwrite,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new" {
		t.Fatalf("expected overwrite with new content, got %q", string(got))
	}
}

func TestExecuteTask_RenamePolicy(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	mustMkdir(t, srcDir)
	mustMkdir(t, dstDir)
	srcFile := filepath.Join(srcDir, "a.txt")
	dstFile := filepath.Join(dstDir, "a.txt")
	mustWrite(t, srcFile, "new")
	mustWrite(t, dstFile, "old")

	err := ExecuteTask(Task{
		Type:           TaskCopy,
		Sources:        []string{srcFile},
		Target:         dstDir,
		ConflictPolicy: ConflictRename,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotOriginal, err := os.ReadFile(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotOriginal) != "old" {
		t.Fatalf("original destination changed unexpectedly: %q", string(gotOriginal))
	}
	renamedPath := filepath.Join(dstDir, "a (1).txt")
	gotRenamed, err := os.ReadFile(renamedPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRenamed) != "new" {
		t.Fatalf("renamed destination content mismatch: %q", string(gotRenamed))
	}
}

func TestCreateRenameDeletePath(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "a.txt")
	if err := CreatePath(file, false); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(root, "b.txt")
	if err := RenamePath(file, renamed); err != nil {
		t.Fatal(err)
	}
	if err := DeletePath(renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(renamed); !os.IsNotExist(err) {
		t.Fatalf("expected deleted file, got err=%v", err)
	}
}

func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteTask_DoneReportsEachFinishedSource(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	mustWrite(t, a, "a")
	mustWrite(t, b, "b")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(dst, "b.txt"), "existing") // skipped, still "done"
	missing := filepath.Join(root, "missing.txt")
	var done []string
	err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{a, b, missing, a}, Target: dst},
		Control{Done: func(s string) { done = append(done, s) }})
	if err == nil {
		t.Fatal("expected an error for the missing source")
	}
	if len(done) != 2 || done[0] != a || done[1] != b {
		t.Fatalf("done = %v", done)
	}
	task := Task{Sources: []string{a, b, missing, a}}
	if rest := task.Without(done); len(rest) != 1 || rest[0] != missing {
		t.Fatalf("Without = %v", rest)
	}
}

func TestTask_RequeuedNeverOverwrites(t *testing.T) {
	for policy, want := range map[ConflictPolicy]ConflictPolicy{
		ConflictOverwrite: ConflictAsk, ConflictSkip: ConflictSkip, ConflictRename: ConflictRename, ConflictAsk: ConflictAsk,
	} {
		if got := (Task{ID: "x", ConflictPolicy: policy}).Requeued(); got.ConflictPolicy != want || got.ID == "x" {
			t.Errorf("%s: got %s (id %s)", policy, got.ConflictPolicy, got.ID)
		}
	}
}
