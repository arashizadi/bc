package app

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The preview window: the file's text (or rendered content) with its details below.

// previewWidth is the total width of the preview window.
func (m model) previewWidth() int { return m.modalWidth(68, 8, 132) }

// previewBodyWidth is the width of the preview window's text area.
func (m model) previewBodyWidth() int { return max(14, m.previewWidth()-6) }

func (m model) previewHint() string {
	hint := uiText("hint_preview", nil, "Enter: open read-only  Shift+Enter: open writable  ↑↓ PgUp PgDn: scroll  Esc: close")
	if m.previewIsText() {
		hint = uiText("hint_preview_text", nil, "↑↓ PgUp PgDn: scroll  Enter: close  Esc: close")
	}
	if m.previewRendered != nil {
		key := "hint_preview_markdown_source"
		if m.previewMode != previewMarkdown {
			key = "hint_preview_markdown_rendered"
		}
		hint = uiText(key, nil, "Tab: source") + "  " + hint
	}
	return hintBar(hint, m.previewBodyWidth())
}

// previewSplit shares the window between the text and the file details; when it is short,
// details give way to the text.
func (m model) previewSplit() (bodyRows, metaRows int) {
	fixed := 2 + 1 + 1 + 1 + strings.Count(m.previewHint(), "\n") + 1 // title, path, blanks, hints
	room := m.dialogRoom(fixed, 60)
	metaRows = len(m.previewMeta)
	if metaRows > 0 && room-metaRows-2 < 6 {
		metaRows = max(0, room-8)
	}
	bodyRows = room
	if metaRows > 0 {
		bodyRows -= metaRows + 2
	}
	return max(1, bodyRows), metaRows
}

// previewBodyRows is how many text rows the preview window shows.
func (m model) previewBodyRows() int {
	rows, _ := m.previewSplit()
	return rows
}

func (m model) renderFilePreviewModal() string {
	bodyW := m.previewBodyWidth()
	rows, metaRows := m.previewSplit()
	n := len(m.previewLines)
	scroll := min(max(m.previewScroll, 0), max(0, n-1))
	end := min(n, scroll+rows)
	lines := make([]string, 0, rows+10+metaRows)
	lines = append(lines, splitLines(modalTitle(m.prompts.Title, bodyW))...)
	pos := ""
	if n > rows {
		pos = mutedText(uiText("preview_position", map[string]any{"From": scroll + 1, "To": end, "Total": n},
			fmt.Sprintf("lines %d–%d of %d", scroll+1, end, n)))
	}
	lines = append(lines, rightText(mutedText(safeName(displayPath(m.previewPath))), pos, bodyW), "")
	if n == 0 {
		lines = append(lines, mutedText(uiText("preview_empty", nil, "(empty file)")))
	} else if m.previewMode != previewPlain {
		// Rendered Markdown and pictures have no source line numbers.
		for i := scroll; i < end; i++ {
			lines = append(lines, ansi.Truncate(m.previewLines[i], bodyW, "…"))
		}
	} else {
		// A line-number gutter makes long files easier to follow while scrolling.
		gw := len(strconv.Itoa(n))
		for i := scroll; i < end; i++ {
			num := sgrMuted.wrap(fmt.Sprintf("%*d │ ", gw, i+1))
			lines = append(lines, num+ansi.Truncate(m.previewLines[i], max(1, bodyW-gw-3), "…"))
		}
	}
	if metaRows > 0 {
		lines = append(lines, "", lipgloss.NewStyle().Bold(true).Foreground(colAccent).Render(uiText("preview_info_title", nil, "File Info")))
		labelW := 0
		for _, meta := range m.previewMeta[:metaRows] {
			if k, _, ok := strings.Cut(meta, ": "); ok && cellWidth(k) <= 20 {
				labelW = max(labelW, cellWidth(k))
			}
		}
		for _, meta := range m.previewMeta[:metaRows] {
			if k, v, ok := strings.Cut(meta, ": "); ok && cellWidth(k) <= labelW {
				meta = sgrMuted.wrap(fitLine(k, labelW)) + "  " + v
			}
			lines = append(lines, ansi.Truncate(meta, bodyW, "…"))
		}
	}
	lines = append(lines, "")
	lines = append(lines, splitLines(m.previewHint())...)
	return m.dialogFrame(m.previewWidth()).Render(strings.Join(lines, "\n"))
}
