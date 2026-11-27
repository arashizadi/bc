package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func captureClipboard(t *testing.T) *string {
	t.Helper()
	var got string
	prev := clipboardWrite
	clipboardWrite = func(s string) error { got = s; return nil }
	t.Cleanup(func() { clipboardWrite = prev })
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	return &got
}

func TestCopyPaths_PathsAndNames(t *testing.T) {
	got := captureClipboard(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	writeFile(t, filepath.Join(root, "b.txt"), "b")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "a.txt")
	if cmd := m.copyPaths(false); cmd != nil || *got != filepath.Join(root, "a.txt") {
		t.Fatalf("clipboard = %q (cmd %v)", *got, cmd)
	}
	selectAll(&m, "a.txt", "b.txt")
	m.copyPaths(true)
	lines := strings.Split(*got, "\n")
	if len(lines) != 2 || !strings.Contains(*got, "a.txt") || strings.Contains(*got, root) {
		t.Fatalf("names = %q", *got)
	}
	if !strings.Contains(m.status, "2 names") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestCopyPaths_OverSSHUsesTheTerminal(t *testing.T) {
	got := captureClipboard(t)
	t.Setenv("SSH_CONNECTION", "10.0.0.1 5000 10.0.0.2 22")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "a.txt")
	cmd := m.copyPaths(false)
	if cmd == nil || *got != "" {
		t.Fatal("over SSH the path must go through the terminal (OSC 52), not the server's clipboard")
	}
	if msg, want := cmd(), tea.SetClipboard(m.clipboardForm(filepath.Join(root, "a.txt"), false))(); msg != want {
		t.Fatalf("expected an OSC 52 write of the path, got %#v", msg)
	}
}

func TestCopyPaths_KeyBinding(t *testing.T) {
	got := captureClipboard(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	m := paneFixture(t, 120, 30)
	m.panes[0].Path = root
	m.refreshAll()
	m.activePane = 0
	cursorTo(t, &m, "a.txt")
	m = press(t, m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModAlt})
	if !strings.HasSuffix(*got, "a.txt") {
		t.Fatalf("Alt+C should copy the path, got %q", *got)
	}
}
