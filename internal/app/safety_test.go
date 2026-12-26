package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/remote"
)

// cfgFor returns an isolated config whose state files live in dir.
func cfgFor(dir string) config.Config {
	return config.Config{SortBy: "name", SortAsc: true, SessionPath: filepath.Join(dir, "s.json"), UserDataPath: filepath.Join(dir, "u.json")}
}

func newTestModel(t *testing.T, left, right string) model {
	t.Helper()
	d := t.TempDir()
	m, err := newModel(cfgFor(d))
	if err != nil {
		t.Fatal(err)
	}
	m.panes[0].Path, m.panes[1].Path = left, right
	m.refreshAll()
	return m
}

func cursorTo(t *testing.T, m *model, name string) {
	t.Helper()
	p := m.active()
	for i, e := range p.Entries {
		if e.Name == name {
			p.Cursor = i
			return
		}
	}
	t.Fatalf("entry %q not found in %s", name, p.Path)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSafety_DeleteOnParentEntryDoesNothing(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "parent", "child")
	writeFile(t, filepath.Join(root, "parent", "precious.txt"), "x")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, child, root)
	cursorTo(t, &m, "..")
	m.requestDelete(false)
	m.confirmDelete()
	if _, err := os.Stat(filepath.Join(root, "parent", "precious.txt")); err != nil {
		t.Fatalf("parent folder was deleted: %v", err)
	}
	if m.prompts.Active() {
		t.Fatal("no confirmation should open for '..'")
	}
}

func TestSafety_ParentEntryCannotBeSelectedOrStaged(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, child, root)
	cursorTo(t, &m, "..")
	m.toggleLocalSelection()
	m.toggleGlobalSelection()
	if len(m.panes[0].LocalSelection) != 0 || len(m.globalSelection) != 0 {
		t.Fatal("'..' must not be selectable")
	}
	m.stageTask(ops.TaskCopy)
	if len(m.queue.Tasks) != 0 {
		t.Fatal("'..' must not be staged")
	}
	m.beginRename()
	if m.prompts.Active() {
		t.Fatal("'..' must not be renameable")
	}
}

func TestSafety_MyComputerEntriesAreNotOperable(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, myComputerPath, root)
	if len(m.panes[0].Entries) == 0 {
		t.Skip("no drives listed")
	}
	m.panes[0].Cursor = 0
	if paths := m.operablePaths(); len(paths) != 0 {
		t.Fatalf("drive entries must not be operable: %v", paths)
	}
	m.requestDelete(false)
	if m.deletePending {
		t.Fatal("delete must not be offered for a drive root")
	}
}

func TestSafety_CopyIntoMyComputerIsRejected(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.txt"), "x")
	m := newTestModel(t, root, myComputerPath)
	cursorTo(t, &m, "f.txt")
	m.stageTask(ops.TaskCopy)
	if len(m.queue.Tasks) != 0 {
		t.Fatalf("copy into My Computer must be rejected, queued %+v", m.queue.Tasks)
	}
}

func TestSafety_RenameDoesNotClobberOrEscape(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "A")
	writeFile(t, filepath.Join(root, "b.txt"), "B")
	m := newTestModel(t, root, root)
	for _, name := range []string{"b.txt", "../a.txt", "sub/a.txt", ".."} {
		cursorTo(t, &m, "a.txt")
		m.beginRename()
		m.prompts.Input = name
		m.submitPrompt()
		if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
			t.Fatalf("rename to %q should be refused, a.txt gone: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "B" {
		t.Fatalf("b.txt clobbered: %q", b)
	}
	cursorTo(t, &m, "a.txt")
	m.beginRename()
	m.prompts.Input = "c.txt"
	m.submitPrompt()
	if _, err := os.Stat(filepath.Join(root, "c.txt")); err != nil {
		t.Fatalf("valid rename failed: %v (status %q)", err, m.status)
	}
}

func TestSafety_DeleteConfirmListsItems(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "one.txt"), "1")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "one.txt")
	m.requestDelete(false)
	if !m.deletePending || !strings.Contains(m.prompts.Title, "one.txt") {
		t.Fatalf("confirmation should list the item, got %q", m.prompts.Title)
	}
	m.confirmDelete()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("confirmed delete did not remove the file")
	}
}

func TestSafety_RelativeOpTargetResolvesAgainstPane(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	if got, want := m.resolveOpTarget("backup"), filepath.Join(root, "backup"); got != want {
		t.Fatalf("resolveOpTarget = %q, want %q", got, want)
	}
}

func TestSafety_SSHPanePathRoundTrip(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	c := remote.Profile{Name: "box", Type: "ssh", Host: "example.internal", User: "me", Port: 22}
	m.cfg.Connections = []remote.Profile{c}
	p := buildSSHPanePath(connectionKey(c), "/var/log")
	got, rp, ok := m.resolveSSHPanePath(p)
	if !ok || rp != "/var/log" || got.Host != c.Host {
		t.Fatalf("round trip failed: ok=%v rp=%q host=%q", ok, rp, got.Host)
	}
	if !m.isOperablePath(p) {
		t.Fatal("remote file path should be operable")
	}
	if m.isOperablePath(buildSSHPanePath(connectionKey(c), "~")) || m.isOperablePath(buildSSHPanePath(connectionKey(c), "/")) {
		t.Fatal("remote home/root must not be operable")
	}
}

func TestRemoteShellPath_ExpandsHome(t *testing.T) {
	cases := map[string]string{
		"~":         `"$HOME"`,
		"~/a b":     `"$HOME"/'a b'`,
		"/etc/it's": `'/etc/it'\''s'`,
		"":          `"$HOME"`,
	}
	for in, want := range cases {
		if got := remoteShellPath(in); got != want {
			t.Errorf("remoteShellPath(%q) = %s, want %s", in, got, want)
		}
	}
	args := sshCommandArgs(remote.Profile{Host: "-oProxyCommand=x"}, "true")
	if args[len(args)-3] != "--" {
		t.Fatalf("host must follow --, got %v", args)
	}
}

func TestDelete_DryRunSummaryAndPermanentOption(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "d", "a.txt"), "12345")
	writeFile(t, filepath.Join(root, "d", "sub", "b.txt"), "123")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "d")
	m.requestDelete(false)
	if !strings.Contains(m.prompts.Title, "2 file(s), 2 folder(s) — 8B") {
		t.Fatalf("dry-run summary missing: %q", m.prompts.Title)
	}
	if len(m.prompts.Options) != 3 || !strings.Contains(m.prompts.Options[1], "Trash") {
		t.Fatalf("local delete should offer trash: %v", m.prompts.Options)
	}
	m.prompts.Selected = 2 // Delete permanently
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "d")); !os.IsNotExist(err) {
		t.Fatal("permanent delete did not remove the folder")
	}
}
