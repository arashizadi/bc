package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Dialogs are drawn over the panes, centered between the header and the function keys, and
// cast a shadow on what they cover. A dialog asks dialogRoom how many list rows it may
// show, so its borders and key hints stay on screen at any terminal size.

// dialogPad is the number of blank lines inside a dialog's border; short terminals go
// without them.
func (m model) dialogPad() int {
	if m.height < 30 {
		return 0
	}
	return 1
}

// dialogFrame is the frame shared by dialogs; w is the total width including the border.
func (m model) dialogFrame(w int) frame { return modalFrame(w).Padding(m.dialogPad(), 2) }

// dialogRoom is how many rows of a list fit in a dialog whose other rows number `fixed`,
// at most `want`.
func (m model) dialogRoom(fixed, want int) int {
	return max(1, min(want, m.height-1-2-2*m.dialogPad()-fixed))
}

// modalWidth is the width of a dialog that leaves `margin` columns free, within [lo, hi]
// and never wider than the terminal.
func (m model) modalWidth(lo, margin, hi int) int {
	return max(20, min(m.width, max(lo, min(m.width-margin, hi))))
}

// splitLines is strings.Split on line breaks, for composing dialogs line by line.
func splitLines(s string) []string { return strings.Split(s, "\n") }

// rightText puts s at the right end of a w-cell line, after left.
func rightText(left, s string, w int) string {
	sw := cellWidth(s)
	left = ansi.Truncate(left, max(0, w-sw-1), "…")
	return left + strings.Repeat(" ", max(0, w-sw-cellWidth(left))) + s
}

// overlayCentered draws foreground over the middle of background.
func overlayCentered(background, foreground string) string {
	return overlayDialog(background, foreground, false)
}

const shadowW = 2 // terminal cells are about twice as tall as wide: 2 columns, 1 row

// overlayDialog draws foreground over the middle of background, optionally with a shadow
// to the right of and below it. The result has the background's height.
func overlayDialog(background, foreground string, shadow bool) string {
	bg, fg := splitLines(background), splitLines(foreground)
	bgW, fgW := 0, 0
	for _, l := range bg {
		bgW = max(bgW, cellWidth(l))
	}
	fgWs := make([]int, len(fg))
	for i, l := range fg {
		fgWs[i] = cellWidth(l)
		fgW = max(fgW, fgWs[i])
	}
	canvasW := max(bgW, fgW)
	x, y := overlayOrigin(canvasW, len(bg), fgW, len(fg))

	text := colMuted
	if colShadow == colMuted { // the terminal theme has few grays
		text = colText
	}
	on, off := sgr(lipgloss.NewStyle().Background(colShadow).Foreground(text))
	for i := range len(fg) + 1 {
		row := y + i
		if row >= len(bg) || (i == len(fg) && !shadow) {
			break
		}
		line := bg[row]
		if w := cellWidth(line); w < canvasW {
			line += strings.Repeat(" ", canvasW-w)
		}
		out := make([]byte, 0, len(line)+128)
		cut := cellCutter{s: line}
		if i == len(fg) { // the row below the dialog
			from, to := min(x+shadowW, canvasW), min(x+fgW+shadowW, canvasW)
			out = cut.take(out, from, true)
			out = append(cut.take(append(out, on...), to-from, false), off...)
			bg[row] = string(cut.take(out, canvasW-to, true))
			break
		}
		out = append(cut.take(out, x, true), fg[i]...)
		cut.skip(fgWs[i])
		end := x + fgWs[i]
		if to := min(end+shadowW, canvasW); shadow && i > 0 && to > end {
			out = append(cut.take(append(out, on...), to-end, false), off...)
			end = to
		}
		bg[row] = string(cut.take(out, canvasW-end, true))
	}
	return strings.Join(bg, "\n")
}

// cellCutter hands out a styled line piece by piece, in one pass.
type cellCutter struct {
	s    string
	open string // escape sequences in force at the current position
	owed int    // cells left of a wide character that the last piece ended in
}

func (c *cellCutter) skip(n int) { c.next(nil, n, false, false) }

// take appends the next n cells to out, with their styles (and a reset) or as plain text.
// Of a wide character cut in half, each half becomes a space.
func (c *cellCutter) take(out []byte, n int, styled bool) []byte {
	return c.next(out, n, styled, true)
}

func (c *cellCutter) next(out []byte, n int, styled, write bool) []byte {
	if n <= 0 {
		return out
	}
	blank := func(k int) {
		for range k {
			if write {
				out = append(out, ' ')
			}
		}
	}
	used := styled && c.open != ""
	if used {
		out = append(out, c.open...)
	}
	k := min(c.owed, n)
	c.owed -= k
	n -= k
	blank(k)
	i := 0
	for i < len(c.s) && n > 0 {
		b := c.s[i]
		size, w := 1, 0
		switch {
		case b == 0x1b:
			size = skipEscape(c.s, i) + 1 - i
			esc := c.s[i : i+size]
			if esc == "\x1b[m" || esc == "\x1b[0m" {
				c.open = ""
			} else {
				c.open += esc
			}
			if styled {
				used = true
				out = append(out, esc...)
			}
			i += size
			continue
		case b < 0x80 && (i+1 == len(c.s) || c.s[i+1] < 0x80):
			if b >= 0x20 && b != 0x7f {
				w = 1
			}
		default:
			cluster, cw := ansi.FirstGraphemeCluster(c.s[i:], ansi.GraphemeWidth)
			size, w = max(1, len(cluster)), cw
		}
		if w > n {
			blank(n)
			c.owed, w = w-n, n
		} else if write {
			out = append(out, c.s[i:i+size]...)
		}
		n -= w
		i += size
	}
	c.s = c.s[i:]
	if used {
		out = append(out, "\x1b[m"...)
	}
	return out
}

// overlayOrigin is the top-left cell of a w×h dialog centered on a canvas.
func overlayOrigin(canvasW, canvasH, w, h int) (x, y int) {
	return max(0, (canvasW-w)/2), max(0, (canvasH-h)/2)
}

// dialogOrigin is where overlayDialog draws a dialog; mouse clicks are mapped with it.
func (m model) dialogOrigin(view string) (x, y int) {
	w := lipgloss.Width(view)
	return overlayOrigin(max(m.width, w), m.height-1, w, strings.Count(view, "\n")+1)
}
