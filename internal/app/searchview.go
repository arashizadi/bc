package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The search window: two input fields, the options with their keys and state, the matches
// as a menu, and the line of the selected match.

// searchLayout records where things were drawn, relative to the dialog's top-left corner.
type searchLayout struct {
	view          string
	find, replace int // rows of the input fields
	inCol         int // first column of the input text
	hits          []optionHit
}

// optionKeys shows options as "key  label state", with the states that are on standing out.
func optionKeys(w int, opts ...[3]string) string {
	items := make([]string, len(opts))
	for i, o := range opts {
		items[i] = keyCap(" "+o[0]+" ") + " " + mutedText(o[1])
		if o[2] != "" {
			items[i] += " " + sgrSorted.wrap(o[2])
		}
	}
	return flowItems(w, items)
}

func (m model) layoutSearch() searchLayout {
	w := m.modalWidth(64, 8, 118)
	inner := w - 6
	title := uiText("search_title", nil, "Search")
	if m.searchMode {
		title = uiText("search_title_replace", nil, "Search and replace")
	}
	lines := splitLines(modalTitle(title, inner))
	lay := searchLayout{}

	labels := [2]string{uiText("search_label_find", nil, "Find"), uiText("search_label_replace", nil, "Replace")}
	labelW := max(cellWidth(labels[0]), cellWidth(labels[1])) + 2
	field := func(i int, value string) {
		st := &sgrMuted
		if m.searchFocus == i {
			st = &sgrSorted
		}
		lines = append(lines, st.wrap(fitLine(labels[i], labelW))+inputField(value, inner-labelW))
	}
	query, replace := m.searchQuery, m.searchReplace
	if m.searchFocus == 0 {
		query = m.renderInputWithSelection(m.searchQuery, m.searchQueryCur, m.searchQuerySel)
	}
	if m.searchFocus == 1 {
		replace = m.renderInputWithSelection(m.searchReplace, m.searchReplaceCur, m.searchReplaceSel)
	}
	top := 1 + m.dialogPad()
	lay.find, lay.inCol = top+len(lines), dialogLeft+labelW+1
	field(0, query)
	lay.replace = top + len(lines)
	field(1, replace)

	if m.height >= 30 {
		lines = append(lines, "")
	}
	state := func(on bool) string {
		if on {
			return onOff(true)
		}
		return ""
	}
	in := uiText("search_in_contents", nil, "file contents")
	if m.searchByName {
		in = uiText("search_in_names", nil, "file names")
	}
	lines = append(lines, splitLines(optionKeys(inner,
		[3]string{"Ctrl+N", uiText("search_opt_in", nil, "in"), in},
		[3]string{"Ctrl+G", uiText("search_opt_regex", nil, "regex"), state(m.searchRegex)},
		[3]string{"Ctrl+E", uiText("search_opt_case", nil, "match case"), state(m.searchCase)},
		[3]string{"Ctrl+R", uiText("search_opt_replace", nil, "replace"), state(m.searchMode)},
	))...)
	lines = append(lines, "")
	hint := splitLines(hintBar(renderUI("hint_search", nil), inner))

	if plan := m.replacePlan; plan != nil {
		lines = append(lines, renderUI("search_plan_title", map[string]any{"Matches": plan.total, "Files": len(plan.files), "Partial": plan.partial}))
		room := m.dialogRoom(len(lines)+3+len(hint), len(plan.samples))
		for _, smp := range plan.samples[:min(room, len(plan.samples))] {
			lines = append(lines, "  "+ansi.Truncate(safeName(smp), inner-2, "…"))
		}
		if more := plan.total - min(room, len(plan.samples)); more > 0 {
			lines = append(lines, "  "+renderUI("search_plan_more", map[string]any{"Count": more}))
		}
		lines = append(lines, "", ansi.Truncate(renderUI("search_plan_hint", nil), inner, "…"))
		lay.view = m.dialogFrame(w).Render(strings.Join(lines, "\n"))
		return lay
	}

	n := len(m.searchResults)
	root := m.active().Path
	switch {
	case strings.TrimSpace(m.searchQuery) == "":
		lines = append(lines, mutedText(ansi.Truncate(uiText("search_start", nil, "Type to search this folder and everything below it"), inner, "…")))
	case n == 0:
		lines = append(lines, mutedText(renderUI("search_no_results", nil)))
	default:
		pos := strconv.Itoa(m.searchSelected+1) + "/" + strconv.Itoa(n)
		lines = append(lines, rightText(sgrSorted.wrap(renderUI("search_count", map[string]any{"Count": n})), mutedText(pos), inner))
	}
	// The window keeps its size while results come and go.
	below := 3 // the preview line between blank ones
	if m.height < 20 {
		below = 0
	}
	rows := m.dialogRoom(len(lines)+below+len(hint), 12)
	start := scrollStart(m.searchSelected-rows/2, m.searchSelected, n, rows)
	for i := start; i < start+rows; i++ {
		if i >= n {
			lines = append(lines, "")
			continue
		}
		lay.hits = append(lay.hits, optionHit{row: top + len(lines), col0: dialogLeft, col1: dialogLeft + inner, idx: i})
		lines = append(lines, menuRow(searchHitLabel(m.searchResults[i], root, m.searchByName), i == m.searchSelected, inner))
	}
	if below > 0 {
		preview := ""
		if m.searchSelected >= 0 && m.searchSelected < n && !m.searchByName {
			preview = searchHitPreview(m.searchResults[m.searchSelected], inner)
		}
		lines = append(lines, "", preview, "")
	}
	lines = append(lines, hint...)
	lay.view = m.dialogFrame(w).Render(strings.Join(lines, "\n"))
	return lay
}

func (m model) renderSearchModal() string { return m.layoutSearch().view }

// searchHitLabel is a result row: the path below the searched folder, and the position.
func searchHitLabel(h searchHit, root string, byName bool) string {
	p := h.Path
	if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
		p = rel
	}
	// A tab separates the columns of a menu row, so none may come from the name.
	p = safeName(p)
	if byName {
		if h.IsDir {
			p += "/"
		}
		return p
	}
	return p + "\t" + fmt.Sprintf("%d:%d", h.Line, h.Col)
}

// searchHitPreview shows the matching line with the match highlighted, keeping some text
// before it when the line is long.
func searchHitPreview(h searchHit, w int) string {
	start := min(max(h.Start, 0), len(h.Text))
	end := min(max(h.End, start), len(h.Text))
	before, match, after := strings.TrimLeft(safeLine(h.Text[:start]), " "), safeLine(h.Text[start:end]), safeLine(h.Text[end:])
	match = ansi.Truncate(match, w, "…")
	if room := max(0, (w-cellWidth(match))/2); cellWidth(before) > room {
		before = truncateLeft(before, room)
		if room == 0 {
			before = ""
		}
	}
	after = ansi.Truncate(after, max(0, w-cellWidth(before)-cellWidth(match)), "…")
	return sgrMuted.wrap(before) + sgrCursor.wrap(match) + sgrMuted.wrap(after)
}

// handleSearchMouse puts the caret where a field was clicked; a click on a result selects
// it and a double-click opens it.
func (m *model) handleSearchMouse(x, y, clickCount int) tea.Cmd {
	lay := m.layoutSearch()
	ox, oy := m.dialogOrigin(lay.view)
	x, y = x-ox, y-oy
	place := func(text string, cur, sel *int) {
		*cur = min(max(0, x-lay.inCol), len([]rune(text)))
		*sel = -1
		switch clickCount {
		case 1:
		case 2:
			*sel, *cur = wordRangeAt(text, *cur)
		default:
			*sel, *cur = 0, len([]rune(text))
		}
	}
	switch y {
	case lay.find:
		m.searchFocus, m.searchReplaceSel = 0, -1
		place(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel)
		return nil
	case lay.replace:
		m.searchFocus, m.searchQuerySel = 1, -1
		place(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel)
		return nil
	}
	for _, h := range lay.hits {
		if y == h.row && x >= h.col0 && x < h.col1 {
			m.searchSelected = h.idx
			if clickCount == 2 && !m.searchMode {
				next, cmd := m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if nm, ok := next.(model); ok {
					*m = nm
				}
				return cmd
			}
			return nil
		}
	}
	return nil
}
