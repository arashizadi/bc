package app

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/charmbracelet/x/ansi"
)

// The header row has two halves: tabs on the left are buttons (click to switch), and the
// session stats on the right are plain text, so actions and information never look alike.

type tabSpan struct {
	start, end int // cell range [start, end) of the tab button
	tab        int
}

// renderHeader returns the header row and where each tab button was drawn.
func (m model) renderHeader() (string, []tabSpan) {
	brand := lipgloss.NewStyle().Bold(true).Foreground(colAccent).Render("bc")
	left := brand
	x := ansi.StringWidth(left)
	spans := make([]tabSpan, 0, len(m.navTabs.Items))
	chips := make([]string, len(m.navTabs.Items))
	for i, t := range m.navTabs.Items {
		chips[i] = buttonChip(safeName(t.Name), i == m.navTabs.Active)
	}
	// With more tabs than fit, the first ones give way so the active tab is always seen.
	from := 0
	if active := min(m.navTabs.Active, len(chips)-1); active > 0 {
		need := x
		for from = active; from >= 0; from-- {
			if need += 1 + ansi.StringWidth(chips[from]); need > m.width-2 {
				break
			}
		}
		from = min(from+1, active)
	}
	if from > 0 {
		left += mutedText("…")
		x++
	}
	for i := from; i < len(chips); i++ {
		chip := chips[i]
		w := ansi.StringWidth(chip)
		left += " " + chip
		spans = append(spans, tabSpan{start: x + 1, end: x + 1 + w, tab: i})
		x += 1 + w
	}
	stats := m.headerStats()
	gap := m.width - x - ansi.StringWidth(stats)
	if gap < 2 {
		// Narrow terminal: stats give way to the tabs, from their least important end.
		stats = ansi.Truncate(stats, max(0, m.width-x-2), "…")
		gap = max(1, m.width-x-ansi.StringWidth(stats))
	}
	line := left + strings.Repeat(" ", max(0, gap)) + stats
	return ansi.Truncate(line, max(1, m.width), "…"), spans
}

// headerStats is the right half of the header: label/value pairs in muted/text colors, the
// most important first. Only what differs from the everyday state is listed, so anything
// that shows up here deserves a look; sorting and selection show in the panes themselves.
func (m model) headerStats() string {
	label := lipgloss.NewStyle().Foreground(colMuted)
	value := lipgloss.NewStyle().Foreground(colText)
	warn := lipgloss.NewStyle().Foreground(colWarning).Bold(true)
	sep := label.Render(" · ")
	var parts []string
	add := func(l, v string, st lipgloss.Style) {
		parts = append(parts, label.Render(l+" ")+st.Render(v))
	}
	if m.blockingMode {
		add(uiText("hdr_blocking", nil, "blocking"), uiText("hdr_on", nil, "on"), warn)
	}
	if q := len(m.queue.Tasks) + len(m.shiftQueue.Tasks); q > 0 {
		add(uiText("hdr_queue", nil, "queue"), strconv.Itoa(q), warn)
	}
	if m.queuePolicy != ops.ConflictSkip {
		add(uiText("hdr_policy", nil, "existing files"), string(m.queuePolicy), warn)
	}
	if n := len(m.globalSelection); n > 0 {
		add(uiText("hdr_global", nil, "global selection"), strconv.Itoa(n), warn)
	}
	if f := strings.TrimSpace(m.globalFilter + " " + m.globalExtFilter); f != "" {
		add(uiText("hdr_filter", nil, "filter"), safeName(f), warn)
	}
	if b := m.gitHeader(); b != "" {
		add(uiText("hdr_git", nil, "git"), b, value)
	}
	if m.workspace != "" {
		add(uiText("hdr_workspace", nil, "workspace"), safeName(m.workspace), value)
	}
	if m.cfg.ShowHidden {
		add(uiText("hdr_hidden", nil, "hidden files"), uiText("hdr_on", nil, "on"), value)
	}
	if n := len(m.panes); n != 2 || m.currentLayout() != layoutDual {
		add(uiText("hdr_panes", nil, "panes"), strconv.Itoa(n)+" "+strings.ToLower(layoutLabel(m.currentLayout())), value)
	}
	if m.utilityVisible && len(m.utilityTabs) > 0 {
		add(uiText("hdr_utility", nil, "util"), m.utilityTabs[m.utilityIndex], value)
	}
	return strings.Join(parts, sep)
}

// headerTabAt returns the tab whose button is under (x, y) in the header row.
func (m model) headerTabAt(x, y int) (int, bool) {
	if y != 0 {
		return 0, false
	}
	_, spans := m.renderHeader()
	for _, s := range spans {
		if x >= s.start && x < s.end {
			return s.tab, true
		}
	}
	return 0, false
}
