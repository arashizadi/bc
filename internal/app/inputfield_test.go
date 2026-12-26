package app

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

func TestInputField_CaretStaysVisible(t *testing.T) {
	long := strings.Repeat("abcdefghij", 8) + "漢字漢字" + "END"
	n := len([]rune(long))
	for _, w := range []int{6, 12, 30, 200} {
		for c := 0; c <= n; c++ {
			f := inputField{Value: long, Cursor: c, Anchor: -1, Caret: "|", Width: w}
			got := ansi.Strip(f.View())
			if cellWidth(got) != w {
				t.Fatalf("w=%d c=%d: %d cells wide: %q", w, c, cellWidth(got), got)
			}
			if !strings.Contains(got, "|") {
				t.Fatalf("w=%d c=%d: the caret is hidden: %q", w, c, got)
			}
			// A click on the caret keeps it where it is.
			if at := f.At(cellWidth(got[:strings.Index(got, "|")]) - 1); at != c {
				t.Fatalf("w=%d: clicking the caret at %d gives %d", w, c, at)
			}
		}
	}
}

func TestInputField_ClicksOnWideCharactersAndPastTheEnd(t *testing.T) {
	f := inputField{Value: "漢字ab", Cursor: 4, Anchor: -1, Caret: "|", Width: 20}
	for x, want := range map[int]int{-1: 0, 0: 0, 1: 0, 2: 1, 3: 1, 4: 2, 5: 3, 6: 4, 15: 4} {
		if got := f.At(x); got != want {
			t.Errorf("cell %d: character %d, want %d", x, got, want)
		}
	}
}

func TestInputField_HostileNamesAreInert(t *testing.T) {
	f := inputField{Value: "a" + hostileOSC52 + hostileClear + hostileBidi, Anchor: -1, Caret: "|", Width: 40}
	assertInert(t, f.View())
}

func TestAIChat_LongAnswersCanBeReadAndStayInTheWindow(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.width, m.height = 90, 24
	m.aiLog = []aiLine{{user: true, text: "FIRST question"}, {text: strings.Repeat("a line\n", 60) + "/very/" + strings.Repeat("long", 60) + "\nLAST"}}
	m.prompts.Kind = prompt.KindAIChat
	fits := func() string {
		t.Helper()
		v := ansi.Strip(m.renderAIChatModal())
		lines := strings.Split(v, "\n")
		if len(lines) > m.height-1 {
			t.Fatalf("%d lines on a %d line screen", len(lines), m.height)
		}
		for _, l := range lines {
			if cellWidth(l) != cellWidth(lines[0]) {
				t.Fatalf("uneven window: %q", l)
			}
		}
		return v
	}
	if v := fits(); !strings.Contains(v, "LAST") {
		t.Fatalf("the end is shown first:\n%s", v)
	}
	for range 20 {
		m = press(t, m, tea.KeyPressMsg{Code: tea.KeyPgUp})
	}
	top := fits()
	if !strings.Contains(top, "FIRST question") {
		t.Fatalf("PgUp should reach the beginning:\n%s", top)
	}
	// A reply that goes on does not move what is being read.
	m.handleAIMsg(aiDeltaMsg{text: "\nmore\nand more"})
	if v := fits(); !strings.Contains(v, "FIRST question") {
		t.Fatalf("the view moved:\n%s", v)
	}
	for range 20 {
		m = press(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if v := fits(); !strings.Contains(v, "and more") {
		t.Fatalf("PgDn should reach the end:\n%s", v)
	}
}

func TestHeader_ActiveTabIsAlwaysSeen(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.width, m.height = 80, 24
	for len(m.navTabs.Items) < 30 {
		tab := m.navTabs.Items[0]
		tab.Name = "Tab " + strconv.Itoa(len(m.navTabs.Items)+1)
		m.navTabs.Items = append(m.navTabs.Items, tab)
	}
	for i := range m.navTabs.Items {
		m.navTabs.Active = i
		line, spans := m.renderHeader()
		if cellWidth(line) > m.width {
			t.Fatalf("tab %d: the header is %d cells wide", i, cellWidth(line))
		}
		seen := false
		for _, s := range spans {
			if s.tab == i && s.end <= m.width {
				seen = strings.Contains(ansi.Strip(ansi.Cut(line, s.start, s.end)), m.navTabs.Items[i].Name)
			}
		}
		if !seen {
			t.Fatalf("tab %d is not visible: %s", i, ansi.Strip(line))
		}
	}
}

func TestMonitor_NetworkCardsFitNarrowScreens(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.monitorNetIface = map[string][]float64{"eth0": {1, 2, 3}, "wlan0": {3, 2, 1}}
	m.monitorNetStats = []monitor.NetStat{{Name: "eth0", Up: true}, {Name: "wlan0", Up: true}}
	for w := 34; w < 130; w++ {
		for _, l := range strings.Split(m.renderNetworkInterfaceGraphs(w), "\n") {
			if cellWidth(l) > w {
				t.Fatalf("width %d: a line is %d cells wide", w, cellWidth(l))
			}
		}
	}
}
