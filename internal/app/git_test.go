package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGitStatus(t *testing.T) {
	out := []byte(" M src/a.go\x00?? new.txt\x00R  b.go\x00old.go\x00A  docs/x.md\x00")
	st := parseGitStatus(out)
	if st["src/a.go"] != " M" || st["new.txt"] != "??" || st["b.go"] != "R " || st["docs/x.md"] != "A " || len(st) != 4 {
		t.Fatalf("status = %v", st)
	}
	for code, want := range map[string]string{" M": "M", "??": "??", "A ": "A", " D": "D", "UU": "U", "R ": "R"} {
		if got := gitCodeLabel(code); got != want {
			t.Errorf("gitCodeLabel(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestGit_MarksAndBranchInARealRepo(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	prev := gitStatusRun
	gitStatusRun = func(ctx context.Context, root string) ([]byte, error) {
		return exec.CommandContext(ctx, git, "-C", root, "status", "--porcelain=v1", "-z", "--untracked-files=normal").Output()
	}
	t.Cleanup(func() { gitStatusRun = prev })
	root := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command(git, append([]string{"-C", root, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "trunk")
	writeFile(t, filepath.Join(root, "src", "a.go"), "package a")
	writeFile(t, filepath.Join(root, "clean.txt"), "c")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	writeFile(t, filepath.Join(root, "src", "a.go"), "package a // changed")
	writeFile(t, filepath.Join(root, "untracked.txt"), "u")

	m := newTestModel(t, root, root)
	msg := msgOf[gitStatusMsg](t, m.gitRefreshCmd())
	m.applyGitStatus(msg)
	marks := map[string]string{}
	for _, e := range m.active().Entries {
		marks[e.Name] = m.gitMark(e.Path, e.IsDir)
	}
	if marks["src"] != "•" || marks["untracked.txt"] != "??" || marks["clean.txt"] != "" {
		t.Fatalf("marks = %v", marks)
	}
	if h := m.gitHeader(); h != "trunk*" {
		t.Fatalf("header = %q", h)
	}
	if !strings.Contains(m.headerStats(), "trunk*") {
		t.Fatal("the header should show the branch")
	}
}

func TestRipgrep_RespectsGitignore(t *testing.T) {
	rg, err := exec.LookPath("rg")
	if err != nil {
		t.Skip("ripgrep not installed")
	}
	prev := lookRipgrep
	lookRipgrep = func() (string, bool) { return rg, true }
	t.Cleanup(func() { lookRipgrep = prev })
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".gitignore"), "build/\n")
	writeFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n") // rg applies .gitignore inside repos
	writeFile(t, filepath.Join(root, "src", "a.go"), "needle in src\nsecond NEEDLE\n")
	writeFile(t, filepath.Join(root, "build", "out.txt"), "needle in build output")
	hits, _, err := runSearch(root, "needle", searchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || !strings.HasSuffix(hits[0].Path, "a.go") || hits[1].Line != 2 || hits[1].Text != "second NEEDLE" {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Start != 0 || hits[0].End != 6 {
		t.Fatalf("match offsets = %d..%d", hits[0].Start, hits[0].End)
	}
	hits, _, _ = runSearch(root, "needle", searchOptions{Case: true})
	if len(hits) != 1 {
		t.Fatalf("match case: %+v", hits)
	}
	hits, _, _ = runSearch(root, "needle", searchOptions{Backend: "builtin"})
	if len(hits) != 3 {
		t.Fatalf("the built-in search does not read .gitignore: %+v", hits)
	}
}
