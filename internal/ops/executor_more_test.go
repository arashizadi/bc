package ops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecuteTask_MoreBranches_Table(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "copy directory branch",
			run: func(t *testing.T) {
				root := t.TempDir()
				srcDir := filepath.Join(root, "srcd")
				dstDir := filepath.Join(root, "dst")
				_ = os.MkdirAll(filepath.Join(srcDir, "nested"), 0o755)
				_ = os.WriteFile(filepath.Join(srcDir, "nested", "a.txt"), []byte("x"), 0o644)
				_ = os.MkdirAll(dstDir, 0o755)
				if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{srcDir}, Target: dstDir}); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dstDir, "srcd", "nested", "a.txt")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unsupported task type",
			run: func(t *testing.T) {
				root := t.TempDir()
				src := filepath.Join(root, "a.txt")
				dst := filepath.Join(root, "dst")
				_ = os.WriteFile(src, []byte("x"), 0o644)
				_ = os.MkdirAll(dst, 0o755)
				err := ExecuteTask(Task{Type: TaskType("bad"), Sources: []string{src}, Target: dst})
				if err == nil {
					t.Fatal("expected error for unsupported type")
				}
			},
		},
		{
			name: "ask policy skips conflict",
			run: func(t *testing.T) {
				root := t.TempDir()
				srcDir := filepath.Join(root, "src")
				dstDir := filepath.Join(root, "dst")
				_ = os.MkdirAll(srcDir, 0o755)
				_ = os.MkdirAll(dstDir, 0o755)
				src := filepath.Join(srcDir, "a.txt")
				dst := filepath.Join(dstDir, "a.txt")
				_ = os.WriteFile(src, []byte("new"), 0o644)
				_ = os.WriteFile(dst, []byte("old"), 0o644)
				if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dstDir, ConflictPolicy: ConflictAsk}); err != nil {
					t.Fatal(err)
				}
				got, _ := os.ReadFile(dst)
				if string(got) != "old" {
					t.Fatalf("expected existing unchanged, got %q", string(got))
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.run(t) })
	}
}
