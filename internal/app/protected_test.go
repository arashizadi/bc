package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
)

func TestProtectedReason(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	home, _ := os.UserHomeDir()
	cases := map[string]bool{
		home:                             true,
		filepath.Dir(home):               true, // contains the home folder
		filepath.Join(home, ".ssh"):      true,
		filepath.Join(home, ".ssh", "x"): true,
		filepath.Join(home, "Documents", "notes.txt"): false,
		filepath.Join(t.TempDir(), "scratch"):         false,
	}
	if runtime.GOOS == "windows" {
		cases[os.Getenv("SystemRoot")] = true
		cases[filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers")] = true
		cases[os.Getenv("ProgramFiles")] = true
	} else {
		cases["/etc"] = true
		cases["/etc/hosts"] = true
		cases["/usr/bin"] = true
		cases["/mnt"] = true
		cases["/mnt/usb/photo.jpg"] = false
	}
	for p, want := range cases {
		if got := m.protectedReason(p) != ""; got != want {
			t.Errorf("protectedReason(%q) = %v, want %v", p, got, want)
		}
	}
	for rp, want := range map[string]bool{"/etc/passwd": true, "/var/log": true, "~/.ssh/id_ed25519": true, "/home/me/project": false, "/srv/www/index.html": true, "/data/x": false,
		"/": true, "/home/me": true, "/Users/me": true, "/home/me/x": false} {
		if got := remoteProtectedReason(rp) != ""; got != want {
			t.Errorf("remoteProtectedReason(%q) = %v, want %v", rp, got, want)
		}
	}
}

// protectedFixture protects a temp folder through protected_paths.
func protectedFixture(t *testing.T) (m model, dir string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "System")
	writeFile(t, filepath.Join(dir, "kernel.bin"), "k")
	m = newTestModel(t, root, root)
	m.cfg.ProtectedPaths = []string{dir}
	if m.protectedReason(dir) == "" || m.protectedReason(filepath.Join(dir, "kernel.bin")) == "" {
		t.Fatal("configured folder should be protected with its contents")
	}
	return m, dir
}

func TestProtected_DeleteNeedsTheNameTyped(t *testing.T) {
	m, dir := protectedFixture(t)
	cursorTo(t, &m, filepath.Base(dir))
	m.requestDelete(false)
	m.prompts.Selected = 2 // Delete permanently
	m.submitConfirmPrompt()
	if m.prompts.Kind != prompt.KindProtected || !strings.Contains(m.prompts.Title, filepath.Base(dir)) {
		t.Fatalf("expected the typed confirmation, got %q: %q", m.prompts.Kind, m.prompts.Title)
	}
	m.prompts.Input = "wrong"
	m.submitPrompt()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a wrong name must not delete anything")
	}
	if !strings.Contains(m.status, "did not match") {
		t.Fatalf("status = %q", m.status)
	}

	cursorTo(t, &m, filepath.Base(dir))
	m.requestDelete(false)
	m.prompts.Selected = 2
	m.submitConfirmPrompt()
	m.prompts.Input = filepath.Base(dir)
	m.submitPrompt()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("typing the name should allow the delete: %v (%s)", err, m.status)
	}
}

func TestProtected_MoveAndRenameAreRefused(t *testing.T) {
	m, dir := protectedFixture(t)
	cursorTo(t, &m, filepath.Base(dir))
	m.stageTask(ops.TaskMove)
	if len(m.queue.Tasks) != 0 || !strings.Contains(m.status, "Refusing to move") {
		t.Fatalf("move should be refused: %q", m.status)
	}
	m.stageTask(ops.TaskCopy)
	if len(m.queue.Tasks) != 1 {
		t.Fatal("copying a protected folder is allowed")
	}
	m.beginRename()
	if m.prompts.Active() || !strings.Contains(m.status, "Refusing to rename") {
		t.Fatalf("rename should be refused: %q", m.status)
	}
}
