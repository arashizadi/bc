package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The window manager arranges panes: how many there are, which one is the info (peek)
// pane, the layout, and how many panes the accordion shows per screen. At least two
// panes always exist, at least one of them a navigator, and at most one is an info pane.

// addPane inserts a navigator after pane i, starting in the same folder.
func (m *model) addPane(after int) bool {
	if len(m.panes) >= maxPanes {
		m.status = uiText("wm_max_panes", map[string]any{"Max": maxPanes}, "Pane limit reached")
		return false
	}
	after = min(max(after, 0), len(m.panes)-1)
	src := m.panes[after]
	if src.isInfo() {
		src = m.panes[m.infoSourceIndex()]
	}
	np := newPane(src.Path)
	at := after + 1
	m.panes = slices.Insert(m.panes, at, np)
	m.loadPane(&m.panes[at])
	if m.activePane >= at {
		m.activePane++
	}
	if m.prevPane >= at {
		m.prevPane++
	}
	m.focusPane(at)
	m.status = uiText("wm_added", map[string]any{"Count": len(m.panes)}, "Pane added")
	return true
}

// removePane closes pane i unless that would leave fewer than two panes or no navigator.
func (m *model) removePane(i int) bool {
	if i < 0 || i >= len(m.panes) {
		return false
	}
	if len(m.panes) <= minPanes {
		m.status = uiText("wm_min_panes", map[string]any{"Min": minPanes}, "At least two panes stay open")
		return false
	}
	if !m.panes[i].isInfo() && m.navPaneCount() <= 1 {
		m.status = uiText("wm_last_navigator", nil, "The last navigator cannot be removed")
		return false
	}
	m.panes = slices.Delete(m.panes, i, i+1)
	fix := func(p int) int {
		switch {
		case p > i:
			return p - 1
		case p == i:
			return min(i, len(m.panes)-1)
		}
		return p
	}
	m.activePane = fix(m.activePane)
	m.prevPane = fix(m.prevPane)
	if m.prevPane == m.activePane || m.panes[m.prevPane].isInfo() {
		m.prevPane = m.firstNavPane()
		for j := range m.panes {
			if j != m.activePane && !m.panes[j].isInfo() {
				m.prevPane = j
				break
			}
		}
	}
	m.ensurePaneVisible()
	m.syncCurrentPathsToTab()
	m.status = uiText("wm_removed", map[string]any{"Count": len(m.panes)}, "Pane removed")
	return true
}

// toggleInfoPane switches pane i between navigator and info. Only one info pane exists:
// making another pane the info pane turns the previous one back into a navigator.
func (m *model) toggleInfoPane(i int) {
	if i < 0 || i >= len(m.panes) {
		return
	}
	p := &m.panes[i]
	if p.isInfo() {
		p.Mode = paneModeNav
		m.loadPane(p)
		m.status = uiText("wm_navigator", map[string]any{"Pane": i + 1}, "Pane is a navigator")
		return
	}
	if m.navPaneCount() <= 1 {
		m.status = uiText("wm_need_navigator", nil, "At least one navigator is needed")
		return
	}
	for j := range m.panes {
		if m.panes[j].isInfo() {
			m.panes[j].Mode = paneModeNav
			m.loadPane(&m.panes[j])
		}
	}
	if m.activePane == i {
		// Focus stays here; the info pane mirrors the navigator that was focused before.
		if m.prevPane == i {
			m.prevPane = m.firstNavPane()
		}
	} else if m.prevPane == i {
		m.prevPane = m.activePane
	}
	p.Mode = paneModeInfo
	if m.prevPane == i || m.panes[m.prevPane].isInfo() {
		for j := range m.panes {
			if j != i && !m.panes[j].isInfo() {
				m.prevPane = j
				break
			}
		}
	}
	m.status = uiText("wm_info", map[string]any{"Pane": i + 1}, "Pane shows file info")
}

// setPaneCount adds panes at the end or removes them from the end.
func (m *model) setPaneCount(n int) {
	n = min(max(n, minPanes), maxPanes)
	for len(m.panes) < n {
		if !m.addPane(len(m.panes) - 1) {
			break
		}
	}
	for len(m.panes) > n {
		i := len(m.panes) - 1
		// Keep the last navigator; remove another pane instead.
		if !m.panes[i].isInfo() && m.navPaneCount() <= 1 {
			i--
		}
		if !m.removePane(i) {
			break
		}
	}
}

func (m model) paneCard(i int, p pane, w int) string {
	kind := uiText("wm_navigator_label", nil, "Navigator")
	if p.isInfo() {
		kind = uiText("wm_info_label", nil, "Info")
	}
	name := displayPath(p.Path)
	if base := filepath.Base(p.Path); p.Path != myComputerPath && !strings.HasPrefix(p.Path, "ssh://") && !strings.HasPrefix(p.Path, kubeScheme) && base != "" {
		name = base
	}
	if p.isInfo() {
		name = uiText("wm_info_peek", nil, "peeks at the cursor")
	}
	tag := strconv.Itoa(i + 1)
	if i == m.activePane {
		tag += " ●"
	}
	title := lipgloss.NewStyle().Bold(true)
	text := lipgloss.NewStyle()
	spec := boxSpec{border: lipgloss.RoundedBorder(), fg: colBorderUnfocused, padX: 1}
	if p.isInfo() {
		spec.border = infoBorder
	}
	if i == m.wmSel {
		spec.fg = colAccent
		title = title.Foreground(colAccent)
		text = text.Foreground(colAccent)
	}
	body := title.Render(tag+" "+kind) + "\n" + text.Render(ansi.Truncate(name, w-4, "…"))
	return drawBox(body, w, spec)
}

// toggleQuickInfo turns the info pane off, or turns the copy-target pane into one: with
// two panes this is "peek at the file under the cursor in the other pane".
func (m *model) toggleQuickInfo() {
	for i := range m.panes {
		if m.panes[i].isInfo() {
			m.toggleInfoPane(i)
			return
		}
	}
	target := m.otherPane()
	for i := range m.panes {
		if &m.panes[i] == target && i != m.activeNavIndex() {
			m.toggleInfoPane(i)
			return
		}
	}
	m.status = uiText("wm_need_navigator", nil, "At least one navigator is needed")
}
