package app

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Single-line text fields. A field shows the part of its text around the caret, so what is
// being typed is visible however long the text is; drawing it and finding the character
// under a click share the same arithmetic.

// inputField is one field w cells wide, including a space at both ends.
type inputField struct {
	Value  string
	Cursor int // in characters
	Anchor int // where a selection starts, or -1
	Caret  string
	Width  int
}

// field is an input field with the model's caret.
func (m model) field(value string, cursor, anchor, w int) inputField {
	return inputField{Value: value, Cursor: cursor, Anchor: anchor, Caret: m.caretGlyph(), Width: w}
}

// promptField is the field of the open dialog. Secret input is masked and never shows the
// selection.
func (m model) promptField(w int) inputField {
	if m.promptSecret {
		n := len([]rune(m.prompts.Input))
		return m.field(strings.Repeat("•", n), n, -1, w)
	}
	return m.field(m.prompts.Input, m.prompts.Cursor, m.promptSelAnchor, w)
}

// runeCells is the drawn form of one character: control characters, which a file name may
// hold, are made visible.
func runeCells(r rune) (string, int) {
	s := safeName(string(r))
	return s, cellWidth(s)
}

func (f inputField) room() int { return max(1, f.Width-2) }

// first is the first character shown: 0, or as far right as the caret needs. One cell is
// taken by the "…" that stands for the hidden start.
func (f inputField) first(r []rune) int {
	c := min(max(f.Cursor, 0), len(r))
	used := max(1, cellWidth(f.Caret))
	if c < len(r) {
		used++ // for the "…" that may replace the text after it
	}
	for i := c - 1; i >= 0; i-- {
		_, w := runeCells(r[i])
		mark := 1
		if i == 0 {
			mark = 0
		}
		if used+w+mark > f.room() {
			return i + 1
		}
		used += w
	}
	return 0
}

// View draws the field on its filled background.
func (f inputField) View() string {
	r := []rune(f.Value)
	c := min(max(f.Cursor, 0), len(r))
	selStart, selEnd, hasSel := selectionRange(f.Value, c, f.Anchor)
	highlight := lipgloss.NewStyle().Reverse(true)
	var b strings.Builder
	first := f.first(r)
	if first > 0 {
		b.WriteString("…")
	}
	for i := first; i <= len(r); i++ {
		if i == c {
			b.WriteString(f.Caret)
		}
		if i == len(r) {
			break
		}
		s, _ := runeCells(r[i])
		if hasSel && i >= selStart && i < selEnd {
			s = highlight.Render(s)
		}
		b.WriteString(s)
	}
	return lipgloss.NewStyle().Background(colButton).Foreground(colButtonText).
		Render(" " + fitLine(b.String(), f.room()) + " ")
}

// At is the character at cell x, counted from the first cell of the text.
func (f inputField) At(x int) int {
	r := []rune(f.Value)
	first := f.first(r)
	col := 0
	if first > 0 {
		col = 1
	}
	for i := first; i < len(r); i++ {
		if i == f.Cursor {
			col += cellWidth(f.Caret)
		}
		_, w := runeCells(r[i])
		col += w
		if x < col {
			return i
		}
	}
	return len(r)
}
