package app

import (
	"fmt"
	"hash/maphash"
	"image/color"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/fs"
	"github.com/charmbracelet/x/ansi"
)

// Rendering primitives for the hot paths. Lip Gloss measures every line (Unicode grapheme
// segmentation) each time a style pads, borders, or joins it, so composing a frame from
// styled boxes measured the same text several times. These helpers measure each line
// once, use an ASCII fast path, and draw borders by concatenation.

// widthMemo caches the width of non-ASCII strings (icons, box drawing, CJK names). It is
// bounded and simply reset when full.
var widthMemo = struct {
	sync.Mutex
	m map[string]int
}{m: make(map[string]int, 1024)}

const widthMemoMax = 8192

// cellWidth is the display width of s in terminal cells, ignoring ANSI escape sequences.
// Same result as ansi.StringWidth; pure ASCII (by far the common case) is counted
// directly and other strings are memoized.
func cellWidth(s string) int {
	w := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch {
		case b == 0x1b:
			i = skipEscape(s, i)
		case b >= 0x80:
			return memoWidth(s)
		case b >= 0x20 && b != 0x7f:
			w++
		}
	}
	return w
}

// skipEscape returns the index of the last byte of the escape sequence starting at i.
func skipEscape(s string, i int) int {
	if i+1 >= len(s) {
		return i
	}
	switch s[i+1] {
	case '[': // CSI: parameters then a final byte in 0x40-0x7e
		for j := i + 2; j < len(s); j++ {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return j
			}
		}
	case ']': // OSC: until BEL or ST (ESC \)
		for j := i + 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 1
			}
		}
	default:
		return i + 1
	}
	return len(s) - 1
}

func memoWidth(s string) int {
	widthMemo.Lock()
	w, ok := widthMemo.m[s]
	widthMemo.Unlock()
	if ok {
		return w
	}
	w = ansi.StringWidth(s)
	widthMemo.Lock()
	if len(widthMemo.m) >= widthMemoMax {
		clear(widthMemo.m)
	}
	widthMemo.m[s] = w
	widthMemo.Unlock()
	return w
}

// fitLine truncates or pads s to exactly w cells.
func fitLine(s string, w int) string {
	sw := cellWidth(s)
	if sw > w {
		s = ansi.Truncate(s, w, "…")
		sw = cellWidth(s)
	}
	if sw < w {
		s += strings.Repeat(" ", w-sw)
	}
	return s
}

// sgr returns the escape sequences that style text with st (prefix and reset), so
// repeated pieces can be colored by concatenation instead of a Render per piece.
func sgr(st lipgloss.Style) (on, off string) {
	const probe = "\x00"
	r := st.Render(probe)
	i := strings.Index(r, probe)
	if i < 0 {
		return "", ""
	}
	return r[:i], r[i+len(probe):]
}

// boxSpec describes a box frame.
type boxSpec struct {
	border lipgloss.Border
	fg     color.Color // border color
	bg     color.Color // fill behind the content (nil: none)
	padX   int
	padY   int
	// Content lines [thumbFrom, thumbTo) show a scrollbar thumb on the right border.
	thumbFrom, thumbTo int
}

type boxEdges struct {
	top, bottom, left, right string
	thumb                    string
	bgOn, bgOff              string
}

var edgeCache = struct {
	sync.Mutex
	m map[string]boxEdges
}{m: map[string]boxEdges{}}

// edges renders the border pieces of a w-wide box once and reuses them. Theme changes
// produce different colors, hence different keys.
func (b boxSpec) edges(w int) boxEdges {
	key := fmt.Sprintf("%v|%v|%v|%v|%d", b.border, b.fg, b.bg, colText, w)
	edgeCache.Lock()
	e, ok := edgeCache.m[key]
	edgeCache.Unlock()
	if ok {
		return e
	}
	st := lipgloss.NewStyle().Foreground(b.fg)
	if b.bg != nil {
		st = st.Background(b.bg)
	}
	inner := max(0, w-2)
	e = boxEdges{
		top:    st.Render(b.border.TopLeft + strings.Repeat(b.border.Top, inner) + b.border.TopRight),
		bottom: st.Render(b.border.BottomLeft + strings.Repeat(b.border.Bottom, inner) + b.border.BottomRight),
		left:   st.Render(b.border.Left),
		right:  st.Render(b.border.Right),
		thumb:  st.Render("▐"),
	}
	if b.bg != nil {
		// The fill sets the theme's text color too: plain text inside would otherwise use the
		// terminal's own color, unreadable when it suits the opposite background.
		e.bgOn, e.bgOff = sgr(lipgloss.NewStyle().Background(b.bg).Foreground(colText))
	}
	edgeCache.Lock()
	if len(edgeCache.m) > 512 {
		clear(edgeCache.m)
	}
	edgeCache.m[key] = e
	edgeCache.Unlock()
	return e
}

// drawBox frames content in a box exactly w cells wide (like a Lip Gloss style with
// Border, Padding, and Width(w)). Lines wider than the content area are word-wrapped.
func drawBox(content string, w int, b boxSpec) string {
	inner := max(1, w-2-2*b.padX)
	e := b.edges(w)
	pad := strings.Repeat(" ", b.padX)
	blank := strings.Repeat(" ", inner)
	var out strings.Builder
	out.Grow(len(content) + (w+16)*8)
	out.WriteString(e.top)
	lineNo := 0
	row := func(line string) {
		out.WriteByte('\n')
		out.WriteString(e.left)
		out.WriteString(e.bgOn)
		out.WriteString(pad)
		if e.bgOn != "" && strings.Contains(line, "\x1b[") {
			// A full reset inside the line would also clear the fill; restore it at once.
			line = strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+e.bgOn)
			line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+e.bgOn)
		}
		out.WriteString(line)
		if e.bgOn != "" {
			// Inner styles end with a full reset; restore the fill for the padding.
			out.WriteString(e.bgOn)
		}
		out.WriteString(pad)
		out.WriteString(e.bgOff)
		if lineNo >= b.thumbFrom && lineNo < b.thumbTo {
			out.WriteString(e.thumb)
		} else {
			out.WriteString(e.right)
		}
		lineNo++
	}
	for range b.padY {
		row(blank)
	}
	for line := range strings.SplitSeq(content, "\n") {
		if cellWidth(line) > inner {
			for part := range strings.SplitSeq(ansi.Wrap(line, inner, ""), "\n") {
				row(fitLine(part, inner))
			}
			continue
		}
		row(fitLine(line, inner))
	}
	for range b.padY {
		row(blank)
	}
	out.WriteByte('\n')
	out.WriteString(e.bottom)
	return out.String()
}

// joinH places blocks side by side. Every line of a block must already have the block's
// width (true for drawBox output); shorter blocks are padded with blank lines.
func joinH(blocks ...string) string {
	split := make([][]string, len(blocks))
	widths := make([]int, len(blocks))
	h := 0
	for i, b := range blocks {
		split[i] = strings.Split(b, "\n")
		widths[i] = cellWidth(split[i][0])
		h = max(h, len(split[i]))
	}
	var out strings.Builder
	for y := range h {
		if y > 0 {
			out.WriteByte('\n')
		}
		for i, lines := range split {
			if y < len(lines) {
				out.WriteString(lines[y])
			} else {
				out.WriteString(strings.Repeat(" ", widths[i]))
			}
		}
	}
	return out.String()
}

// paneBox is the frame of a pane: rounded (dashed for info panes), focus-colored.
func paneBox(focused, info bool) boxSpec {
	b := boxSpec{border: lipgloss.RoundedBorder(), fg: colBorderUnfocused, padX: 1}
	if focused {
		b.fg = colBorderFocused
	}
	if info {
		b.border = infoBorder
	}
	return b
}

// renderCache holds rendered output that is expensive to rebuild and often unchanged.
// The model is copied on every update, so the cache is shared by pointer.
type renderCache struct {
	wmKey, wmView   string // Pane Manager
	monKey, monView string // monitor window
	fkKey, fkView   string // function-key footer
	baseKey         uint64 // panes, header, and status behind an open dialog
	baseView        string

	summaries map[*fs.Entry]paneSummary // folder totals per listing

	view      tea.View // last frame, reused for messages that change nothing visible
	viewValid bool
}

// cutCells returns the cells [from, to) of s, like ansi.Cut, with an ASCII fast path.
// Escape sequences before the cut are kept so the cut text keeps its style; a reset is
// appended when anything was styled, so styles never leak past the cut.
func cutCells(s string, from, to int) string {
	if from >= to {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(s), (to-from)*4+32))
	col, styled := 0, false
	for i := 0; i < len(s) && col < to; {
		c := s[i]
		if c == 0x1b {
			j := skipEscape(s, i) + 1
			b.WriteString(s[i:j])
			styled = true
			i = j
			continue
		}
		n, w := 1, 0
		switch {
		case c < 0x80 && (i+1 == len(s) || s[i+1] < 0x80):
			if c >= 0x20 && c != 0x7f {
				w = 1
			}
		default:
			// A non-ASCII cluster (or an ASCII letter followed by a combining mark).
			cluster, cw := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
			n, w = max(1, len(cluster)), cw
		}
		if col >= from && col+w <= to {
			b.WriteString(s[i : i+n])
		} else if col < from && col+w > from {
			// A wide character straddles the left edge: keep the cell count with spaces.
			b.WriteString(strings.Repeat(" ", min(col+w, to)-from))
		} else if col >= from && col < to && col+w > to {
			// ...or the right edge.
			b.WriteString(strings.Repeat(" ", to-col))
		}
		col += w
		i += n
	}
	if styled {
		b.WriteString("\x1b[m")
	}
	return b.String()
}

// colorLines styles every line of a multi-line block with st, by concatenation (Lip Gloss
// would measure and align each line of the block).
func colorLines(s string, st lipgloss.Style) string {
	on, off := sgr(st)
	if on == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = on + l + off
	}
	return strings.Join(lines, "\n")
}

// padBlock makes every line of s exactly w cells wide (wrapping longer lines), like
// lipgloss.NewStyle().Width(w).Render(s) without the per-style overhead.
func padBlock(s string, w int) string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if cellWidth(line) > w {
			for part := range strings.SplitSeq(ansi.Wrap(line, w, ""), "\n") {
				out = append(out, fitLine(part, w))
			}
			continue
		}
		out = append(out, fitLine(line, w))
	}
	return strings.Join(out, "\n")
}

// baseFrame is everything above the footer except overlays. While a dialog is open the
// panes behind it rarely change, so they are reused until something they show changes.
func (m model) baseFrame() string {
	if m.rc == nil || m.termFocus || !(m.prompts.Active() || m.helpVisible) {
		return m.renderBase()
	}
	key := m.baseFrameKey()
	if m.rc.baseView != "" && m.rc.baseKey == key {
		return m.rc.baseView
	}
	out := m.renderBase()
	m.rc.baseKey, m.rc.baseView = key, out
	return out
}

// frameSeed seeds the hash of baseFrameKey.
var frameSeed = maphash.MakeSeed()

// baseFrameKey is a hash of everything renderBase shows. Rows are hashed as they stand, not
// by the identity of the listing: sorting reorders a listing in place, and marks, sizes,
// and git states change without a new listing.
func (m model) baseFrameKey() uint64 {
	var h maphash.Hash
	h.SetSeed(frameSeed)
	str := func(ss ...string) {
		for _, s := range ss {
			maphash.WriteComparable(&h, s)
		}
	}
	num := func(ns ...int) {
		for _, n := range ns {
			maphash.WriteComparable(&h, n)
		}
	}
	flag := func(bs ...bool) {
		for _, b := range bs {
			maphash.WriteComparable(&h, b)
		}
	}
	header, _ := m.renderHeader()
	jumping := m.jumpBuffer != "" && time.Now().Before(m.jumpUntil)
	str(header, m.status, m.jobStatusLine(), m.jumpBuffer, string(m.currentLayout()), fmt.Sprint(gridSpec(m.grid)))
	num(int(themeGen), m.width, m.height, m.paneStart, m.activePane, m.prevPane, m.sortIndex, m.panesPerScreen, m.infoScroll)
	flag(jumping, m.cfg.SortAsc, m.renderIcons, m.showMonitorBar, m.utilityVisible)
	if m.showMonitorBar {
		str(m.monitorBarText())
	}
	if m.utilityVisible {
		str(m.utilitySummary())
	}
	for _, r := range m.paneRects() {
		p := &m.panes[r.idx]
		focused := m.paneFocused(r.idx)
		num(r.idx, r.x, r.y, r.w, r.rows, r.totalLines, len(p.Entries), p.Cursor)
		flag(focused, p.Loading)
		str(p.Path, p.Mode, p.Error, p.Filter, p.ExtFilter)
		if p.isInfo() {
			v := m.infoCache
			str(v.Path, v.Title, v.Note)
			str(v.Body...)
			for _, kv := range v.Meta {
				str(kv[0], kv[1])
			}
			continue
		}
		free, known := m.freeSpaceOf(p.Path)
		maphash.WriteComparable(&h, m.summaryOf(*p))
		num(int(free))
		flag(known)
		if len(p.LocalSelection) > 0 {
			str(m.selectionSummary(*p))
		}
		shown := m.jumpMatches(*p, focused)
		n := rowCount(*p, shown)
		start := scrollStart(p.Top, cursorRow(p.Cursor, shown), n, r.rows)
		num(start, n)
		for i := start; i < min(n, start+r.rows); i++ {
			e := &p.Entries[i]
			if shown != nil {
				e = &p.Entries[shown[i]]
			}
			mark, _, _ := m.rowMark(p, e.Path)
			str(e.Path, mark, m.dirSizeLabel(e.Path), m.gitMark(e.Path, e.IsDir))
			num(int(e.Size), int(e.ModTime.UnixNano()))
			flag(e.IsDir, e.CloudOnly)
			if it, ok := m.kubeItems[e.Path]; ok {
				str(it.Status, fmt.Sprint(it.Meta))
				flag(it.Warn)
			}
		}
	}
	return h.Sum64()
}
