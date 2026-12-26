package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/integration"
)

func TestTerminalCommand_SeparatorInFolderName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Terminal")
	}
	captureStart(t)
	argv, err := terminalCommand(`C:\a;b`)
	if err != nil || argv[len(argv)-1] != `C:\a\;b` {
		t.Fatalf("argv = %q %v", argv, err)
	}
	lookFirst = func(names ...string) (string, bool) { return names[0], names[0] != "wt" }
	if argv, _ := terminalCommand(`C:\a&calc`); len(argv) != 2 {
		t.Fatalf("the folder must not be on a command line: %q", argv)
	}
}

func TestGit_ChangesDuringAStatusAreNotLost(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	runs := 0
	prev := gitStatusRun
	gitStatusRun = func(context.Context, string) ([]byte, error) { runs++; return nil, nil }
	t.Cleanup(func() { gitStatusRun = prev })
	m := newTestModel(t, root, root)
	m.gitRepos, m.gitPending, m.gitDue = nil, nil, false
	first := m.gitRefreshCmd()
	if m.gitRefreshCmd() != nil {
		t.Fatal("one status at a time")
	}
	m.gitStale = false
	m.applyGitStatus(first().(gitStatusMsg))
	if !m.gitStale {
		t.Fatal("a change during the status needs another one")
	}
	if m.gitRefreshCmd(); !m.gitDue {
		t.Fatal("too soon: it has to be planned")
	}
	next, _ := m.update(gitDueMsg{})
	if m = next.(model); !m.gitStale || m.gitDue {
		t.Fatal("the planned refresh was lost")
	}
	m.gitRepos[root] = gitRepo{root: root, checked: time.Now().Add(-time.Minute)}
	if m.gitRefreshCmd() == nil || runs != 1 {
		t.Fatalf("runs = %d", runs)
	}
}

func TestGit_RepositoryCreatedLaterIsSeenAfterRefresh(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	if gitRootOf(root) != "" {
		t.Skip("the temp folder is inside a repository")
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.refreshAll()
	if gitRootOf(root) != root {
		t.Fatal("git init was not noticed")
	}
}

func TestCompare_FileAndFolderOfTheSameNameDiffer(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(a, "x"), "file")
	if err := os.Mkdir(filepath.Join(b, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, a, b)
	m.compareFolders()
	if len(m.panes[0].LocalSelection) != 1 || len(m.panes[1].LocalSelection) != 1 {
		t.Fatalf("status %q", m.status)
	}
}

func TestEditor_QuotedProgramAndPlaceholderNames(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", `"C:\Program Files\Vim\vim.exe" -u "my rc"`)
	if f := integration.ConfiguredEditor(); len(f) != 3 || f[0] != `C:\Program Files\Vim\vim.exe` || f[2] != "my rc" {
		t.Fatalf("editor = %q", f)
	}
	got := integration.ExpandArgs([]string{"--file={path}"}, map[string][]string{"path": {"{dir}"}, "dir": {"/etc"}}, true)
	if len(got) != 1 || got[0] != "--file={dir}" {
		t.Fatalf("args = %q", got)
	}
}
