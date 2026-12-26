package app

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/charmbracelet/x/ansi"
)

// A navigator pane, from top to bottom:
//
//	╭──────────────────────────────────────────╮
//	│ C: › Users › me                          │  breadcrumb (click a part to go there)
//	│ Name ▲                   Size   Modified │  column titles (click to sort)
//	│ 📁 docs/                      2026-01-02 ▐  entries; the thumb on the border shows
//	│✓📄 notes.txt             7B   2026-01-02 │  the position in a long folder
//	│ 1 folder, 1 file · 7B                2/3 │  selection or folder summary, position
//	╰──────────────────────────────────────────╯
//
// The first cell of a row is a marker, so selected and queued items can be told apart
// without relying on color. Columns disappear as the pane gets narrower.

// paneTitleMinLines is the height from which a pane has room for the column titles.
const paneTitleMinLines = 9

// paneSplit divides a pane of the given height: entries start `top` lines below the pane's
// first line and take `rows` lines. Short panes give up the column titles.
func paneSplit(lines int) (top, rows int) {
	if lines >= paneTitleMinLines {
		return 3, lines - paneChrome - 1
	}
	return 2, max(1, lines-paneChrome)
}

func newPaneRect(idx, x, y, w, lines int) paneRect {
	top, rows := paneSplit(lines)
	return paneRect{idx: idx, x: x, y: y, w: w, top: top, rows: rows, totalLines: top + rows + 2}
}

// scrollStart is the first visible row of a list of n rows: the remembered position, moved
// just enough to show the cursor, never leaving blank rows below the end.
func scrollStart(top, cursor, n, rows int) int {
	if cursor < top {
		top = cursor
	} else if cursor >= top+rows {
		top = cursor - rows + 1
	}
	return max(0, min(top, n-rows))
}

// syncPaneScroll remembers where each visible pane is scrolled to. Without it, the list
// would move under the pointer after a click and a double-click could open a neighbour.
func (m *model) syncPaneScroll() {
	if m.width == 0 {
		return
	}
	for _, r := range m.paneRects() {
		p := &m.panes[r.idx]
		if p.isInfo() {
			continue
		}
		shown := m.jumpMatches(*p, m.activePane == r.idx)
		p.Top = scrollStart(p.Top, cursorRow(p.Cursor, shown), rowCount(*p, shown), r.rows)
	}
}

// jumpMatches returns the entries shown while a typed jump narrows the focused pane, or
// nil when everything is shown.
func (m model) jumpMatches(p pane, focused bool) []int {
	if !focused || m.jumpBuffer == "" || !time.Now().Before(m.jumpUntil) {
		return nil
	}
	pat := strings.ToLower(m.jumpBuffer)
	out := make([]int, 0, len(p.Entries))
	for i := range p.Entries {
		if strings.HasPrefix(strings.ToLower(p.Entries[i].Name), pat) {
			out = append(out, i)
		}
	}
	return out
}

func rowCount(p pane, shown []int) int {
	if shown != nil {
		return len(shown)
	}
	return len(p.Entries)
}

// cursorRow is the row of entry `cursor` among the shown entries.
func cursorRow(cursor int, shown []int) int {
	if shown == nil {
		return cursor
	}
	for row, i := range shown {
		if i == cursor {
			return row
		}
	}
	return 0
}

// paneCols are the column widths of a pane; a zero width means the column is not shown.
type paneCols struct {
	name, size, mod int
	modLayout       string
}

const (
	colGap     = 2
	sizeColW   = 9
	dateColW   = len("2006-01-02")
	minuteColW = len("2006-01-02 15:04")
)

// columnsFor picks the columns that fit in w cells while leaving names enough room.
func columnsFor(w int, details bool) paneCols {
	c := paneCols{name: w}
	if !details {
		return c
	}
	if w >= 32 {
		c.size = sizeColW
		c.name -= sizeColW + colGap
	}
	switch {
	case w >= 60:
		c.mod, c.modLayout = minuteColW, "2006-01-02 15:04"
	case w >= 46:
		c.mod, c.modLayout = dateColW, time.DateOnly
	}
	if c.mod > 0 {
		c.name -= c.mod + colGap
	}
	return c
}

// hasDetails reports a pane whose items have sizes and dates (drives and Kubernetes
// objects do not).
func hasDetails(p pane) bool {
	return p.Path != myComputerPath && !strings.HasPrefix(p.Path, kubeScheme)
}

// sortArrow marks the sorted column: ▲ smallest/oldest first, ▼ the reverse.
func (m model) sortArrow() string {
	if m.cfg.SortAsc {
		return "▲"
	}
	return "▼"
}

// columnTitles draws the title row; the sorted column stands out and has an arrow.
func (m model) columnTitles(p pane, c paneCols) string {
	mode := m.sortModes[m.sortIndex]
	title := func(key, label string, w int, sorted, right bool) string {
		label = uiText(key, nil, label)
		st := &sgrMuted
		if sorted {
			label += " " + m.sortArrow()
			st = &sgrSorted
		}
		label = ansi.Truncate(label, w, "…")
		pad := strings.Repeat(" ", max(0, w-cellWidth(label)))
		if right {
			return pad + st.wrap(label)
		}
		return st.wrap(label) + pad
	}
	if !hasDetails(p) {
		return title("col_name", "Name", c.name, false, false)
	}
	name := title("col_name", "Name", c.name, mode == fs.SortName, false)
	if (mode == fs.SortType) || (mode == fs.SortSize && c.size == 0) || (mode == fs.SortTime && c.mod == 0) {
		// The sorted column is not on screen: name it next to the title.
		by := uiText("col_by_type", nil, "by type")
		switch mode {
		case fs.SortSize:
			by = uiText("col_by_size", nil, "by size")
		case fs.SortTime:
			by = uiText("col_by_time", nil, "by date")
		}
		by += " " + m.sortArrow()
		plain := uiText("col_name", nil, "Name")
		by = ansi.Truncate(by, max(0, c.name-cellWidth(plain)-2), "…")
		name = sgrMuted.wrap(plain) + "  " + sgrSorted.wrap(by) +
			strings.Repeat(" ", max(0, c.name-cellWidth(plain)-2-cellWidth(by)))
	}
	line := name
	gap := strings.Repeat(" ", colGap)
	if c.size > 0 {
		line += gap + title("col_size", "Size", c.size, mode == fs.SortSize, true)
	}
	if c.mod > 0 {
		line += gap + title("col_modified", "Modified", c.mod, mode == fs.SortTime, false)
	}
	return line
}

// columnAt returns the sort mode of the column title under (x, y).
func (m model) columnAt(x, y int) (paneIdx int, mode fs.SortMode, ok bool) {
	r, ok := m.paneRectAt(x, y)
	if !ok || r.top != 3 || y != r.y+2 {
		return 0, "", false
	}
	p := m.panes[r.idx]
	if p.isInfo() || !hasDetails(p) {
		return 0, "", false
	}
	c := columnsFor(max(1, r.w-4), true)
	col := x - (r.x + 2)
	switch {
	case col < 0 || col >= r.w-4:
		return 0, "", false
	case col < c.name || c.size == 0:
		return r.idx, fs.SortName, true
	case c.mod == 0 || col < c.name+colGap+c.size:
		return r.idx, fs.SortSize, true
	}
	return r.idx, fs.SortTime, true
}

// fitName shortens a name to w cells, keeping the extension: it often tells more than the
// end of a long title.
func fitName(name string, w int) string {
	if cellWidth(name) <= w {
		return name
	}
	ext := filepath.Ext(name)
	if n := cellWidth(ext); ext != "" && n <= 8 && w > n+8 {
		return ansi.Truncate(strings.TrimSuffix(name, ext), w-n, "…") + ext
	}
	return ansi.Truncate(name, w, "…")
}

// rowMark is the marker cell of an entry: selected here, selected globally, or queued.
func (m model) rowMark(p *pane, path string) (string, *sgrPair, bool) {
	if _, ok := p.LocalSelection[path]; ok {
		return "✓", &sgrLocalSel, true
	}
	if _, ok := m.globalSelection[path]; ok {
		return "◆", &sgrGlobalSel, true
	}
	if m.queue.IsQueued(path) {
		return "»", &sgrQueued, false
	}
	return " ", nil, false
}

// entryRow draws one entry across rowW cells (marker, columns, and a trailing space). A row
// is one allocation: this runs for every visible row of every frame.
func (m model) entryRow(p *pane, e *fs.Entry, rowW int, c paneCols, cursor, focused bool) string {
	mark, markSt, selected := m.rowMark(p, e.Path)

	name := safeName(e.Name)
	switch {
	case e.IsDir:
		name += "/"
	case e.CloudOnly:
		name += " ☁"
	}
	icon := ""
	if m.renderIcons {
		icon = iconForEntry(e.Name, e.IsDir)
	}

	// A short status sits at the right end of the name column.
	size := ""
	if e.IsDir {
		size = m.dirSizeLabel(e.Path)
	} else if c.size > 0 {
		size = humanSize(e.Size)
	}
	status, warn := "", false
	if it, ok := m.kubeItems[e.Path]; ok && it.Status != "" {
		status, warn = it.Status, it.Warn
	} else if c.size == 0 && size != "" {
		status = size
	} else if g := m.gitMark(e.Path, e.IsDir); g != "" {
		status, warn = g, g == "U" || g == "D"
	}
	nameW := c.name
	if icon != "" {
		nameW -= cellWidth(icon) + 1
	}
	if status != "" {
		status = ansi.Truncate(status, max(1, c.name/2), "…")
		nameW -= cellWidth(status) + 1
	}
	name = fitName(name, max(1, nameW))

	// st styles the whole row (cursor and selections); otherwise each part has its own.
	var st *sgrPair
	if cursor || selected {
		st = markSt
		if cursor && focused {
			st = &sgrCursor
		} else if cursor && !selected {
			st = &sgrCursorDim
		}
	}
	var stack [512]byte
	b, w := stack[:0], 0 // w counts the cells written
	add := func(own *sgrPair, text string) {
		if st == nil && own != nil && text != "" {
			b = append(append(append(b, own.on...), text...), own.off...)
		} else {
			b = append(b, text...)
		}
		w += cellWidth(text)
	}
	gap := func(n int) {
		for range n {
			b = append(b, ' ')
		}
		w += max(0, n)
	}
	if st != nil {
		b = append(b, st.on...)
	}
	add(markSt, mark)
	if icon != "" {
		add(nil, icon)
		gap(1)
	}
	if e.IsDir {
		add(&sgrDir, name)
	} else {
		add(nil, name)
	}
	gap(nameW - cellWidth(name))
	if status != "" {
		gap(1)
		if warn {
			add(&sgrWarn, status)
		} else {
			add(&sgrMuted, status)
		}
	}
	if c.size > 0 {
		gap(colGap + c.size - cellWidth(size))
		add(&sgrMuted, size)
	}
	if c.mod > 0 {
		gap(colGap)
		var date [32]byte
		d := date[:0]
		if !e.ModTime.IsZero() {
			d = e.ModTime.Local().AppendFormat(d, c.modLayout)
		}
		if st == nil {
			b = append(append(append(b, sgrMuted.on...), d...), sgrMuted.off...)
		} else {
			b = append(b, d...)
		}
		w += len(d)
		gap(c.mod - len(d))
	}
	gap(rowW - w)
	if st != nil {
		b = append(b, st.off...)
	}
	if w > rowW { // a pane too narrow for its own columns
		return ansi.Truncate(string(b), rowW, "…")
	}
	return string(b)
}

// paneSummary totals a listing; it is cached per listing because folders can be large.
type paneSummary struct {
	folders, files int
	bytes          int64
}

func (m model) summaryOf(p pane) paneSummary {
	if len(p.Entries) == 0 {
		return paneSummary{}
	}
	key := &p.Entries[0]
	if m.rc != nil {
		if s, ok := m.rc.summaries[key]; ok {
			return s
		}
	}
	var s paneSummary
	for i := range p.Entries {
		switch e := &p.Entries[i]; {
		case e.Name == "..":
		case e.IsDir:
			s.folders++
		default:
			s.files++
			s.bytes += e.Size
		}
	}
	if m.rc != nil {
		// Every listing has its own backing array, so an entry is never stale; the map is
		// dropped now and then so it does not keep old listings alive.
		if m.rc.summaries == nil || len(m.rc.summaries) >= 32 {
			m.rc.summaries = make(map[*fs.Entry]paneSummary, 8)
		}
		m.rc.summaries[key] = s
	}
	return s
}

// paneFooter is the last line of a pane: what is selected, else a summary of the folder
// (or the current item when the pane is too narrow for the details columns), and on the
// right the cursor position.
func (m model) paneFooter(p pane, c paneCols, w, row, n int) string {
	if n == 0 {
		return ""
	}
	pos := strconv.Itoa(row+1) + "/" + strconv.Itoa(n)
	left, st := "", &sgrMuted
	if n := len(p.LocalSelection); n > 0 {
		left, st = m.selectionSummary(p), &sgrSorted
	} else if meta := m.entryMeta(p, c); meta != "" {
		left = meta
	} else {
		s := m.summaryOf(p)
		left = uiText("pane_summary", map[string]any{"Folders": s.folders, "Files": s.files},
			strconv.Itoa(s.folders)+" folders, "+strconv.Itoa(s.files)+" files")
		if s.files > 0 && hasDetails(p) {
			left += " · " + humanSize(s.bytes)
		}
		if free, ok := m.freeSpaceOf(p.Path); ok {
			left += " · " + uiText("pane_free", map[string]any{"Size": humanSize(free)}, humanSize(free)+" free")
		}
	}
	if p.Loading {
		left = uiText("pane_reloading", nil, "Loading…")
	}
	room := w - cellWidth(pos) - 1
	if room < 1 {
		return sgrMuted.wrap(ansi.Truncate(pos, w, "…"))
	}
	left = ansi.Truncate(left, room, "…")
	return st.wrap(left) + strings.Repeat(" ", room-cellWidth(left)+1) + sgrMuted.wrap(pos)
}

// selectionSummary is "3 selected · 4.5MB"; folders count with their measured size, and a
// "+" tells that some have not been measured.
func (m model) selectionSummary(p pane) string {
	var bytes int64
	unknown := false
	left := len(p.LocalSelection)
	for i := range p.Entries {
		if left == 0 {
			break
		}
		e := &p.Entries[i]
		if _, ok := p.LocalSelection[e.Path]; !ok {
			continue
		}
		left--
		if !e.IsDir {
			bytes += e.Size
		} else if s, ok := m.dirSizes[e.Path]; ok {
			bytes += s.Bytes
			unknown = unknown || s.Partial
		} else {
			unknown = true
		}
	}
	n := len(p.LocalSelection)
	out := uiText("pane_selected", map[string]any{"Count": n}, strconv.Itoa(n)+" selected")
	if bytes > 0 || !unknown {
		out += " · " + humanSize(bytes)
		if unknown {
			out += "+"
		}
	}
	return out
}

// entryMeta describes the item under the cursor when its row does not: Kubernetes objects,
// and files in panes too narrow for the columns.
func (m model) entryMeta(p pane, c paneCols) string {
	if p.Cursor < 0 || p.Cursor >= len(p.Entries) {
		return ""
	}
	e := p.Entries[p.Cursor]
	if e.Name == ".." {
		return ""
	}
	if strings.HasPrefix(e.Path, kubeScheme) {
		return m.kubeEntryMeta(e)
	}
	if !hasDetails(p) || c.mod > 0 {
		return ""
	}
	var parts []string
	if c.size == 0 && !e.IsDir {
		parts = append(parts, humanSize(e.Size))
	}
	if !e.ModTime.IsZero() {
		parts = append(parts, e.ModTime.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

// renderPane draws a navigator in rect r.
func (m model) renderPane(p pane, focused bool, r paneRect) string {
	width := max(r.w, minPaneWidth)
	// The text area lies between the marker cell and the trailing space of each row, so
	// every row is clipped to it and panes keep their height.
	textW := max(1, width-4)
	pathLine := ""
	if p.Filter == "" && p.ExtFilter == "" {
		pathLine, _ = breadcrumbLine(m.breadcrumbs(p.Path), textW)
	} else {
		pathLine = safeName(filepath.Clean(p.Path))
		if p.Path == myComputerPath || strings.HasPrefix(p.Path, kubeScheme) || isArcPath(p.Path) {
			pathLine = safeName(displayPath(p.Path))
		}
		pathLine = renderUI("pane_path", map[string]any{"Path": pathLine, "Filter": p.Filter, "Ext": p.ExtFilter})
	}
	lines := make([]string, 0, r.top+r.rows+1)
	text := func(s string) string { return " " + ansi.Truncate(s, textW, "…") }
	lines = append(lines, " "+headerStyle.Render(ansi.Truncate(truncateLeft(pathLine, textW), textW, "…")))

	cols := columnsFor(textW, hasDetails(p))
	if r.top == 3 {
		lines = append(lines, " "+m.columnTitles(p, cols)+" ")
	}
	spec := paneBox(focused, false)
	spec.padX = 0

	shown := m.jumpMatches(p, focused)
	n, row := rowCount(p, shown), cursorRow(p.Cursor, shown)
	switch {
	case p.Error != "":
		lines = append(lines, text(renderUI("pane_error", map[string]any{"Error": safeName(p.Error)})))
		n = 0
	case p.Loading && len(p.Entries) == 0:
		lines = append(lines, text(renderUI("pane_loading", nil)))
	case n == 0:
		lines = append(lines, text(renderUI("pane_empty", nil)))
	default:
		start := scrollStart(p.Top, row, n, r.rows)
		for i := start; i < min(n, start+r.rows); i++ {
			idx := i
			if shown != nil {
				idx = shown[i]
			}
			lines = append(lines, m.entryRow(&p, &p.Entries[idx], width-2, cols, idx == p.Cursor, focused))
		}
		if n > r.rows {
			size := max(1, r.rows*r.rows/n)
			spec.thumbFrom = r.top - 1 + start*(r.rows-size)/(n-r.rows)
			spec.thumbTo = spec.thumbFrom + size
		}
	}
	for len(lines) < r.top-1+r.rows {
		lines = append(lines, "")
	}
	lines = append(lines, " "+m.paneFooter(p, cols, textW, row, n)+" ")
	return drawBox(strings.Join(lines, "\n"), width, spec)
}

// sgrPair is a style as escape sequences, for text styled by concatenation.
type sgrPair struct{ on, off string }

func (s *sgrPair) wrap(t string) string {
	if t == "" {
		return ""
	}
	return s.on + t + s.off
}

var (
	sgrMuted, sgrSorted, sgrDir, sgrWarn, sgrQueued    sgrPair
	sgrCursor, sgrCursorDim, sgrLocalSel, sgrGlobalSel sgrPair
)

// buildPaneStyles is called by applyTheme.
func buildPaneStyles() {
	set := func(p *sgrPair, st lipgloss.Style) { p.on, p.off = sgr(st) }
	set(&sgrMuted, lipgloss.NewStyle().Foreground(colMuted))
	set(&sgrSorted, lipgloss.NewStyle().Foreground(colAccent))
	set(&sgrDir, dirStyle)
	set(&sgrWarn, lipgloss.NewStyle().Foreground(colWarning))
	set(&sgrQueued, queuedStyle)
	set(&sgrCursor, lipgloss.NewStyle().Background(colHighlight).Foreground(colHighlightText).Bold(true))
	set(&sgrCursorDim, lipgloss.NewStyle().Background(colButton).Foreground(colButtonText))
	set(&sgrLocalSel, localSelStyle)
	set(&sgrGlobalSel, globalSelStyle)
}
