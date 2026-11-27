package app

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/config"
)

// Grid layouts arrange panes like Windows snap layouts: columns of relative widths, each
// stacking one or more panes. Presets cover the common arrangements; the Pane Manager
// edits the current grid interactively and saves it as a named template in config.yaml.

const (
	layoutGrid    = "grid"
	maxGridCols   = 4
	maxGridRows   = 4
	maxGridWeight = 4
)

func gcol(weight, rows int) config.GridColumn { return config.GridColumn{Weight: weight, Rows: rows} }

// gridPresets are the built-in templates, in the order the Pane Manager shows them.
var gridPresets = []config.GridLayout{
	{Name: "Halves", Columns: []config.GridColumn{gcol(1, 1), gcol(1, 1)}},
	{Name: "Main + stack", Columns: []config.GridColumn{gcol(2, 1), gcol(1, 2)}},
	{Name: "Stack + main", Columns: []config.GridColumn{gcol(1, 2), gcol(2, 1)}},
	{Name: "Thirds", Columns: []config.GridColumn{gcol(1, 1), gcol(1, 1), gcol(1, 1)}},
	{Name: "Quad", Columns: []config.GridColumn{gcol(1, 2), gcol(1, 2)}},
	{Name: "Center focus", Columns: []config.GridColumn{gcol(1, 2), gcol(2, 1), gcol(1, 2)}},
	{Name: "Main + 3", Columns: []config.GridColumn{gcol(2, 1), gcol(1, 3)}},
	{Name: "Six", Columns: []config.GridColumn{gcol(1, 2), gcol(1, 2), gcol(1, 2)}},
}

func defaultGrid() config.GridLayout {
	return cloneGrid(gridPresets[1])
}

func cloneGrid(g config.GridLayout) config.GridLayout {
	return config.GridLayout{Name: g.Name, Columns: append([]config.GridColumn(nil), g.Columns...)}
}

// normalizeGrid clamps a grid (possibly hand-edited in config.yaml) to what can be drawn.
func normalizeGrid(g config.GridLayout) config.GridLayout {
	g = cloneGrid(g)
	if len(g.Columns) > maxGridCols {
		g.Columns = g.Columns[:maxGridCols]
	}
	slots := 0
	out := g.Columns[:0]
	for _, c := range g.Columns {
		c.Weight = min(max(c.Weight, 1), maxGridWeight)
		c.Rows = min(max(c.Rows, 1), maxGridRows, maxPanes-slots)
		if c.Rows <= 0 {
			break
		}
		slots += c.Rows
		out = append(out, c)
	}
	g.Columns = out
	if len(g.Columns) == 0 {
		return defaultGrid()
	}
	return g
}

func gridSlots(g config.GridLayout) int {
	n := 0
	for _, c := range g.Columns {
		n += c.Rows
	}
	return n
}

// gridSpec is the session form of a grid: [weight, rows] per column.
func gridSpec(g config.GridLayout) [][2]int {
	out := make([][2]int, len(g.Columns))
	for i, c := range g.Columns {
		out[i] = [2]int{c.Weight, c.Rows}
	}
	return out
}

func gridFromSpec(spec [][2]int) config.GridLayout {
	g := config.GridLayout{Name: "Custom"}
	for _, c := range spec {
		g.Columns = append(g.Columns, gcol(c[0], c[1]))
	}
	return normalizeGrid(g)
}

// gridTemplates are the presets followed by the user's saved templates.
func (m model) gridTemplates() []config.GridLayout {
	out := make([]config.GridLayout, 0, len(gridPresets)+len(m.cfg.Layouts))
	out = append(out, gridPresets...)
	for _, l := range m.cfg.Layouts {
		out = append(out, normalizeGrid(l))
	}
	return out
}

func isPresetIndex(i int) bool { return i < len(gridPresets) }

// sameGrid reports whether two grids have the same shape (names are ignored).
func sameGrid(a, b config.GridLayout) bool {
	if len(a.Columns) != len(b.Columns) {
		return false
	}
	for i := range a.Columns {
		if a.Columns[i] != b.Columns[i] {
			return false
		}
	}
	return true
}

// applyGrid switches to grid layout g, adding panes so every slot is filled. Extra panes
// are kept (they scroll into view with focus); nothing is removed without asking.
func (m *model) applyGrid(g config.GridLayout) {
	m.grid = normalizeGrid(g)
	for len(m.panes) < gridSlots(m.grid) {
		if !m.addPane(len(m.panes) - 1) {
			break
		}
	}
	m.layout = layoutGrid
	m.ensurePaneVisible()
	m.status = uiText("grid_applied", map[string]any{"Name": m.grid.Name}, "Layout: "+m.grid.Name)
}

// gridCell is one pane slot: its column and its position within the column.
type gridCell struct {
	col, row, rows int
}

// gridRects lays out count panes starting at pane index start in the grid. Columns that
// get no pane (fewer panes than slots) are dropped and their width shared out.
func (m model) gridRects(start, count, x0, avail, total int) []paneRect {
	type colAlloc struct {
		weight, rows int
	}
	var cols []colAlloc
	left := count
	for _, c := range m.grid.Columns {
		if left <= 0 {
			break
		}
		r := min(c.Rows, left)
		cols = append(cols, colAlloc{c.Weight, r})
		left -= r
	}
	sumW := 0
	for _, c := range cols {
		sumW += c.weight
	}
	out := make([]paneRect, 0, count)
	x, idx, usedW := x0, start, 0
	for ci, c := range cols {
		w := avail * c.weight / max(sumW, 1)
		if ci == len(cols)-1 {
			w = avail - usedW
		}
		y := 1
		for r := range c.rows {
			lines := total / c.rows
			if r == c.rows-1 {
				lines = total - (c.rows-1)*(total/c.rows)
			}
			rows := max(1, lines-paneChrome)
			out = append(out, paneRect{idx: idx, x: x, y: y, w: w, rows: rows, totalLines: rows + paneChrome})
			y += rows + paneChrome
			idx++
		}
		x += w
		usedW += w
	}
	return out
}

// renderGridPanes draws grid rects: each column is a vertical stack, columns side by side.
func (m model) renderGridPanes(rects []paneRect, before, after string) string {
	var cols []string
	if before != "" {
		cols = append(cols, before)
	}
	for i := 0; i < len(rects); {
		j := i
		var cells []string
		for j < len(rects) && rects[j].x == rects[i].x {
			r := rects[j]
			p := m.panes[r.idx]
			if p.isInfo() {
				cells = append(cells, m.renderInfoPane(r, m.activePane == r.idx))
			} else {
				cells = append(cells, m.renderPane(p, m.activePane == r.idx, r.w, r.rows))
			}
			j++
		}
		cols = append(cols, strings.Join(cells, "\n"))
		i = j
	}
	if after != "" {
		cols = append(cols, after)
	}
	return joinH(cols...)
}

// gridThumb draws a small picture of g, w×h cells, as one line drawing with shared borders
// (├ ┬ ┼ junctions), so even four stacked panes fit in five rows. The highlighted column
// (or -1) is drawn in the accent color.
func gridThumb(g config.GridLayout, w, h, hiCol int, color lipgloss.Style) string {
	key := fmt.Sprint(themeGen, gridSpec(g), w, h, hiCol, color.GetForeground(), color.GetBold())
	thumbMemo.Lock()
	s, ok := thumbMemo.m[key]
	thumbMemo.Unlock()
	if ok {
		return s
	}
	s = drawGridThumb(g, w, h, hiCol, color)
	thumbMemo.Lock()
	if len(thumbMemo.m) > 256 {
		clear(thumbMemo.m)
	}
	thumbMemo.m[key] = s
	thumbMemo.Unlock()
	return s
}

// thumbMemo caches thumbnails: they are pure functions of shape, size, and colors.
var thumbMemo = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

func drawGridThumb(g config.GridLayout, w, h, hiCol int, color lipgloss.Style) string {
	const up, down, left, right = 1, 2, 4, 8
	mask := make([][]int, h)
	owner := make([][]int, h) // column a cell belongs to, for highlighting
	for y := range mask {
		mask[y] = make([]int, w)
		owner[y] = make([]int, w)
		for x := range owner[y] {
			owner[y][x] = -1
		}
	}
	hline := func(y, x1, x2, col int) {
		for x := x1; x <= x2; x++ {
			if x > x1 {
				mask[y][x] |= left
			}
			if x < x2 {
				mask[y][x] |= right
			}
			if owner[y][x] < 0 || col == hiCol {
				owner[y][x] = col
			}
		}
	}
	vline := func(x, y1, y2, col int) {
		for y := y1; y <= y2; y++ {
			if y > y1 {
				mask[y][x] |= up
			}
			if y < y2 {
				mask[y][x] |= down
			}
			if owner[y][x] < 0 || col == hiCol {
				owner[y][x] = col
			}
		}
	}
	sumW := 0
	for _, c := range g.Columns {
		sumW += c.Weight
	}
	x0, acc := 0, 0
	for ci, c := range g.Columns {
		acc += c.Weight
		x1 := (w - 1) * acc / max(sumW, 1)
		if ci == len(g.Columns)-1 {
			x1 = w - 1
		}
		vline(x0, 0, h-1, ci)
		vline(x1, 0, h-1, ci)
		for r := 0; r <= c.Rows; r++ {
			hline((h-1)*r/c.Rows, x0, x1, ci)
		}
		x0 = x1
	}
	glyph := map[int]string{
		left | right: "─", up | down: "│", down | right: "┌", down | left: "┐", up | right: "└", up | left: "┘",
		up | down | right: "├", up | down | left: "┤", left | right | down: "┬", left | right | up: "┴",
		up | down | left | right: "┼", left: "─", right: "─", up: "│", down: "│",
	}
	hi := lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	var b strings.Builder
	for y := range mask {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := range mask[y] {
			ch, ok := glyph[mask[y][x]]
			if !ok {
				b.WriteByte(' ')
				continue
			}
			if owner[y][x] == hiCol && hiCol >= 0 {
				b.WriteString(hi.Render(ch))
			} else {
				b.WriteString(color.Render(ch))
			}
		}
	}
	return b.String()
}

// gridSummary describes a grid in words, e.g. "3 columns · 5 panes".
func gridSummary(g config.GridLayout) string {
	return uiText("grid_summary", map[string]any{"Cols": len(g.Columns), "Panes": gridSlots(g)},
		strconv.Itoa(len(g.Columns))+" columns · "+strconv.Itoa(gridSlots(g))+" panes")
}
