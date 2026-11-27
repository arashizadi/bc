package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// Generic dialogs (text input, choices, menus) share one layout:
//
//	Title                                   accent, bold
//	───────────────────────────────────     rule
//	subtitle / details                      muted (parts of the title after " | ")
//
//	[ input field ]   or   [ Yes ]  [ No ]   or   ▸ highlighted menu row
//
//	 Enter  confirm    Esc  close           key caps with plain descriptions
//
// dialogLayout also records where each option is drawn so mouse clicks hit exactly the
// row or button that was rendered.

// optionHit is an option's clickable area relative to the dialog's top-left corner.
type optionHit struct {
	row, col0, col1 int
	idx             int
}

type dialogLayout struct {
	view  string
	hits  []optionHit
	input int // row of the input field (-1 when none), relative to the dialog
	inCol int // first column of the input text
}

// dialog frame geometry: border + vertical padding above the body, border + horizontal
// padding left of it.
const (
	dialogTop  = 2
	dialogLeft = 3
)

func (m model) dialogWidth() int {
	return max(48, min(m.width-8, 96))
}

// buttonsFit reports whether options read better as a row of buttons (Yes/No style).
func buttonsFit(opts []string, w int) bool {
	if len(opts) == 0 || len(opts) > 4 {
		return false
	}
	total := 0
	for _, o := range opts {
		if ansi.StringWidth(o) > 22 {
			return false
		}
		total += ansi.StringWidth(o) + 4
	}
	return total <= w
}

// maxMenuRows is how many menu options are shown at once; longer menus scroll.
func (m model) maxMenuRows() int {
	return max(4, min(16, m.height-14))
}

// fitDialogWidth sizes a dialog to its content: wide enough for the title, details, and
// options, never wider than dialogWidth.
func (m model) fitDialogWidth() int {
	maxW := m.dialogWidth()
	want := 44
	for part := range strings.SplitSeq(m.prompts.Title, " | ") {
		for line := range strings.SplitSeq(part, "\n") {
			want = max(want, ansi.StringWidth(line))
		}
	}
	if m.prompts.ConfirmMode {
		row := 0
		for _, o := range m.prompts.Options {
			want = max(want, ansi.StringWidth(o)+4)
			row += ansi.StringWidth(o) + 4
		}
		if buttonsFit(m.prompts.Options, maxW-6) {
			want = max(want, row)
		}
	} else {
		want = max(want, 56, ansi.StringWidth(m.prompts.Input)+4)
	}
	// Prefer keeping the key hints on one line.
	want = max(want, min(ansi.StringWidth(hintBar(m.dialogHint(), 1<<10)), maxW-6))
	return min(maxW, want+6)
}

func (m model) layoutDialog() dialogLayout {
	w := m.fitDialogWidth()
	inner := w - 6
	title, sub, _ := strings.Cut(safeBlock(m.prompts.Title), " | ")
	lines := []string{}
	add := func(s ...string) { lines = append(lines, s...) }
	// The first line is the title; further lines (item lists, details) are body text, each
	// clipped to the dialog, instead of the whole block being cut after its first lines.
	head, rest, multi := strings.Cut(title, "\n")
	add(strings.Split(modalTitle(head, inner), "\n")...)
	if multi {
		for l := range strings.SplitSeq(rest, "\n") {
			add(ansi.Truncate(l, inner, "…"))
		}
	}
	for part := range strings.SplitSeq(sub, " | ") {
		if part != "" {
			add(mutedText(ansi.Truncate(part, inner, "…")))
		}
	}
	add("")
	lay := dialogLayout{input: -1}

	switch {
	case m.prompts.ConfirmMode && buttonsFit(m.prompts.Options, inner):
		// Buttons are centered, like a classic dialog's button bar.
		chips := make([]string, len(m.prompts.Options))
		total := 0
		for i, o := range m.prompts.Options {
			chips[i] = buttonChip(" "+safeName(o)+" ", i == m.prompts.Selected)
			total += ansi.StringWidth(chips[i])
		}
		total += 3 * (len(chips) - 1)
		col := max(0, (inner-total)/2)
		row := strings.Repeat(" ", col)
		for i, chip := range chips {
			if i > 0 {
				row += "   "
				col += 3
			}
			cw := ansi.StringWidth(chip)
			lay.hits = append(lay.hits, optionHit{row: len(lines), col0: col, col1: col + cw, idx: i})
			row += chip
			col += cw
		}
		add(row)
	case m.prompts.ConfirmMode:
		n := len(m.prompts.Options)
		rows := m.maxMenuRows()
		start := 0
		if n > rows {
			start = min(max(0, m.prompts.Selected-rows/2), n-rows)
		}
		end := min(n, start+rows)
		if start > 0 {
			add(mutedText("   ↑ " + uiText("dlg_more", map[string]any{"Count": start}, "more")))
		}
		for i := start; i < end; i++ {
			lay.hits = append(lay.hits, optionHit{row: len(lines), col0: 0, col1: inner, idx: i})
			add(menuRow(safeName(m.prompts.Options[i]), i == m.prompts.Selected, inner))
		}
		if end < n {
			add(mutedText("   ↓ " + uiText("dlg_more", map[string]any{"Count": n - end}, "more")))
		}
	case m.prompts.Kind == prompt.KindPrefs:
		shadow := "[ ]"
		if m.shadowsOn() {
			shadow = "[x]"
		}
		add(strings.Split(renderUI("prompt_prefs", map[string]any{"Title": "", "Input": m.prompts.Input, "Checkbox": shadow}), "\n")...)
	default:
		lay.input = len(lines)
		lay.inCol = 1
		add(inputField(m.promptInputWithCaret(), inner))
	}
	add("")
	add(strings.Split(hintBar(m.dialogHint(), inner), "\n")...)

	frame := modalFrame(w)
	top := dialogTop
	extra := 4 // border and vertical padding
	if m.shadowsOn() {
		extra += 3
	}
	if len(lines)+extra > m.height-3 {
		// Short terminal: drop the vertical padding so the dialog still fits.
		frame = frame.Padding(0, 2)
		top = 1
	}
	lay.view = frame.Render(strings.Join(lines, "\n"))
	if m.shadowsOn() {
		lay.view = withShadow(lay.view)
		for i := range lay.hits {
			lay.hits[i].row++
			lay.hits[i].col0++
			lay.hits[i].col1++
		}
		if lay.input >= 0 {
			lay.input++
			lay.inCol++
		}
	}
	for i := range lay.hits {
		lay.hits[i].row += top
		lay.hits[i].col0 += dialogLeft
		lay.hits[i].col1 += dialogLeft
	}
	if lay.input >= 0 {
		lay.input += top
		lay.inCol += dialogLeft
	}
	return lay
}

// dialogHint is the key help shown at the bottom of a dialog.
func (m model) dialogHint() string {
	switch {
	case m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindConnections && m.connectionMode == "existing":
		return renderUI("hint_connections_existing", nil)
	case m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindCmdHistory:
		return renderUI("hint_cmd_history", nil)
	case m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindPick:
		return renderUI("hint_pick", nil)
	case m.prompts.ConfirmMode:
		return renderUI("hint_confirm", nil)
	case m.prompts.Kind == prompt.KindQuickCD:
		return renderUI("hint_quick_cd", nil)
	}
	return renderUI("hint_default", nil)
}

// inputField draws a text field: the value on a filled background across the width.
func inputField(value string, w int) string {
	value = ansi.Truncate(value, max(1, w-2), "…")
	pad := max(0, w-2-ansi.StringWidth(value))
	return lipgloss.NewStyle().Background(colButton).Foreground(colButtonText).
		Render(" " + value + strings.Repeat(" ", pad) + " ")
}

// dialogOrigin is where a dialog of the given size is drawn by overlayCentered.
func (m model) dialogOrigin(view string) (x, y int) {
	bgH := strings.Count(m.baseFrame(), "\n") + 1
	fgH := strings.Count(view, "\n") + 1
	fgW := lipgloss.Width(view)
	canvasW := max(m.width, fgW+2)
	canvasH := max(bgH, fgH+2)
	return (canvasW - fgW) / 2, (canvasH - fgH) / 2
}
