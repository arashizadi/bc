package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

func typeText(t *testing.T, m model, s string) model {
	t.Helper()
	for _, r := range s {
		m = press(t, m, textKey(string(r)))
	}
	return m
}

// The type-to-filter text belongs to the folder it was typed in.
func TestTypedFilter_ClearedWhenFolderChanges(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"alpha/a1.txt", "alpha/a2.txt", "alpha/zeta.txt", "beta/b.txt"} {
		writeFile(t, filepath.Join(root, f), "x")
	}
	m := newTestModel(t, root, root)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m = mm.(model)

	m = typeText(t, m, "al")
	if m.jumpBuffer != "al" {
		t.Fatalf("typed filter = %q", m.jumpBuffer)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.active().Path != filepath.Join(root, "alpha") {
		t.Fatalf("Enter should open alpha, at %s", m.active().Path)
	}
	if m.jumpBuffer != "" {
		t.Fatalf("filter must be cleared on entering a folder, still %q", m.jumpBuffer)
	}
	view := ansi.Strip(m.render())
	for _, name := range []string{"a1.txt", "a2.txt", "zeta.txt"} {
		if !strings.Contains(view, name) {
			t.Fatalf("child folder should list %s right away:\n%s", name, view)
		}
	}
	// Going back clears it too.
	m = typeText(t, m, "ze")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace}) // removes one typed char first
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace}) // now goes up
	if m.active().Path != root || m.jumpBuffer != "" {
		t.Fatalf("back: path=%s filter=%q", m.active().Path, m.jumpBuffer)
	}
	// Esc, switching panes, and the timeout all clear it as well.
	m = typeText(t, m, "b")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.jumpBuffer != "" {
		t.Fatal("Esc should clear the typed filter")
	}
	m = typeText(t, m, "b")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.jumpBuffer != "" {
		t.Fatal("switching panes should clear the typed filter")
	}
	m = typeText(t, m, "b")
	next, _ := m.Update(jumpExpiredMsg{until: m.jumpUntil})
	m = next.(model)
	if m.jumpBuffer != "" {
		t.Fatal("the expiry tick should clear the typed filter and redraw")
	}
}

func openPaneManager(t *testing.T, m model) model {
	t.Helper()
	m.openWindowManager()
	if m.prompts.Kind != prompt.KindWindows {
		t.Fatalf("pane manager not open: %q", m.prompts.Kind)
	}
	return m
}

func TestPaneManager_InsertAddsBackspaceConfirmsRemoval(t *testing.T) {
	m := openPaneManager(t, paneFixture(t, 160, 34))
	for _, letter := range []string{"a", "d"} {
		m = press(t, m, textKey(letter))
	}
	if len(m.panes) != 2 {
		t.Fatalf("A/D no longer add or remove panes, got %d panes", len(m.panes))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyInsert})
	if len(m.panes) != 3 || m.prompts.Kind != prompt.KindWindows {
		t.Fatalf("Insert should add a pane: %d panes, prompt %q", len(m.panes), m.prompts.Kind)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.prompts.Kind != prompt.KindPaneRemove || len(m.panes) != 3 {
		t.Fatalf("Backspace should ask first: prompt %q, %d panes", m.prompts.Kind, len(m.panes))
	}
	if m.prompts.Selected != 0 {
		t.Fatal("Cancel must be the default choice")
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.prompts.Kind != prompt.KindWindows || len(m.panes) != 3 {
		t.Fatalf("Esc cancels and returns to the manager: %q, %d panes", m.prompts.Kind, len(m.panes))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight}) // Remove
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.panes) != 2 || m.prompts.Kind != prompt.KindWindows || m.wmSection != wmSecPanes {
		t.Fatalf("confirmed removal: %d panes, prompt %q", len(m.panes), m.prompts.Kind)
	}
	// With two panes left, Backspace explains instead of asking.
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.prompts.Kind != prompt.KindWindows || !strings.Contains(m.status, "2 panes") {
		t.Fatalf("minimum reached: prompt %q status %q", m.prompts.Kind, m.status)
	}
}

func TestPaneManager_GridTemplatesAndEditor(t *testing.T) {
	m := openPaneManager(t, paneFixture(t, 160, 34))
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab}) // Panes -> Layout
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab}) // -> Templates
	if m.wmSection != wmSecTemplates {
		t.Fatalf("section = %d", m.wmSection)
	}
	// Pick "Main + 3": a wide main pane plus three stacked.
	for m.gridTemplates()[m.wmTplSel].Name != "Main + 3" {
		m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.currentLayout() != layoutGrid || len(m.panes) != 4 {
		t.Fatalf("template should switch to grid with 4 panes: layout %s, %d panes", m.currentLayout(), len(m.panes))
	}
	rects := m.paneRects()
	if len(rects) != 4 || rects[0].w <= rects[1].w || rects[1].x != rects[2].x || rects[2].y <= rects[1].y {
		t.Fatalf("main + 3 stacked rects: %+v", rects)
	}
	for i, l := range strings.Split(m.render(), "\n") {
		if ansi.StringWidth(l) > m.width {
			t.Fatalf("line %d too wide", i)
		}
	}
	if n := strings.Count(m.render(), "\n") + 1; n > m.height {
		t.Fatalf("%d lines for height %d", n, m.height)
	}

	// Customize: stack one more pane in column 1, widen column 2, add a column.
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.wmSection != wmSecGrid {
		t.Fatalf("section = %d", m.wmSection)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.grid.Columns[0].Rows != 2 || len(m.panes) != 5 {
		t.Fatalf("↓ should stack another pane: %+v, %d panes", m.grid.Columns, len(m.panes))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = press(t, m, textKey("]"))
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyInsert})
	if len(m.grid.Columns) != 3 || m.grid.Columns[1].Weight != 2 || m.grid.Name != "Custom" {
		t.Fatalf("edited grid: %+v", m.grid)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if len(m.grid.Columns) != 2 {
		t.Fatalf("Backspace removes the column: %+v", m.grid.Columns)
	}

	// Save as template, then find it among the templates, and delete it again.
	m = press(t, m, textKey("s"))
	if m.prompts.Kind != prompt.KindLayoutName {
		t.Fatalf("S should ask for a name, got %q", m.prompts.Kind)
	}
	m.setPromptInput("Dev desk")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.cfg.Layouts) != 1 || m.cfg.Layouts[0].Name != "Dev desk" || m.prompts.Kind != prompt.KindWindows {
		t.Fatalf("saved layouts: %+v (prompt %q)", m.cfg.Layouts, m.prompts.Kind)
	}
	dir, _ := config.Dir()
	b, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil || !strings.Contains(string(b), "Dev desk") {
		t.Fatalf("template should be written to config.yaml: %v\n%s", err, b)
	}
	if got := m.gridTemplates()[m.wmTplSel]; got.Name != "Dev desk" || !sameGrid(got, m.grid) {
		t.Fatalf("selected template after save: %+v", got)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.cfg.Layouts) != 0 {
		t.Fatalf("template should be deleted: %+v", m.cfg.Layouts)
	}
	// Built-in templates cannot be deleted.
	m.wmTplSel = 0
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.prompts.Kind != prompt.KindWindows || len(m.gridTemplates()) != len(gridPresets) {
		t.Fatal("presets are fixed")
	}
}

func TestPaneManager_RendersAllSectionsInSmallTerminals(t *testing.T) {
	for _, size := range [][2]int{{100, 26}, {160, 40}} {
		m := openPaneManager(t, paneFixture(t, size[0], size[1]))
		m.applyGrid(gridPresets[5])
		for sec := range wmSections {
			m.wmSection = sec
			out := m.render()
			plain := ansi.Strip(out)
			for _, want := range []string{"Pane Manager", "Layout", "Templates", "Customize", "Panes", "Center focus"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("%dx%d section %d: missing %q\n%s", size[0], size[1], sec, want, plain)
				}
			}
			if n := strings.Count(out, "\n") + 1; n > m.height {
				t.Fatalf("%dx%d: %d lines for height %d", size[0], size[1], n, m.height)
			}
		}
	}
}

func TestGrid_SessionRestoresGrid(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.applyGrid(gridPresets[5])
	m.saveSession()
	r, err := newModel(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if r.currentLayout() != layoutGrid || !sameGrid(r.grid, gridPresets[5]) || len(r.panes) != 5 {
		t.Fatalf("restored layout=%s grid=%+v panes=%d", r.currentLayout(), r.grid, len(r.panes))
	}
}

func TestGrid_NormalizeClampsHandEditedConfig(t *testing.T) {
	g := normalizeGrid(config.GridLayout{Name: "x", Columns: []config.GridColumn{
		{Weight: 9, Rows: 9}, {Weight: 0, Rows: 0}, {Weight: 1, Rows: 4}, {Weight: 1, Rows: 4}, {Weight: 1, Rows: 1},
	}})
	if len(g.Columns) > maxGridCols || gridSlots(g) > maxPanes || g.Columns[0].Weight != maxGridWeight || g.Columns[1].Weight != 1 {
		t.Fatalf("normalized: %+v", g)
	}
}
