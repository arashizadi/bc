package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/prompt"
)

func TestPalette_ListsActionsWithKeysAndRunsThem(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	m := paneFixture(t, 140, 40)
	m.panes[0].Path = root
	m.refreshAll()
	m.activePane = 0
	m.cfg.Commands = []config.UserCommand{{Name: "Lint", Key: "shift+f3", Run: []string{"go", "vet"}}}
	m = press(t, m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.prompts.Kind != prompt.KindPick {
		t.Fatalf("Ctrl+E should open the palette, got %q", m.prompts.Kind)
	}
	all := strings.Join(m.prompts.Options, "\n")
	for _, want := range []string{"Pane Manager\tF11", "Copy Path to Clipboard\tAlt+C", "Run: Lint\tShift+F3"} {
		if !strings.Contains(all, want) {
			t.Fatalf("palette missing %q:\n%s", want, all)
		}
	}
	for _, r := range "toggle hid" {
		m = press(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if !strings.HasPrefix(m.prompts.Options[0], "Toggle Hidden Files") {
		t.Fatalf("filtering should find the action first: %v", m.prompts.Options)
	}
	hidden := m.cfg.ShowHidden
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	for cmd != nil {
		next, cmd = m.Update(cmd())
		m = next.(model)
	}
	if m.cfg.ShowHidden == hidden || m.prompts.Active() {
		t.Fatalf("Enter should run the action and close the palette (hidden %v -> %v)", hidden, m.cfg.ShowHidden)
	}
}

func TestKeyDisplay(t *testing.T) {
	for in, want := range map[string]string{"ctrl+shift+f11": "Ctrl+Shift+F11", "alt+c": "Alt+C", "ctrl+pgdown": "Ctrl+PgDn", "`": "`", "space": "Space"} {
		if got := keyDisplay(in); got != want {
			t.Errorf("keyDisplay(%q) = %q, want %q", in, got, want)
		}
	}
}
