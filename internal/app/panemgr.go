package app

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// The Pane Manager (F11) has four sections, cycled with Tab / Shift+Tab:
//
//	Layout     Tiled · Accordion · Grid · Single · Stacked (←→ switches live)
//	Templates  grid presets and saved templates as thumbnails (Enter applies)
//	Customize  the current grid: ←→ column, ↓/↑ stack more/fewer panes, [ ] width,
//	           Insert/Backspace add/remove a column, S saves it as a template
//	Panes      ←→ pane, Insert adds, Backspace removes (after confirming), I info pane
const (
	wmSecLayout = iota
	wmSecTemplates
	wmSecGrid
	wmSecPanes
	wmSections
)

func (m *model) openWindowManager() {
	m.wmSel = m.activePane
	m.wmSection = wmSecPanes
	m.wmCol = 0
	m.wmTplSel = 0
	for i, t := range m.gridTemplates() {
		if sameGrid(t, m.grid) {
			m.wmTplSel = i
			break
		}
	}
	m.reopenWindowManager(wmSecPanes)
	m.status = uiText("wm_opened", nil, "Pane manager")
}

// reopenWindowManager shows the Pane Manager again (after a confirmation or name prompt)
// with its selections intact.
func (m *model) reopenWindowManager(section int) {
	m.wmSection = section
	m.wmSel = min(max(m.wmSel, 0), len(m.panes)-1)
	m.openConfirm(prompt.KindWindows, uiText("wm_title", nil, "Pane Manager"), nil, 0)
}

// requestRemovePane asks before closing pane i; panes that cannot go are refused at once.
func (m *model) requestRemovePane(i int) {
	if reason := m.paneRemovalBlocked(i); reason != "" {
		m.status = reason
		return
	}
	m.wmPending = i
	title := uiText("wm_remove_title", map[string]any{"Pane": i + 1}, "Remove pane "+strconv.Itoa(i+1)+"?") +
		" | " + displayPath(m.panes[i].Path)
	m.openConfirm(prompt.KindPaneRemove, title, []string{uiText("m_opt_cancel", nil, "Cancel"), uiText("wm_remove", nil, "Remove")}, 0)
}

// paneRemovalBlocked explains why pane i cannot be removed ("" when it can).
func (m model) paneRemovalBlocked(i int) string {
	switch {
	case i < 0 || i >= len(m.panes):
		return ""
	case len(m.panes) <= minPanes:
		return uiText("wm_min_panes", map[string]any{"Min": minPanes}, "At least two panes stay open")
	case !m.panes[i].isInfo() && m.navPaneCount() <= 1:
		return uiText("wm_last_navigator", nil, "The last navigator cannot be removed")
	}
	return ""
}

func (m *model) handleWindowManagerKey(msg tea.KeyPressMsg) tea.Cmd {
	m.wmSel = min(max(m.wmSel, 0), len(m.panes)-1)
	key := normalizeKey(msg.String())
	switch {
	case kindOf(msg) == kindEsc:
		m.prompts.Close()
		m.status = uiText("wm_closed", nil, "Pane manager closed")
		return nil
	case kindOf(msg) == kindTab:
		m.wmSection = (m.wmSection + 1) % wmSections
		return nil
	case key == "shift+tab":
		m.wmSection = (m.wmSection + wmSections - 1) % wmSections
		return nil
	case kindOf(msg) == kindRunes && strings.EqualFold(msg.Text, "s"):
		m.openPrompt(prompt.KindLayoutName, uiText("wm_save_title", nil, "Save layout as template")+" | "+gridSummary(m.grid), m.suggestTemplateName())
		return nil
	}
	switch m.wmSection {
	case wmSecLayout:
		m.wmLayoutKey(msg)
	case wmSecTemplates:
		m.wmTemplateKey(msg)
	case wmSecGrid:
		m.wmGridKey(msg)
	default:
		m.wmPanesKey(msg)
	}
	return nil
}

// sectionMove handles ↑/↓ as moving between sections (outside the grid editor).
func (m *model) sectionMove(msg tea.KeyPressMsg) bool {
	switch kindOf(msg) {
	case kindUp:
		m.wmSection = (m.wmSection + wmSections - 1) % wmSections
	case kindDown:
		m.wmSection = (m.wmSection + 1) % wmSections
	default:
		return false
	}
	return true
}

func (m *model) wmLayoutKey(msg tea.KeyPressMsg) {
	if m.sectionMove(msg) {
		return
	}
	i := 0
	for j, n := range layoutNames {
		if n == m.currentLayout() {
			i = j
		}
	}
	switch kindOf(msg) {
	case kindLeft:
		m.setLayout(layoutNames[(i+len(layoutNames)-1)%len(layoutNames)])
	case kindRight:
		m.setLayout(layoutNames[(i+1)%len(layoutNames)])
	case kindEnter:
		m.prompts.Close()
	case kindRunes:
		switch msg.Text {
		case "+", "=":
			m.panesPerScreen = min(m.panesPerScreen+1, maxPanes)
			m.ensurePaneVisible()
		case "-", "_":
			m.panesPerScreen = max(m.panesPerScreen-1, 1)
			m.ensurePaneVisible()
		}
	}
}

func (m *model) wmTemplateKey(msg tea.KeyPressMsg) {
	if m.sectionMove(msg) {
		return
	}
	tpls := m.gridTemplates()
	m.wmTplSel = min(max(m.wmTplSel, 0), len(tpls)-1)
	switch kindOf(msg) {
	case kindLeft:
		m.wmTplSel = (m.wmTplSel + len(tpls) - 1) % len(tpls)
	case kindRight:
		m.wmTplSel = (m.wmTplSel + 1) % len(tpls)
	case kindEnter:
		m.applyGrid(tpls[m.wmTplSel])
		m.wmCol = 0
	case kindBackspace, kindDelete:
		if isPresetIndex(m.wmTplSel) {
			m.status = uiText("wm_preset_fixed", nil, "Built-in templates cannot be deleted")
			return
		}
		m.wmPending = m.wmTplSel
		name := tpls[m.wmTplSel].Name
		m.openConfirm(prompt.KindLayoutDelete, uiText("wm_delete_template", map[string]any{"Name": name}, "Delete template "+name+"?"),
			[]string{uiText("m_opt_cancel", nil, "Cancel"), uiText("m_opt_delete", nil, "Delete")}, 0)
	}
}

// wmGridKey edits the current grid; every change applies to the window right away.
func (m *model) wmGridKey(msg tea.KeyPressMsg) {
	g := cloneGrid(m.grid)
	m.wmCol = min(max(m.wmCol, 0), len(g.Columns)-1)
	c := &g.Columns[m.wmCol]
	switch kindOf(msg) {
	case kindLeft:
		m.wmCol = (m.wmCol + len(g.Columns) - 1) % len(g.Columns)
		return
	case kindRight:
		m.wmCol = (m.wmCol + 1) % len(g.Columns)
		return
	case kindDown:
		if c.Rows >= maxGridRows || gridSlots(g) >= maxPanes {
			return
		}
		c.Rows++
	case kindUp:
		if c.Rows <= 1 {
			return
		}
		c.Rows--
	case kindInsert:
		if len(g.Columns) >= maxGridCols || gridSlots(g) >= maxPanes {
			return
		}
		g.Columns = append(g.Columns[:m.wmCol+1], append([]config.GridColumn{gcol(1, 1)}, g.Columns[m.wmCol+1:]...)...)
		m.wmCol++
	case kindBackspace, kindDelete:
		if len(g.Columns) <= 1 {
			return
		}
		g.Columns = append(g.Columns[:m.wmCol], g.Columns[m.wmCol+1:]...)
		m.wmCol = min(m.wmCol, len(g.Columns)-1)
	case kindEnter:
		m.applyGrid(m.grid)
		m.prompts.Close()
		return
	case kindRunes:
		switch msg.Text {
		case "]", "+", "=":
			if c.Weight >= maxGridWeight {
				return
			}
			c.Weight++
		case "[", "-", "_":
			if c.Weight <= 1 {
				return
			}
			c.Weight--
		default:
			return
		}
	default:
		return
	}
	g.Name = uiText("wm_custom", nil, "Custom")
	for _, t := range m.gridTemplates() {
		if sameGrid(t, g) {
			g.Name = t.Name
		}
	}
	m.applyGrid(g)
}

func (m *model) wmPanesKey(msg tea.KeyPressMsg) {
	if m.sectionMove(msg) {
		return
	}
	n := len(m.panes)
	switch kindOf(msg) {
	case kindLeft:
		m.wmSel = (m.wmSel - 1 + n) % n
	case kindRight:
		m.wmSel = (m.wmSel + 1) % n
	case kindEnter:
		m.focusPane(m.wmSel)
		m.prompts.Close()
	case kindInsert:
		if m.addPane(m.wmSel) {
			m.wmSel = m.activePane
		}
	case kindBackspace, kindDelete:
		m.requestRemovePane(m.wmSel)
	case kindRunes:
		if strings.EqualFold(msg.Text, "i") {
			m.toggleInfoPane(m.wmSel)
		}
	}
}

// submitPaneManagerPrompt finishes the confirmations and the name prompt the Pane
// Manager raises, then returns to it. It reports whether kind belonged to it.
func (m *model) submitPaneManagerPrompt(kind prompt.Kind, choice string) bool {
	switch kind {
	case prompt.KindPaneRemove:
		if choice == uiText("wm_remove", nil, "Remove") && m.removePane(m.wmPending) {
			m.wmSel = min(m.wmPending, len(m.panes)-1)
		} else if choice != uiText("wm_remove", nil, "Remove") {
			m.status = uiText("m_status_canceled", nil, "Canceled")
		}
		m.reopenWindowManager(wmSecPanes)
	case prompt.KindLayoutDelete:
		if i := m.wmPending - len(gridPresets); choice == uiText("m_opt_delete", nil, "Delete") && i >= 0 && i < len(m.cfg.Layouts) {
			name := m.cfg.Layouts[i].Name
			m.cfg.Layouts = append(m.cfg.Layouts[:i], m.cfg.Layouts[i+1:]...)
			m.saveConfigKeys("layouts")
			m.wmTplSel = max(0, m.wmTplSel-1)
			m.status = m.savedStatus(uiText("wm_template_deleted", map[string]any{"Name": name}, "Deleted template "+name))
		}
		m.reopenWindowManager(wmSecTemplates)
	case prompt.KindLayoutName:
		m.saveGridTemplate(strings.TrimSpace(choice))
	default:
		return false
	}
	return true
}

// saveGridTemplate stores the current grid under name in config.yaml (replacing a saved
// template of the same name).
func (m *model) saveGridTemplate(name string) {
	if name == "" {
		m.status = uiText("m_status_canceled", nil, "Canceled")
		m.reopenWindowManager(wmSecGrid)
		return
	}
	t := cloneGrid(m.grid)
	t.Name = name
	idx := -1
	for i, l := range m.cfg.Layouts {
		if strings.EqualFold(l.Name, name) {
			idx = i
		}
	}
	if idx >= 0 {
		m.cfg.Layouts[idx] = t
	} else {
		m.cfg.Layouts = append(m.cfg.Layouts, t)
		idx = len(m.cfg.Layouts) - 1
	}
	m.saveConfigKeys("layouts")
	m.grid.Name = name
	m.wmTplSel = len(gridPresets) + idx
	m.status = m.savedStatus(uiText("wm_template_saved", map[string]any{"Name": name}, "Saved template "+name))
	m.reopenWindowManager(wmSecTemplates)
}

func (m model) suggestTemplateName() string {
	for i := len(m.cfg.Layouts) + 1; ; i++ {
		name := uiText("wm_template_default_name", map[string]any{"N": i}, "My layout "+strconv.Itoa(i))
		taken := false
		for _, l := range m.cfg.Layouts {
			taken = taken || strings.EqualFold(l.Name, name)
		}
		if !taken {
			return name
		}
	}
}

// renderWindowManager draws the four sections with the focused one highlighted and the
// key hints for that section at the bottom. On short terminals it steps down in density
// until it fits: less spacing, a single scrolling row of templates, and finally one-line
// summaries for the sections that are not focused.
func (m model) renderWindowManager() string {
	avail := max(10, m.height-3) // leave the status and footer rows visible
	level := 3
	for l := range 4 {
		if m.wmHeightAt(l) <= avail {
			level = l
			break
		}
	}
	key := m.wmCacheKey(level)
	if m.rc != nil && m.rc.wmKey == key {
		return m.rc.wmView
	}
	out := m.renderWindowManagerAt(level)
	if m.rc != nil {
		m.rc.wmKey, m.rc.wmView = key, out
	}
	return out
}

// wmGeometry is shared by the renderer and the height estimate so they always agree.
func (m model) wmGeometry(level int) (w, inner, bodyW, thumbH, tplPerRow, cardPerRow int) {
	w = m.modalWidth(64, 8, 110)
	inner = w - 6
	bodyW = inner - 13
	thumbH = 5
	if level > 0 {
		thumbH = 4
	}
	return w, inner, bodyW, thumbH, max(1, (bodyW+2)/(12+2)), max(1, (bodyW+1)/(18+1))
}

// wmHeightAt is the number of rows renderWindowManagerAt(level) produces, computed
// without rendering.
func (m model) wmHeightAt(level int) int {
	_, inner, _, thumbH, tplPerRow, cardPerRow := m.wmGeometry(level)
	collapsed := func(sec int) bool { return level >= 3 && sec != m.wmSection }
	h := 2 // title and rule
	tplRows := (len(m.gridTemplates()) + tplPerRow - 1) / tplPerRow
	if level >= 2 {
		tplRows = 1
	}
	switch {
	case collapsed(wmSecTemplates):
		h++
	default:
		h += tplRows * (thumbH + 1)
	}
	h++ // layout
	if collapsed(wmSecGrid) {
		h++
	} else {
		h += max(thumbH+1, 4)
	}
	if collapsed(wmSecPanes) {
		h++
	} else {
		h += (len(m.panes) + cardPerRow - 1) / cardPerRow * 4
	}
	h += strings.Count(m.wmHints(inner), "\n") + 1
	if level == 0 {
		h += 5 + 2 // gaps, vertical padding
	}
	return h + 2 // border
}

// wmCacheKey identifies everything the Pane Manager shows, so an unchanged manager is not
// redrawn (e.g. while the monitor ticks or a key is released).
func (m model) wmCacheKey(level int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%d|%d|%d|%d|%d|%d|%s|%d|%d|%v|%d", themeGen, m.width, m.height, level, m.wmSection, m.wmSel,
		m.wmTplSel, m.wmCol, m.currentLayout(), m.panesPerScreen, m.activePane, gridSpec(m.grid), len(m.cfg.Layouts))
	b.WriteString(m.grid.Name)
	for _, l := range m.cfg.Layouts {
		b.WriteString("|" + l.Name)
		fmt.Fprint(&b, gridSpec(l))
	}
	for _, p := range m.panes {
		b.WriteString("|" + p.Mode + "|" + p.Path)
	}
	return b.String()
}

func (m model) renderWindowManagerAt(level int) string {
	w, inner, bodyW, thumbH, _, _ := m.wmGeometry(level)
	labelW := 13
	var rows []string
	gap := func() {
		if level == 0 {
			rows = append(rows, "")
		}
	}
	collapsed := func(sec int) bool { return level >= 3 && sec != m.wmSection }
	section := func(sec int, label, body string) {
		l := lipgloss.NewStyle().Width(labelW).Foreground(colMuted).Render("  " + label)
		if sec == m.wmSection {
			l = lipgloss.NewStyle().Width(labelW).Foreground(colAccent).Bold(true).Render("▸ " + label)
		}
		rows = append(rows, joinH(l, body))
		gap()
	}
	rows = append(rows, strings.Split(modalTitle(uiText("wm_title", nil, "Pane Manager"), inner), "\n")...)
	gap()

	// Layout chips.
	var chips []string
	for _, name := range layoutNames {
		chips = append(chips, buttonChip(layoutLabel(name), name == m.currentLayout()))
	}
	layoutRow := strings.Join(chips, " ")
	if m.currentLayout() == layoutAccordion {
		layoutRow += "   " + mutedText(uiText("wm_per_screen", nil, "per screen")) + " " + stepper(strconv.Itoa(m.panesPerScreen))
	}
	section(wmSecLayout, uiText("wm_layout", nil, "Layout"), layoutRow)

	// Template thumbnails: all of them, or (short terminals) one row around the selection.
	const thumbW = 12
	perRow := max(1, (bodyW+2)/(thumbW+2))
	tpls := m.gridTemplates()
	sel := min(max(m.wmTplSel, 0), len(tpls)-1)
	if collapsed(wmSecTemplates) {
		section(wmSecTemplates, uiText("wm_templates", nil, "Templates"),
			mutedText(uiText("wm_templates_summary", map[string]any{"Name": tpls[sel].Name, "Count": len(tpls)}, tpls[sel].Name)))
	} else {
		first, last := 0, len(tpls)
		if level >= 2 && len(tpls) > perRow {
			first = min(max(0, sel-perRow/2), len(tpls)-perRow)
			last = first + perRow
		}
		var tplRows []string
		for start := first; start < last; start += perRow {
			var cells []string
			for i := start; i < min(start+perRow, last); i++ {
				cells = append(cells, m.templateThumb(i, tpls[i], thumbW, thumbH), "  ")
			}
			tplRows = append(tplRows, joinH(cells...))
		}
		section(wmSecTemplates, uiText("wm_templates", nil, "Templates"), strings.Join(tplRows, "\n"))
	}

	// Grid editor.
	col := m.grid.Columns[min(max(m.wmCol, 0), len(m.grid.Columns)-1)]
	info := []string{
		lipgloss.NewStyle().Bold(true).Render(m.grid.Name),
		mutedText(gridSummary(m.grid)),
		mutedText(uiText("wm_column_info", map[string]any{"Col": m.wmCol + 1, "Weight": col.Weight, "Rows": col.Rows},
			"column "+strconv.Itoa(m.wmCol+1)+": width "+strconv.Itoa(col.Weight)+", "+strconv.Itoa(col.Rows)+" panes")),
	}
	if m.currentLayout() != layoutGrid {
		info = append(info, mutedText(uiText("wm_grid_inactive", nil, "Enter applies the grid")))
	}
	if collapsed(wmSecGrid) {
		section(wmSecGrid, uiText("wm_customize", nil, "Customize"), info[0]+"  "+info[1])
	} else {
		hi := -1
		if m.wmSection == wmSecGrid {
			hi = m.wmCol
		}
		preview := gridThumb(m.grid, 30, max(thumbH+1, len(info)), hi, lipgloss.NewStyle().Foreground(colText))
		section(wmSecGrid, uiText("wm_customize", nil, "Customize"), joinH(preview, "   ", strings.Join(info, "\n")))
	}

	// Pane cards.
	if collapsed(wmSecPanes) {
		section(wmSecPanes, uiText("wm_panes", nil, "Panes"),
			mutedText(uiText("wm_panes_summary", map[string]any{"Count": len(m.panes)}, strconv.Itoa(len(m.panes))+" panes")))
	} else {
		cardW := 18
		perRow = max(1, (bodyW+1)/(cardW+1))
		var cardRows []string
		for start := 0; start < len(m.panes); start += perRow {
			var cards []string
			for i := start; i < min(start+perRow, len(m.panes)); i++ {
				if i > start {
					cards = append(cards, " ")
				}
				cards = append(cards, m.paneCard(i, m.panes[i], cardW))
			}
			cardRows = append(cardRows, joinH(cards...))
		}
		section(wmSecPanes, uiText("wm_panes", nil, "Panes"), strings.Join(cardRows, "\n"))
	}

	rows = append(rows, m.wmHints(inner))
	frame := modalFrame(w)
	if level > 0 {
		frame = frame.Padding(0, 2)
	}
	return frame.Render(strings.Join(rows, "\n"))
}

func (m model) templateThumb(i int, t config.GridLayout, w, h int) string {
	selected := i == m.wmTplSel && m.wmSection == wmSecTemplates
	color := lipgloss.NewStyle().Foreground(colMuted)
	if sameGrid(t, m.grid) && m.currentLayout() == layoutGrid {
		color = lipgloss.NewStyle().Foreground(colText)
	}
	hiCol := -1
	if selected {
		color = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	}
	name := ansi.Truncate(t.Name, w, "…")
	if !isPresetIndex(i) {
		name = ansi.Truncate("★ "+t.Name, w, "…")
	}
	nameLine := lipgloss.NewStyle().Width(w).Foreground(colMuted).Render(name)
	if selected {
		nameLine = lipgloss.NewStyle().Width(w).Background(colHighlight).Foreground(colHighlightText).Bold(true).Render(name)
	}
	return gridThumb(t, w, h, hiCol, color) + "\n" + nameLine
}

// wmHints shows the keys of the focused section.
func (m model) wmHints(w int) string {
	common := []string{"Tab", uiText("wm_k_section", nil, "next section"), "S", uiText("wm_k_save", nil, "save template"), "Esc", uiText("k_close", nil, "close")}
	var keys []string
	switch m.wmSection {
	case wmSecLayout:
		keys = []string{"←→", uiText("wm_k_layout", nil, "layout"), "+/−", uiText("wm_k_per_screen", nil, "per screen")}
	case wmSecTemplates:
		keys = []string{"←→", uiText("wm_k_select", nil, "select"), "Enter", uiText("wm_k_apply", nil, "apply"), "Backspace", uiText("wm_k_delete_template", nil, "delete saved")}
	case wmSecGrid:
		keys = []string{"←→", uiText("wm_k_column", nil, "column"), "↓/↑", uiText("wm_k_rows", nil, "more/fewer panes"), "[ ]", uiText("wm_k_width", nil, "width"),
			"Ins", uiText("wm_k_add_column", nil, "add column"), "Backspace", uiText("wm_k_remove_column", nil, "remove column")}
	default:
		keys = []string{"←→", uiText("wm_k_select", nil, "select"), "Ins", uiText("wm_k_add", nil, "add pane"), "Backspace", uiText("wm_k_remove", nil, "remove"),
			"I", uiText("wm_k_info", nil, "info ⇄ navigator"), "Enter", uiText("wm_k_focus", nil, "focus")}
	}
	return keyHints(w, append(keys, common...)...)
}
