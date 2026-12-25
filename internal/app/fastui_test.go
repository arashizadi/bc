package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCellWidth_MatchesAnsiStringWidth(t *testing.T) {
	samples := []string{
		"", "plain ascii", "\x1b[1;38;5;14mbold\x1b[m tail", "📁 docs/", "🐹 main.go", "C: › Users › arash",
		"日本語のファイル.txt", "e\u0301 combining", "tab\tand\x7fdel", "\x1b]8;;http://x\x07link\x1b]8;;\x07",
		"╭──╮│┆╌", "⇧ ^ F1", "👩‍💻 zwj", lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Render("styled ✓"),
	}
	for _, s := range samples {
		if got, want := cellWidth(s), ansi.StringWidth(s); got != want {
			t.Errorf("cellWidth(%q) = %d, want %d", s, got, want)
		}
	}
}

// drawBox must look exactly like the Lip Gloss style it replaces.
func TestDrawBox_MatchesLipgloss(t *testing.T) {
	content := "title line\n📁 icon row\n" + lipgloss.NewStyle().Bold(true).Render("bold") + " text\n" +
		strings.Repeat("long words wrap ", 8)
	for _, w := range []int{24, 40, 73} {
		want := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1).Width(w).Render(content)
		got := drawBox(content, w, boxSpec{border: lipgloss.RoundedBorder(), padX: 1})
		if ansi.Strip(got) != ansi.Strip(want) {
			t.Fatalf("width %d:\n got:\n%s\nwant:\n%s", w, ansi.Strip(got), ansi.Strip(want))
		}
		for _, l := range strings.Split(got, "\n") {
			if cellWidth(l) != w {
				t.Fatalf("width %d: line %q is %d wide", w, ansi.Strip(l), cellWidth(l))
			}
		}
	}
	// Padding rows like Padding(1, 2).
	want := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2).Width(30).Render("x")
	got := drawBox("x", 30, boxSpec{border: lipgloss.RoundedBorder(), padX: 2, padY: 1})
	if ansi.Strip(got) != ansi.Strip(want) {
		t.Fatalf("padded:\n%s\nwant\n%s", ansi.Strip(got), ansi.Strip(want))
	}
}

func TestJoinH_MatchesLipgloss(t *testing.T) {
	a := drawBox("a\nb\nc", 10, boxSpec{border: lipgloss.RoundedBorder(), padX: 1})
	b := drawBox("x", 14, boxSpec{border: lipgloss.NormalBorder(), padX: 1})
	want := lipgloss.JoinHorizontal(lipgloss.Top, a, "  ", b)
	if got := joinH(a, "  ", b); ansi.Strip(got) != ansi.Strip(want) {
		t.Fatalf("got:\n%s\nwant:\n%s", ansi.Strip(got), ansi.Strip(want))
	}
}

// The Pane Manager picks its density from a computed height; it must match what renders.
func TestPaneManager_HeightEstimateMatchesRender(t *testing.T) {
	for _, size := range [][2]int{{100, 26}, {130, 34}, {200, 50}} {
		m := openPaneManager(t, paneFixture(t, size[0], size[1]))
		for _, panes := range []int{2, 5, 8} {
			m.setPaneCount(panes)
			for sec := range wmSections {
				m.wmSection = sec
				for level := range 4 {
					got := strings.Count(m.renderWindowManagerAt(level), "\n") + 1
					if est := m.wmHeightAt(level); est != got {
						t.Fatalf("%dx%d panes=%d sec=%d level=%d: estimate %d, rendered %d", size[0], size[1], panes, sec, level, est, got)
					}
				}
			}
		}
	}
}

// A key release that changes nothing reuses the previous frame; anything else redraws.
func TestView_ReusesFrameOnlyForNoopReleases(t *testing.T) {
	m := paneFixture(t, 120, 30)
	first := m.View()
	next, _ := m.Update(teaKeyRelease('x'))
	m = next.(model)
	if !m.reuseFrame || m.View().Content != first.Content {
		t.Fatal("plain key release should reuse the frame")
	}
	next, _ = m.Update(teaKeyPress('x'))
	m = next.(model)
	if m.reuseFrame {
		t.Fatal("key presses must redraw")
	}
}

func teaKeyRelease(r rune) tea.KeyReleaseMsg { return tea.KeyReleaseMsg{Code: r, Text: string(r)} }
func teaKeyPress(r rune) tea.KeyPressMsg     { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func TestMonitorLoop_SingleChainSingleSample(t *testing.T) {
	m := paneFixture(t, 120, 30)
	m.cfg.Connections = nil
	m.openMonitorModal()
	gen := m.monitorGen
	if !m.monitorSampling {
		t.Fatal("opening the monitor starts a sample")
	}
	// Reopening replaces the loop: ticks of the old chain stop.
	m.openMonitorModal()
	if m.monitorGen == gen {
		t.Fatal("a new loop gets a new generation")
	}
	if cmd := m.handleMonitorTick(monitorTickMsg{gen: gen}); cmd != nil {
		t.Fatal("stale chain must stop")
	}
	// While a sample is running, ticks do not start another one.
	if cmd := m.requestMonitorSample(); cmd != nil {
		t.Fatal("sample already in flight")
	}
	next, _ := m.Update(monitorSampleMsg{Full: true})
	m = next.(model)
	if m.monitorSampling {
		t.Fatal("finished sample clears the flag")
	}
	// Connection and GPU probes are throttled; CPU/memory samples are not.
	m.requestMonitorSample()
	m.monitorSampling = false
	if !m.lastConnProbe.IsZero() && time.Since(m.lastConnProbe) > connProbeEvery {
		t.Fatal("conn probe time should be recent")
	}
	before := m.lastConnProbe
	m.requestMonitorSample()
	if m.lastConnProbe != before {
		t.Fatal("connection probes run at most every 5 s")
	}
	// Closing the monitor ends the loop.
	m.prompts.Close()
	m.showMonitorBar = false
	if cmd := m.handleMonitorTick(monitorTickMsg{gen: m.monitorGen}); cmd != nil {
		t.Fatal("no monitor visible: the loop stops")
	}
}

// refCut cuts [from, to) cell by cell: every grapheme sits at its column, and a wide
// character only partly inside the range becomes spaces, so columns never shift.
func refCut(s string, from, to int) string {
	plain := ansi.Strip(s)
	var b strings.Builder
	col := 0
	for len(plain) > 0 {
		cluster, w := ansi.FirstGraphemeCluster(plain, ansi.GraphemeWidth)
		plain = plain[len(cluster):]
		for c := col; c < col+w; c++ {
			if c < from || c >= to {
				continue
			}
			if col >= from && col+w <= to {
				if c == col {
					b.WriteString(cluster)
				}
			} else {
				b.WriteByte(' ')
			}
		}
		col += w
	}
	return b.String()
}

func TestCutCells_ExactColumns(t *testing.T) {
	styled := lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Render("blue") + " plain " +
		lipgloss.NewStyle().Reverse(true).Render("rev")
	samples := []string{
		"plain ascii line of text", "│ 📁 docs/      ││ 🐹 main.go │", "日本語のファイル名.txt", styled,
		"étude café", "👩‍💻 dev ⇧ ^ F1", "╭──────╮",
	}
	for _, s := range samples {
		w := ansi.StringWidth(s)
		for from := 0; from <= w; from++ {
			for to := from; to <= w; to++ {
				if got, want := ansi.Strip(cutCells(s, from, to)), refCut(s, from, to); got != want {
					t.Fatalf("cutCells(%q, %d, %d) = %q, want %q", s, from, to, got, want)
				}
			}
		}
	}
	// Styles before the cut carry into it, and never leak past it.
	if got := cutCells(styled, 1, 3); !strings.HasPrefix(got, "\x1b[") || !strings.HasSuffix(got, "\x1b[m") {
		t.Fatalf("style handling: %q", got)
	}
}

func TestPadBlockAndColorLines_MatchLipgloss(t *testing.T) {
	block := "short\n" + strings.Repeat("a long line that must wrap ", 4) + "\n📁 icon\n"
	for _, w := range []int{12, 30, 60} {
		want := lipgloss.NewStyle().Width(w).Render(block)
		if got := padBlock(block, w); ansi.Strip(got) != ansi.Strip(want) {
			t.Fatalf("width %d:\n%q\nwant\n%q", w, ansi.Strip(got), ansi.Strip(want))
		}
	}
	st := lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	graph := " 4 ┤ ╭╮\n 2 ┼─╯╰"
	got := colorLines(graph, st)
	if ansi.Strip(got) != graph || strings.Count(got, "\x1b[") < 4 {
		t.Fatalf("colorLines: %q", got)
	}
}

// Whatever changes while a dialog is open, the frame behind it equals a fresh one.
func TestBaseFrame_NeverStale(t *testing.T) {
	m, root := paneModel(t, 60, 140, 30)
	writeFile(t, filepath.Join(root, "sub", "x"), "x")
	m.reloadKeepingCursor(&m.panes[0])
	m.openPrefsMenuAt(0)
	p := &m.panes[0]
	file, sub := p.Entries[5].Path, filepath.Join(root, "sub")
	for _, c := range []struct {
		name   string
		change func()
	}{
		{"sort direction", func() { m.cfg.SortAsc = !m.cfg.SortAsc }},
		{"sorted in place", func() { m.resortPanes() }},
		{"scrolled", func() { p.Cursor, p.Top = 30, 20 }},
		{"back to top", func() { p.Cursor, p.Top = 3, 0 }},
		{"selected", func() { p.LocalSelection[file] = struct{}{} }},
		{"other selected", func() { delete(p.LocalSelection, file); p.LocalSelection[p.Entries[6].Path] = struct{}{} }},
		{"selected everywhere", func() { m.globalSelection[file] = struct{}{} }},
		{"folder size", func() { m.dirSizes = map[string]dirSize{sub: {Bytes: 123456, Files: 3}} }},
		{"global filter", func() { m.globalFilter = "file" }},
		{"icons", func() { m.renderIcons = !m.renderIcons }},
		{"free space", func() {
			m.freeSpaces = map[string]freeSpace{volumeOf(m.panes[1].Path): {bytes: 987654321, known: true}}
		}},
		{"local filter", func() { p.Filter = "file" }},
		{"monitor bar", func() { m.showMonitorBar = true }},
		{"theme", func() { m.cycleTheme() }},
	} {
		before := m.baseFrame()
		c.change()
		want := m.renderBase()
		if got := m.baseFrame(); got != want {
			t.Errorf("%s: the frame behind the dialog is stale", c.name)
		} else if want == before && c.name != "sorted in place" {
			t.Errorf("%s: changes nothing on screen, so it checks nothing", c.name)
		}
	}
}

// The panes behind a dialog are reused only while nothing they show has changed.
func TestBaseFrame_CachedBehindDialogsAndInvalidated(t *testing.T) {
	m := paneFixture(t, 140, 30)
	m.openWindowManager()
	first := m.baseFrame()
	if m.rc.baseView == "" || m.baseFrame() != first {
		t.Fatal("the background should be cached while a dialog is open")
	}
	// A listing that changes underneath (e.g. the watcher reloads the folder) shows up.
	writeFile(t, filepath.Join(m.panes[0].Path, "new-file.txt"), "x")
	m.reloadKeepingCursor(&m.panes[0])
	if got := m.baseFrame(); got == first || !strings.Contains(ansi.Strip(got), "new-file.txt") {
		t.Fatal("a reloaded listing must invalidate the cached background")
	}
	// Status changes and pane changes made from the dialog show up too.
	m.status = "something happened"
	if !strings.Contains(ansi.Strip(m.baseFrame()), "something happened") {
		t.Fatal("status change must show")
	}
	m.addPane(1)
	if strings.Count(ansi.Strip(m.baseFrame()), "╭") < 3 {
		t.Fatal("a pane added from the manager must show behind it")
	}
	// Without a dialog the base is always rendered fresh.
	m.prompts.Close()
	m.status = "fresh"
	if !strings.Contains(ansi.Strip(m.baseFrame()), "fresh") {
		t.Fatal("no dialog: no caching")
	}
}

// cutCells returns the cells [from, to) of s, cut with cellCutter.
func cutCells(s string, from, to int) string {
	c := cellCutter{s: s}
	c.skip(from)
	return string(c.take(nil, to-from, true))
}
