package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/charmbracelet/x/ansi"
)

// paneModel shows a folder of n files (file000.txt is the oldest and smallest) in a window.
func paneModel(t *testing.T, n, w, h int) (model, string) {
	t.Helper()
	root := t.TempDir()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	for i := range n {
		p := filepath.Join(root, fmt.Sprintf("file%03d.txt", i))
		writeFile(t, p, strings.Repeat("x", i+1))
		_ = os.Chtimes(p, base, base.Add(time.Duration(i)*time.Hour))
	}
	m := newTestModel(t, root, t.TempDir())
	m.showMonitorBar = false
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(model), root
}

func clickAt(t *testing.T, m model, x, y int) model {
	t.Helper()
	next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	next, _ = next.(model).Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return next.(model)
}

func plainLines(m model) []string { return strings.Split(ansi.Strip(m.View().Content), "\n") }

func TestPane_DoubleClickStaysOnTheClickedRow(t *testing.T) {
	m, _ := paneModel(t, 200, 120, 30)
	r := m.paneRects()[0]
	x, y := r.x+5, r.y+r.top+r.rows-2 // near the bottom of a long list
	_, want, ok := m.paneHit(x, y)
	if !ok {
		t.Fatal("no entry under the pointer")
	}
	m = clickAt(t, m, x, y)
	if _, got, _ := m.paneHit(x, y); got != want || m.active().Cursor != want {
		t.Fatalf("after one click the row shows entry %d (cursor %d), want %d", got, m.active().Cursor, want)
	}
}

func TestPane_ScrollKeepsTheListFull(t *testing.T) {
	m, _ := paneModel(t, 100, 120, 30)
	m.jumpToLast()
	m.syncPaneScroll()
	r := m.paneRects()[0]
	lines := plainLines(m)
	for i := range r.rows {
		if !strings.Contains(lines[r.y+r.top+i][:40], "file") {
			t.Fatalf("row %d is blank at the end of the list:\n%s", i, strings.Join(lines, "\n"))
		}
	}
	if !strings.Contains(lines[r.y+r.top+r.rows], "101/101") {
		t.Fatalf("footer should show the position: %q", lines[r.y+r.top+r.rows])
	}
	for _, c := range []struct{ top, cursor, n, rows, want int }{
		{0, 0, 5, 10, 0}, {0, 12, 50, 10, 3}, {20, 25, 50, 10, 20}, {20, 5, 50, 10, 5}, {45, 49, 50, 10, 40}, {9, 0, 0, 10, 0},
	} {
		if got := scrollStart(c.top, c.cursor, c.n, c.rows); got != c.want {
			t.Errorf("scrollStart(%+v) = %d", c, got)
		}
	}
}

func TestPane_ColumnTitlesSortAndReverse(t *testing.T) {
	m, _ := paneModel(t, 12, 160, 30)
	r := m.paneRects()[0]
	title := plainLines(m)[r.y+2]
	at := func(label string) int { return ansi.StringWidth(title[:strings.Index(title, label)]) }
	if !strings.Contains(title, "Name ▲") {
		t.Fatalf("title row: %q", title)
	}
	m.active().Cursor = 5 // file004.txt
	m = clickAt(t, m, at("Size")+1, r.y+2)
	if m.sortModes[m.sortIndex] != fs.SortSize || !m.cfg.SortAsc {
		t.Fatalf("sort = %v asc=%v", m.sortModes[m.sortIndex], m.cfg.SortAsc)
	}
	m = clickAt(t, m, at("Size")+1, r.y+2)
	if e := m.active().Entries; m.cfg.SortAsc || e[0].Name != ".." || e[1].Name != "file011.txt" {
		t.Fatalf("a second click reverses: first is %q", e[1].Name)
	}
	if e, _ := m.currentEntry(); e.Name != "file004.txt" {
		t.Fatalf("the cursor should stay on its file, is on %q", e.Name)
	}
	m = clickAt(t, m, at("Modified")+1, r.y+2)
	if m.sortModes[m.sortIndex] != fs.SortTime {
		t.Fatalf("sort = %v", m.sortModes[m.sortIndex])
	}
	m.handleAction(tea.KeyPressMsg{}, ActionSortReverse)
	if !m.cfg.SortAsc || m.active().Entries[1].Name != "file000.txt" {
		t.Fatalf("reverse action: asc=%v first=%q", m.cfg.SortAsc, m.active().Entries[1].Name)
	}
}

func TestPane_SortBySizeUsesMeasuredFolders(t *testing.T) {
	m, root := paneModel(t, 1, 160, 30)
	for _, d := range []string{"a-big", "b-small"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m.refreshAll()
	m.setSort(fs.SortSize, true)
	m.handleDirSize(dirSizeMsg{Path: filepath.Join(root, "a-big"), Size: dirSize{Bytes: 900}})
	m.handleDirSize(dirSizeMsg{Path: filepath.Join(root, "b-small"), Size: dirSize{Bytes: 10}})
	if e := m.active().Entries; e[1].Name != "b-small" || e[2].Name != "a-big" {
		t.Fatalf("order: %s, %s", e[1].Name, e[2].Name)
	}
	m.refreshAll()
	if e := m.active().Entries; e[1].Name != "b-small" {
		t.Fatalf("a refresh keeps the order, got %s first", e[1].Name)
	}
}

func TestPane_RefreshKeepsCursorOnItsItem(t *testing.T) {
	m, root := paneModel(t, 5, 160, 30)
	m.active().Cursor = 3
	want := m.active().Entries[3].Name
	writeFile(t, filepath.Join(root, "aaa.txt"), "new")
	m.refreshAll()
	if e, _ := m.currentEntry(); e.Name != want {
		t.Fatalf("cursor moved from %s to %s", want, e.Name)
	}
}

func TestPane_FooterSummarizes(t *testing.T) {
	m, root := paneModel(t, 3, 160, 30)
	next, _ := m.Update(freeSpaceMsg{volume: volumeOf(root), bytes: 5 << 30, ok: true})
	m = next.(model)
	out := ansi.Strip(m.renderPanes())
	if !strings.Contains(out, "0 folders, 3 files · 6B · 5.0GB free") {
		t.Fatalf("summary missing:\n%s", out)
	}
	for _, e := range m.active().Entries[1:3] {
		m.active().LocalSelection[e.Path] = struct{}{}
	}
	out = ansi.Strip(m.renderPanes())
	if !strings.Contains(out, "2 selected · 3B") || strings.Count(out, "✓") != 2 {
		t.Fatalf("selection summary or marks missing:\n%s", out)
	}
}

func TestFooter_IsOnTheLastRowWhereClicksLand(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {80, 24}, {60, 12}} {
		m, _ := paneModel(t, 3, size[0], size[1])
		for _, util := range []bool{false, true} {
			m.utilityVisible = util
			lines := plainLines(m)
			if len(lines) != size[1] || !strings.Contains(lines[len(lines)-1], "Hel") {
				t.Fatalf("%v util=%v: %d lines, last %q", size, util, len(lines), lines[len(lines)-1])
			}
		}
	}
}

func TestIcons_AreAlwaysTwoCells(t *testing.T) {
	check := func(k, icon string) {
		// One code point: symbols that need a variation selector to become an emoji are
		// drawn one cell wide by many terminals, which shifts the rest of the row.
		if len([]rune(icon)) != 1 || ansi.StringWidth(icon) != 2 {
			t.Errorf("icon for %q: %q is not a plain two-cell emoji", k, icon)
		}
	}
	check("file", loadedIcons.DefaultFile)
	check("folder", loadedIcons.Directory)
	check("remote", loadedIcons.Remote)
	for k, v := range loadedIcons.Extensions {
		check(k, v)
	}
	for k, v := range loadedIcons.Names {
		check(k, v)
	}
}

func TestThemes_CursorDiffersFromSelection(t *testing.T) {
	t.Cleanup(func() { m := model{}; m.applyCurrentTheme() })
	for _, name := range []string{"minimal-dark", "minimal-light", "high-contrast", "terminal"} {
		m := newTestModel(t, t.TempDir(), t.TempDir())
		m.cfg.Theme.Preset = name
		m.applyCurrentTheme()
		seen := map[string]string{}
		for k, p := range map[string]sgrPair{"cursor": sgrCursor, "idle cursor": sgrCursorDim, "selected": sgrLocalSel, "global": sgrGlobalSel} {
			if o, dup := seen[p.on]; dup {
				t.Errorf("%s: %s and %s look the same", name, k, o)
			}
			seen[p.on] = k
		}
	}
}
