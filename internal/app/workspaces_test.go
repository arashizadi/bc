package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

func TestWorkspaces_SaveOpenDelete(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	m := newTestModel(t, a, b)
	m.width, m.height = 160, 40
	m.setPaneCount(3)
	m.panes[2].Path = c
	m.setLayout(layoutStacked)
	m.focusPane(2)
	m.saveWorkspaceAs("work")
	if m.workspace != "work" || !strings.Contains(m.status, "work") {
		t.Fatalf("save: %q", m.status)
	}
	if !strings.Contains(ansi.Strip(m.render()), "work") {
		t.Fatal("the header names the open workspace")
	}

	// Change everything, then come back.
	m.setPaneCount(2)
	m.setLayout(layoutDual)
	m.panes[0].Path = c
	m.refreshAll()
	if !m.openWorkspace("work") {
		t.Fatalf("open: %q", m.status)
	}
	if len(m.panes) != 3 || m.panes[0].Path != a || m.panes[2].Path != c || m.currentLayout() != layoutStacked || m.activePane != 2 {
		t.Fatalf("restored: panes=%v layout=%s active=%d", m.panePaths(), m.currentLayout(), m.activePane)
	}
	if m.openWorkspace("nope") || !strings.Contains(m.status, "work") {
		t.Fatalf("an unknown name lists the saved ones: %q", m.status)
	}
	m.deleteWorkspace("work")
	if ws, _ := loadWorkspaces(m.workspacesPath()); len(ws) != 0 || m.workspace != "" {
		t.Fatalf("delete: %+v", ws)
	}
}

func TestWorkspaces_MenuSaveAndList(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	m.openWorkspaceMenu()
	if m.prompts.Kind != prompt.KindPick || m.pick.items[0].Value != "save" {
		t.Fatal("the menu starts with save")
	}
	m.submitConfirmPrompt()
	if m.prompts.Kind != prompt.KindWorkspaceName || m.prompts.Input != filepath.Base(root) {
		t.Fatalf("name prompt %q with %q", m.prompts.Kind, m.prompts.Input)
	}
	m.prompts.Input = "photos"
	m.submitPrompt()
	m.openWorkspaceMenu()
	labels := ""
	for _, it := range m.pick.items {
		labels += it.Label + "\n"
	}
	// Dialog options are sanitized: a color code here would show up as "[90m" in the row.
	if strings.Contains(labels, "\x1b") || strings.Contains(safeName(labels), "[") {
		t.Fatalf("menu labels must be plain text:\n%q", labels)
	}
	if !strings.Contains(labels, "● photos") || !strings.Contains(labels, "Delete a workspace") {
		t.Fatalf("menu:\n%s", labels)
	}
	// Delete through the menu: pick, then confirm.
	m.prompts.Selected = len(m.pick.items) - 1
	m.submitConfirmPrompt()
	m.submitConfirmPrompt() // the only workspace
	if m.prompts.Kind != prompt.KindWorkspaceDelete {
		t.Fatalf("delete asks first, got %q", m.prompts.Kind)
	}
	m.prompts.Selected = 1
	m.submitConfirmPrompt()
	if ws, _ := loadWorkspaces(m.workspacesPath()); len(ws) != 0 {
		t.Fatal("deleted after confirming")
	}
	for _, bad := range []string{"", "  ", strings.Repeat("x", 65), "a\x1b[2Jb"} {
		if validWorkspaceName(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestWorkspaces_GoneFoldersAndStartFlag(t *testing.T) {
	a, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, a, gone)
	m.saveWorkspaceAs("trip")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	cfg := m.cfg
	cfg.StartWorkspace = "trip"
	m2, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if m2.workspace != "trip" || m2.panes[0].Path != a || m2.panes[1].Path != myComputerPath {
		t.Fatalf("--workspace opens it; a folder that is gone shows My Computer: %v (%s)", m2.panePaths(), m2.status)
	}
}
