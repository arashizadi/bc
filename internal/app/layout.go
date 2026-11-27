package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/prompt"
)

// Layout presets (RFC F5). Every layout works with any number of panes.
const (
	layoutDual      = "dual"      // panes tiled side by side ("Tiled")
	layoutAccordion = "accordion" // a horizontal strip of panes that scrolls with focus
	layoutSingle    = "single"    // focused pane at full width
	layoutStacked   = "stacked"   // panes above one another (narrow terminals)
)

var layoutNames = []string{layoutDual, layoutAccordion, layoutGrid, layoutSingle, layoutStacked}

const (
	minPaneWidth       = 24 // narrowest pane that still shows a useful name column
	accordionPaneWidth = 40 // accordion panes are about this wide; wider screens show more
	minPanes           = 2
	maxPanes           = 8
)

func validLayout(name string) bool {
	return slices.Contains(layoutNames, name)
}

func (m model) currentLayout() string {
	if validLayout(m.layout) {
		return m.layout
	}
	return layoutDual
}

func layoutLabel(name string) string {
	switch name {
	case layoutAccordion:
		return uiText("layout_accordion", nil, "Accordion")
	case layoutSingle:
		return uiText("layout_single", nil, "Single")
	case layoutStacked:
		return uiText("layout_stacked", nil, "Stacked")
	case layoutGrid:
		return uiText("layout_grid", nil, "Grid")
	}
	return uiText("layout_tiled", nil, "Tiled")
}

func (m *model) cycleLayout() {
	i := slices.Index(layoutNames, m.currentLayout())
	m.setLayout(layoutNames[(i+1)%len(layoutNames)])
}

func (m *model) setLayout(name string) {
	if name == layoutGrid {
		m.applyGrid(m.grid)
		return
	}
	m.layout = name
	m.ensurePaneVisible()
	label := layoutLabel(name)
	m.status = uiText("m_status_layout", map[string]any{"Name": label}, "Layout: "+label)
}

// paneChrome is the rows a pane uses besides its entries: border top/bottom, path, metadata.
const paneChrome = 4

// paneRect is where a pane is drawn; entries start at Y+2 (below border and path line).
type paneRect struct {
	idx        int // index into model.panes
	x, y, w    int
	rows       int // entry rows
	totalLines int
}

// visibleWindow returns the first visible pane and how many panes are shown. The window
// always contains the focused pane.
func (m model) visibleWindow() (start, count int) {
	n := len(m.panes)
	switch m.currentLayout() {
	case layoutSingle:
		return m.activePane, 1
	case layoutStacked:
		count = min(n, max(1, (m.paneRows()+paneChrome)/(paneChrome+1)))
	case layoutGrid:
		count = min(n, max(1, gridSlots(m.grid)))
	case layoutAccordion:
		count = max(min(max(m.panesPerScreen, 1), n), m.width/accordionPaneWidth)
		count = min(count, n, max(1, m.width/minPaneWidth))
	default:
		count = min(n, max(1, m.width/minPaneWidth))
	}
	start = min(max(m.paneStart, 0), n-count)
	if m.activePane < start {
		start = m.activePane
	} else if m.activePane >= start+count {
		start = m.activePane - count + 1
	}
	return start, count
}

// ensurePaneVisible scrolls the pane window so the focused pane is shown; the window
// only moves when focus leaves it, like scrolling a list.
func (m *model) ensurePaneVisible() {
	m.paneStart, _ = m.visibleWindow()
}

// paneGutters reports whether hidden panes exist to the left/right of the window; each
// side with hidden panes gets a one-column scroll indicator.
func (m model) paneGutters() (left, right int) {
	if m.currentLayout() == layoutStacked || m.currentLayout() == layoutSingle {
		return 0, 0
	}
	start, count := m.visibleWindow()
	return start, len(m.panes) - start - count
}

// paneRects lays out the visible panes below the one-line header. Rendering and mouse
// hit-testing both use it so clicks always map to the row that was drawn.
func (m model) paneRects() []paneRect {
	rows := m.paneRows()
	total := rows + paneChrome
	start, count := m.visibleWindow()
	out := make([]paneRect, 0, count)
	if m.currentLayout() == layoutStacked {
		y := 1
		for i := range count {
			lines := total / count
			if i == count-1 {
				lines = total - (count-1)*(total/count)
			}
			r := max(1, lines-paneChrome)
			out = append(out, paneRect{idx: start + i, x: 0, y: y, w: m.width, rows: r, totalLines: r + paneChrome})
			y += r + paneChrome
		}
		return out
	}
	hiddenL, hiddenR := m.paneGutters()
	x := 0
	avail := m.width
	if hiddenL > 0 {
		x, avail = 1, avail-1
	}
	if hiddenR > 0 {
		avail--
	}
	if m.currentLayout() == layoutGrid {
		return m.gridRects(start, count, x, avail, total)
	}
	for i := range count {
		w := avail / count
		if i == count-1 {
			w = avail - (count-1)*(avail/count)
		}
		out = append(out, paneRect{idx: start + i, x: x, y: 1, w: w, rows: rows, totalLines: total})
		x += w
	}
	return out
}

// renderPanes draws the panes for the current layout.
func (m model) renderPanes() string {
	rects := m.paneRects()
	parts := make([]string, 0, len(rects)+2)
	hiddenL, hiddenR := m.paneGutters()
	total := m.paneRows() + paneChrome
	if m.currentLayout() == layoutGrid {
		before, after := "", ""
		if hiddenL > 0 {
			before = scrollGutter("◀", hiddenL, total)
		}
		if hiddenR > 0 {
			after = scrollGutter("▶", hiddenR, total)
		}
		return m.renderGridPanes(rects, before, after)
	}
	if hiddenL > 0 {
		parts = append(parts, scrollGutter("◀", hiddenL, total))
	}
	for _, r := range rects {
		p := m.panes[r.idx]
		focused := m.paneFocused(r.idx)
		if p.isInfo() {
			parts = append(parts, m.renderInfoPane(r, focused))
		} else {
			parts = append(parts, m.renderPane(p, focused, r.w, r.rows))
		}
	}
	if hiddenR > 0 {
		parts = append(parts, scrollGutter("▶", hiddenR, total))
	}
	if m.currentLayout() == layoutStacked {
		return strings.Join(parts, "\n")
	}
	return joinH(parts...)
}

// scrollGutter is a one-column strip telling that n panes are hidden on that side.
func scrollGutter(arrow string, n, height int) string {
	lines := make([]string, height)
	mid := height / 2
	for i := range lines {
		switch i {
		case mid:
			lines[i] = lipgloss.NewStyle().Foreground(colAccent).Bold(true).Render(arrow)
		case mid + 1:
			c := "+"
			if n < 10 {
				c = strconv.Itoa(n)
			}
			lines[i] = lipgloss.NewStyle().Foreground(colMuted).Render(c)
		default:
			lines[i] = lipgloss.NewStyle().Foreground(colBorderUnfocused).Render("┊")
		}
	}
	return strings.Join(lines, "\n")
}

// gutterAt reports a click on a scroll gutter: -1 left, +1 right, 0 none.
func (m model) gutterAt(x, y int) int {
	hiddenL, hiddenR := m.paneGutters()
	if y < 1 || y > m.paneRows()+paneChrome {
		return 0
	}
	switch {
	case hiddenL > 0 && x == 0:
		return -1
	case hiddenR > 0 && x == m.width-1:
		return 1
	}
	return 0
}

// paneRectAt returns the pane drawn under screen cell (x, y).
func (m model) paneRectAt(x, y int) (paneRect, bool) {
	for _, r := range m.paneRects() {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.totalLines {
			return r, true
		}
	}
	return paneRect{}, false
}

// paneHit returns the pane index and entry index under screen cell (x, y). Info panes
// have no entries, so they never produce a hit.
func (m model) paneHit(x, y int) (idx, entry int, ok bool) {
	r, ok := m.paneRectAt(x, y)
	if !ok || m.panes[r.idx].isInfo() {
		return 0, 0, false
	}
	i, ok := paneEntryAt(m.panes[r.idx], r.rows, y-(r.y+2))
	return r.idx, i, ok
}

// paneEntryAt maps a visible row to an entry index using the same scroll window as renderPane.
func paneEntryAt(p pane, rows int, row int) (int, bool) {
	if row < 0 || len(p.Entries) == 0 {
		return 0, false
	}
	start := max(0, p.Cursor-rows/2)
	end := min(len(p.Entries), start+rows)
	i := start + row
	if i >= end {
		return 0, false
	}
	return i, true
}

// openTabManager shows tabs and layout actions (RFC F1/F4/F5).
func (m *model) openTabManager() {
	m.syncCurrentPathsToTab()
	label := layoutLabel(m.currentLayout())
	opts := []string{
		uiText("m_opt_tab_new", nil, "New tab"),
		uiText("m_opt_tab_close", nil, "Close current tab"),
		uiText("m_opt_layout", map[string]any{"Name": label}, "Layout: "+label),
		uiText("m_opt_window_manager", nil, "Pane manager…"),
	}
	for i, t := range m.navTabs.Items {
		mark := " "
		if i == m.navTabs.Active {
			mark = "*"
		}
		paths := t.AllPaths()
		shown := make([]string, len(paths))
		for j, p := range paths {
			shown[j] = displayPath(p)
		}
		opts = append(opts, fmt.Sprintf("%s %s   %s", mark, t.Name, strings.Join(shown, " | ")))
	}
	m.openConfirm(prompt.KindTabs, uiText("m_title_tab_manager", nil, "Tab Manager"), opts, m.navTabs.Active+tabManagerFixed)
}

// tabManagerFixed is the number of action rows above the tab list in the Tab Manager.
const tabManagerFixed = 4

func displayPath(p string) string {
	switch {
	case p == myComputerPath:
		return uiText("my_computer", nil, "My Computer")
	case strings.HasPrefix(p, kubeScheme):
		return kubeDisplayPath(p)
	case isArcPath(p):
		a, inner, _ := parseArcPath(p)
		if inner == "" {
			return a
		}
		return a + " › " + inner
	}
	return p
}

func (m *model) submitTabManager(sel int) {
	switch {
	case sel == 0:
		m.syncCurrentPathsToTab()
		m.navTabs.AddPaths(m.panePaths())
		m.switchToTab(m.navTabs.Active)
		m.prompts.Close()
	case sel == 1:
		m.navTabs.CloseActive()
		m.switchToTab(m.navTabs.Active)
		m.openTabManager()
	case sel == 2:
		m.cycleLayout()
		m.openTabManager()
		m.prompts.Selected = 2
	case sel == 3:
		m.openWindowManager()
	case sel-tabManagerFixed < len(m.navTabs.Items):
		m.switchToTab(sel - tabManagerFixed)
		m.prompts.Close()
	}
}

// paneFocused reports a pane drawn with the focus border: the active one, and the pane a
// drag would drop into.
func (m model) paneFocused(idx int) bool {
	return m.activePane == idx || (m.drag != nil && m.drag.active && m.drag.target == idx)
}
