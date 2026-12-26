package app

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/arashizadi/bc/internal/safeexec"
)

// Git awareness: when a local pane shows a folder inside a git work tree, items get a
// status mark (M modified, A added, D deleted, R renamed, ?? untracked, U conflict; "•" on
// folders that contain changes) and the header shows the branch, with "*" when there are
// changes. Status runs in the background, at most every two seconds per repository.

type gitRepo struct {
	root    string
	branch  string
	status  map[string]string // path relative to root (slashes) -> two-letter code
	dirs    map[string]bool   // folders (relative) that contain changes
	dirty   bool
	checked time.Time
}

type gitStatusMsg struct {
	root string
	repo gitRepo
}

var (
	gitRootMu    sync.Mutex
	gitRootCache = map[string]string{} // folder -> repo root ("" = not in a repo)
)

// gitRootOf finds the work tree containing dir (cached; never walks into remote paths).
func gitRootOf(dir string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	gitRootMu.Lock()
	if r, ok := gitRootCache[dir]; ok {
		gitRootMu.Unlock()
		return r
	}
	gitRootMu.Unlock()
	root := ""
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			root = d
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	gitRootMu.Lock()
	gitRootCache[dir] = root
	gitRootMu.Unlock()
	return root
}

// gitBranch reads the checked-out branch from .git/HEAD without running git.
func gitBranch(root string) string {
	gitDir := filepath.Join(root, ".git")
	if b, err := os.ReadFile(gitDir); err == nil {
		// a worktree or submodule: ".git" is a file pointing at the real git dir
		if rest, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: "); ok {
			if !filepath.IsAbs(rest) {
				rest = filepath.Join(root, rest)
			}
			gitDir = rest
		}
	}
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(head))
	if ref, ok := strings.CutPrefix(h, "ref: refs/heads/"); ok {
		return ref
	}
	if len(h) >= 7 {
		return h[:7] // detached HEAD
	}
	return h
}

// gitStatusRun runs git status in root; tests replace it.
var gitStatusRun = func(ctx context.Context, root string) ([]byte, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	// No optional locks: a background status must never make the user's own git command
	// fail. No fsmonitor: it is a program named by the repository's config, and looking at a
	// downloaded folder must not run it.
	return safeexec.CommandContext(ctx, git, "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", root,
		"status", "--porcelain=v1", "-z", "--untracked-files=normal").Output()
}

// parseGitStatus reads porcelain v1 -z output.
func parseGitStatus(out []byte) map[string]string {
	st := map[string]string{}
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) < 4 {
			continue
		}
		code, path := string(rec[:2]), string(rec[3:])
		st[path] = code
		if code[0] == 'R' || code[0] == 'C' {
			i++ // the next field is the original name
		}
	}
	return st
}

// gitRefreshCmd schedules a status refresh for the repositories the panes show.
func (m *model) gitRefreshCmd() tea.Cmd {
	if !m.cfg.ShowsGit() {
		return nil
	}
	var cmds []tea.Cmd
	seen := map[string]bool{}
	var wait time.Duration // until a repository checked just now may be checked again
	for i := range m.panes {
		root := gitRootOf(m.panes[i].Path)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		if r, ok := m.gitRepos[root]; ok && time.Since(r.checked) < gitEvery {
			wait = max(wait, gitEvery-time.Since(r.checked))
			continue
		}
		if m.gitPending == nil {
			m.gitPending = map[string]bool{}
		}
		if _, running := m.gitPending[root]; running {
			m.gitPending[root] = true // it may miss this change: run once more
			continue
		}
		m.gitPending[root] = false
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			repo := gitRepo{root: root, branch: gitBranch(root), checked: time.Now()}
			if out, err := gitStatusRun(ctx, root); err == nil {
				repo.status = parseGitStatus(out)
				repo.dirty = len(repo.status) > 0
				repo.dirs = map[string]bool{}
				for p := range repo.status {
					for d := path.Dir(strings.TrimSuffix(p, "/")); d != "." && d != "/" && !repo.dirs[d]; d = path.Dir(d) {
						repo.dirs[d] = true
					}
				}
			}
			return gitStatusMsg{root: root, repo: repo}
		})
	}
	if wait > 0 && !m.gitDue {
		m.gitDue = true
		cmds = append(cmds, tea.Tick(wait, func(time.Time) tea.Msg { return gitDueMsg{} }))
	}
	return tea.Batch(cmds...)
}

// gitEvery is how often one repository's status is read at most.
const gitEvery = 2 * time.Second

// gitDueMsg says that a change seen too soon after the last status can be looked at now.
type gitDueMsg struct{}

// forgetGitRoots makes the next lookup see repositories created or removed since.
func forgetGitRoots() {
	gitRootMu.Lock()
	clear(gitRootCache)
	gitRootMu.Unlock()
}

func (m *model) applyGitStatus(msg gitStatusMsg) {
	if m.gitPending[msg.root] {
		m.gitStale = true
	}
	delete(m.gitPending, msg.root)
	if m.gitRepos == nil {
		m.gitRepos = map[string]gitRepo{}
	}
	m.gitRepos[msg.root] = msg.repo
}

// gitMark returns the status mark for a local entry, or "".
func (m model) gitMark(path string, isDir bool) string {
	if len(m.gitRepos) == 0 || !filepath.IsAbs(path) {
		return ""
	}
	root := gitRootOf(filepath.Dir(path))
	r, ok := m.gitRepos[root]
	if !ok || len(r.status) == 0 {
		return ""
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if code, ok := r.status[rel]; ok {
		return gitCodeLabel(code)
	}
	if isDir {
		if code, ok := r.status[rel+"/"]; ok { // an untracked folder
			return gitCodeLabel(code)
		}
		if r.dirs[rel] {
			return "•"
		}
	}
	return ""
}

func gitCodeLabel(code string) string {
	switch {
	case code == "??":
		return "??"
	case strings.Contains(code, "U") || code == "AA" || code == "DD":
		return "U"
	case code[0] == 'R' || code[1] == 'R':
		return "R"
	case code[0] == 'A':
		return "A"
	case code[0] == 'D' || code[1] == 'D':
		return "D"
	}
	return "M"
}

// gitHeader is the branch label for the active pane ("main*"), or "".
func (m model) gitHeader() string {
	root := gitRootOf(m.active().Path)
	if root == "" {
		return ""
	}
	r, ok := m.gitRepos[root]
	if !ok {
		return gitBranch(root)
	}
	if r.dirty {
		return r.branch + "*"
	}
	return r.branch
}
