package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
)

// dragFixture: left pane with files, right pane with a sub folder; mouse on.
func dragFixture(t *testing.T) (model, string, string) {
	t.Helper()
	left, right := t.TempDir(), t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(left, n), n)
	}
	if err := os.Mkdir(filepath.Join(right, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, left, right)
	m.enableMouse = true
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return mm.(model), left, right
}

// entryXY is a point on entry name in pane idx.
func entryXY(t *testing.T, m model, idx int, name string) (int, int) {
	t.Helper()
	for _, r := range m.paneRects() {
		if r.idx != idx {
			continue
		}
		for i, e := range m.panes[idx].Entries {
			if e.Name == name {
				return r.x + 4, r.y + r.top + i
			}
		}
	}
	t.Fatalf("%s not shown in pane %d", name, idx)
	return 0, 0
}

func mouse(t *testing.T, m model, msgs ...tea.Msg) model {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	return m
}

func TestDragDrop_CopyOntoPaneAndMoveIntoFolder(t *testing.T) {
	m, left, right := dragFixture(t)
	x, y := entryXY(t, m, 0, "a.txt")
	tx, ty := entryXY(t, m, 1, "..")
	m = mouse(t, m,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x + 10, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: tx, Y: ty, Button: tea.MouseLeft},
	)
	if m.drag == nil || !m.drag.active || m.drag.target != 1 || m.drag.targetDir != right {
		t.Fatalf("drag over the right pane: %+v (%s)", m.drag, m.status)
	}
	if !m.paneFocused(1) {
		t.Fatal("the drop target is highlighted")
	}
	m = mouse(t, m, tea.MouseReleaseMsg{X: tx, Y: ty, Button: tea.MouseLeft})
	if m.prompts.Kind != prompt.KindDrop || m.prompts.Selected != 0 {
		t.Fatalf("a drop asks Copy or Move (Copy first): %q", m.prompts.Kind)
	}
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(right, "a.txt")); err != nil {
		t.Fatalf("copied: %s", m.status)
	}
	if _, err := os.Stat(filepath.Join(left, "a.txt")); err != nil {
		t.Fatal("a copy keeps the source")
	}

	// Select b and c, drag both onto the "sub" folder, Shift on release: Move first.
	m.refreshAll()
	m.focusPane(0)
	m.panes[0].LocalSelection = map[string]struct{}{filepath.Join(left, "b.txt"): {}, filepath.Join(left, "c.txt"): {}}
	x, y = entryXY(t, m, 0, "c.txt")
	sx, sy := entryXY(t, m, 1, "sub")
	m = mouse(t, m,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: sx, Y: sy, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: sx, Y: sy, Button: tea.MouseLeft, Mod: tea.ModShift},
	)
	if m.prompts.Kind != prompt.KindDrop || m.prompts.Selected != 1 || !strings.Contains(m.prompts.Title, "2 item") {
		t.Fatalf("drop menu: %q %q sel=%d", m.prompts.Kind, m.prompts.Title, m.prompts.Selected)
	}
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	for _, n := range []string{"b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(right, "sub", n)); err != nil {
			t.Fatalf("%s moved into the folder: %s", n, m.status)
		}
		if _, err := os.Stat(filepath.Join(left, n)); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", n)
		}
	}
}

func TestDragDrop_ClickWithoutDragAndCancel(t *testing.T) {
	m, left, _ := dragFixture(t)
	m.panes[0].LocalSelection = map[string]struct{}{filepath.Join(left, "a.txt"): {}, filepath.Join(left, "b.txt"): {}}
	x, y := entryXY(t, m, 0, "b.txt")
	m = mouse(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if len(m.panes[0].LocalSelection) != 2 {
		t.Fatal("pressing on a selected item keeps the selection until release")
	}
	m = mouse(t, m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if len(m.panes[0].LocalSelection) != 1 || m.prompts.Active() {
		t.Fatal("a click without a drag selects only that item")
	}
	// Dropping back into the items' own folder does nothing.
	x, y = entryXY(t, m, 0, "a.txt")
	bx, by := entryXY(t, m, 0, "c.txt")
	m = mouse(t, m,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: bx, Y: by, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: bx, Y: by, Button: tea.MouseLeft},
	)
	if m.prompts.Active() || m.drag != nil {
		t.Fatalf("no drop in the same folder: %q", m.prompts.Kind)
	}
	// Cancel in the menu changes nothing.
	m.pendingDrop = &pendingDrop{paths: []string{filepath.Join(left, "a.txt")}, target: t.TempDir()}
	m.submitDrop(2)
	if len(m.jobs) != 0 || m.pendingDrop != nil {
		t.Fatal("Cancel runs nothing")
	}
}

func TestMouseMotionWithoutDragLeavesCursor(t *testing.T) {
	m, _, _ := dragFixture(t)
	cur := m.active().Cursor
	x, y := entryXY(t, m, 0, "c.txt")
	m = mouse(t, m, tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.active().Cursor != cur {
		t.Fatal("motion without a press does not move the cursor")
	}
}
