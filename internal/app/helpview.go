package app

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The help window: a search field, the topics on the left, and the selected topic's text
// on the right, which scrolls on its own.

type helpLayout struct {
	view       string
	input      int // row of the search field
	inCol      int
	hits       []optionHit
	rows       int // visible text rows
	totalLines int
}

func (m model) layoutHelp() helpLayout {
	w := m.modalWidth(60, 6, 132)
	inner := w - 6
	leftW := min(34, max(20, inner*3/10))
	textW := max(10, inner-leftW-3)
	top := 1 + m.dialogPad()

	lines := splitLines(modalTitle(uiText("help_title", nil, "Help"), inner))
	label := uiText("help_search_label", nil, "Search")
	labelW := cellWidth(label) + 2
	lay := helpLayout{input: top + len(lines), inCol: dialogLeft + labelW + 1}
	lines = append(lines, sgrSorted.wrap(fitLine(label, labelW))+
		inputField(m.renderInputWithSelection(m.helpQuery, m.helpCursor, m.helpSelAnchor), inner-labelW), "")

	hint := splitLines(hintBar(uiText("help_hint", nil, "Type: search  ↑↓: topic  PgUp PgDn: scroll  Esc: close"), inner))
	lay.rows = m.dialogRoom(len(lines)+1+len(hint), 40)

	topics := m.filteredHelpTopics()
	sel := min(max(m.helpSelected, 0), max(0, len(topics)-1))
	var text []string
	if len(topics) > 0 {
		text = helpLines(topics[sel].Content, textW, m.helpQuery)
	}
	lay.totalLines = len(text)
	first := min(max(0, m.helpScroll), max(0, len(text)-lay.rows))
	topicTop := scrollStart(sel-lay.rows/2, sel, len(topics), lay.rows)
	sep := sgrMuted.wrap(" │ ")
	for i := range lay.rows {
		left := ""
		if t := topicTop + i; t < len(topics) {
			left = menuRow(topics[t].Title, t == sel, leftW)
			lay.hits = append(lay.hits, optionHit{row: top + len(lines), col0: dialogLeft, col1: dialogLeft + leftW, idx: t})
		} else if i == 0 {
			left = mutedText(uiText("help_no_topics", nil, "No topic matches"))
		}
		right := ""
		if first+i < len(text) {
			right = text[first+i]
		}
		lines = append(lines, fitLine(left, leftW)+sep+right)
	}
	lines = append(lines, "")
	if len(text) > lay.rows {
		pos := uiText("preview_position", map[string]any{"From": first + 1, "To": first + lay.rows, "Total": len(text)},
			fmt.Sprintf("lines %d–%d of %d", first+1, first+lay.rows, len(text)))
		lines[len(lines)-1] = rightText("", mutedText(pos), inner)
	}
	lines = append(lines, hint...)
	lay.view = m.dialogFrame(w).Render(strings.Join(lines, "\n"))
	return lay
}

func (m model) renderHelpOverlay() string { return m.layoutHelp().view }

// helpLines wraps a topic to w cells: headings and the keys that start a list item stand
// out, items keep a hanging indent, and text matching the search is highlighted.
func helpLines(content string, w int, query string) []string {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []string
	for line := range strings.SplitSeq(strings.TrimRight(content, "\r\n "), "\n") {
		line = strings.TrimRight(line, "\r ")
		body, item := strings.CutPrefix(line, "- ")
		if !item {
			if line != "" && !strings.HasPrefix(line, " ") && strings.HasSuffix(line, ":") {
				out = append(out, splitLines(headerStyle.Render(ansi.Truncate(strings.TrimSuffix(line, ":"), w, "…")))...)
				continue
			}
			for _, l := range splitLines(ansi.Wrap(line, w, "")) {
				out = append(out, markMatches(l, query))
			}
			continue
		}
		key, _, hasKey := strings.Cut(body, ": ")
		hasKey = hasKey && cellWidth(key) <= min(28, w-4)
		for i, l := range splitLines(ansi.Wrap(body, max(4, w-2), "")) {
			indent := "  "
			if i == 0 {
				indent = "• "
			}
			if rest, ok := strings.CutPrefix(l, key+":"); i == 0 && hasKey && ok && (query == "" || !strings.Contains(strings.ToLower(key), query)) {
				l = sgrSorted.wrap(key) + ":" + markMatches(rest, query)
			} else {
				l = markMatches(l, query)
			}
			out = append(out, indent+l)
		}
	}
	return out
}

// markMatches highlights every occurrence of the lower-case query in plain text.
func markMatches(s, query string) string {
	if query == "" {
		return s
	}
	low := strings.ToLower(s)
	if len(low) != len(s) || !strings.Contains(low, query) {
		return s // lower-casing changed the length, so positions would not match
	}
	var b strings.Builder
	for {
		i := strings.Index(low, query)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(sgrCursor.wrap(s[i : i+len(query)]))
		s, low = s[i+len(query):], low[i+len(query):]
	}
}

// syncHelpScroll starts a newly shown topic at its first match, or at the top.
func (m *model) syncHelpScroll() {
	if !m.helpVisible {
		return
	}
	id := ""
	topics := m.filteredHelpTopics()
	if len(topics) > 0 {
		id = topics[min(max(m.helpSelected, 0), len(topics)-1)].ID
	}
	key := id + "|" + m.helpQuery
	if key == m.helpShown {
		return
	}
	m.helpShown, m.helpScroll = key, 0
	q := strings.ToLower(strings.TrimSpace(m.helpQuery))
	if q == "" || len(topics) == 0 {
		return
	}
	w := m.modalWidth(60, 6, 132) - 6
	textW := max(10, w-min(34, max(20, w*3/10))-3)
	for i, l := range helpLines(topics[min(max(m.helpSelected, 0), len(topics)-1)].Content, textW, "") {
		if strings.Contains(strings.ToLower(ansi.Strip(l)), q) {
			m.helpScroll = max(0, i-2)
			return
		}
	}
}

// scrollHelp moves the topic's text by delta lines.
func (m *model) scrollHelp(delta int) {
	lay := m.layoutHelp()
	limit := max(0, lay.totalLines-lay.rows)
	m.helpScroll = min(max(0, min(m.helpScroll, limit)+delta), limit)
}

func (m *model) handleHelpMouse(x, y, clickCount int) {
	lay := m.layoutHelp()
	ox, oy := m.dialogOrigin(lay.view)
	x, y = x-ox, y-oy
	if y == lay.input {
		m.helpCursor = min(max(0, x-lay.inCol), len([]rune(m.helpQuery)))
		m.helpSelAnchor = -1
		switch clickCount {
		case 1:
		case 2:
			m.helpSelAnchor, m.helpCursor = wordRangeAt(m.helpQuery, m.helpCursor)
		default:
			m.helpSelAnchor, m.helpCursor = 0, len([]rune(m.helpQuery))
		}
		return
	}
	for _, h := range lay.hits {
		if y == h.row && x >= h.col0 && x < h.col1 {
			m.helpSelected = h.idx
			return
		}
	}
}
