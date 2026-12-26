package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// everyWindow opens each dialog, menu, and overlay with plenty of content.
var everyWindow = map[string]func(m *model){
	"palette":     func(m *model) { m.openCommandPalette() },
	"preferences": func(m *model) { m.openPrefsMenuAt(3) },
	"keymap":      func(m *model) { m.openKeymapMenu(40) },
	"media":       func(m *model) { m.openPreviewMediaMenu(0) },
	"policy":      func(m *model) { m.openPolicyMenu(0) },
	"caret":       func(m *model) { m.openCaretMenu(0) },
	"diagnostics": func(m *model) { m.openPrompt(prompt.KindHelp, "Keyboard diagnostics", "") },
	"tabs":        func(m *model) { m.openTabManager() },
	"help":        func(m *model) { m.openHelpOverlay() },
	"monitor":     func(m *model) { m.openMonitorModal() },
	"jobs":        func(m *model) { m.openPrompt(prompt.KindJobs, "Operations", "") },
	"panes":       func(m *model) { m.openWindowManager() },
	"chat": func(m *model) {
		m.openPrompt(prompt.KindAIChat, "AI chat", "")
		for i := range 40 {
			m.aiLog = append(m.aiLog, aiLine{user: i%2 == 0, text: strings.Repeat("words ", 40)})
		}
	},
	"rename": func(m *model) { m.openPrompt(prompt.KindRename, "Rename file000.txt", "file000.txt") },
	"delete": func(m *model) {
		m.openConfirm(prompt.KindDelete, "Delete 60 items?\n"+strings.Repeat("a file\n", 60), []string{"No", "Yes"}, 0)
	},
	"search": func(m *model) {
		m.openSearchPrompt()
		m.searchQuery = "x"
		for i := range 50 {
			m.searchResults = append(m.searchResults, searchHit{Path: fmt.Sprintf("dir/file%d.txt", i), Line: i, Col: 1, Text: strings.Repeat("y", 300) + "x", Start: 300, End: 301})
		}
		m.searchSelected = 30
	},
	"preview": func(m *model) {
		m.openPrompt(prompt.KindFilePreview, "Preview", "")
		m.previewMeta = slices.Repeat([]string{"Size: 12"}, 9)
		m.previewLines = slices.Repeat([]string{strings.Repeat("line ", 60)}, 200)
	},
}

func TestWindows_FitEveryTerminalSize(t *testing.T) {
	for _, size := range [][2]int{{60, 16}, {80, 24}, {100, 30}, {200, 55}} {
		for name, open := range everyWindow {
			t.Run(fmt.Sprintf("%dx%d/%s", size[0], size[1], name), func(t *testing.T) {
				m, _ := paneModel(t, 3, size[0], size[1])
				m.renderShadows = true
				open(&m)
				lines := plainLines(m)
				if len(lines) != size[1] {
					t.Errorf("%d lines on a %d-line terminal", len(lines), size[1])
				}
				for i, l := range lines {
					if w := ansi.StringWidth(l); w > size[0] {
						t.Errorf("line %d is %d cells wide", i, w)
					}
				}
				// Focused dialogs are framed in the accent color; look for the frame itself.
				view := m.renderPromptModal()
				if m.helpVisible {
					view = m.renderHelpOverlay()
				}
				rows := strings.Split(ansi.Strip(view), "\n")
				if len(rows) > size[1]-1 || !strings.HasPrefix(rows[len(rows)-1], "╰") {
					t.Errorf("the window is %d rows high:\n%s", len(rows), strings.Join(rows, "\n"))
				}
				if last := rows[len(rows)-2] + rows[len(rows)-3]; name != "panes" && !strings.Contains(last, "Esc") && name != "chat" {
					t.Errorf("no key hints at the bottom: %q", last)
				}
			})
		}
	}
}

func TestHelp_ScrollsAndFindsText(t *testing.T) {
	m, _ := paneModel(t, 1, 100, 30)
	upd := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	upd(tea.KeyPressMsg{Code: tea.KeyF1})
	first := ansi.Strip(m.renderHelpOverlay())
	upd(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.helpScroll == 0 || ansi.Strip(m.renderHelpOverlay()) == first {
		t.Fatal("PgDn should scroll the topic")
	}
	for range 50 {
		upd(tea.MouseWheelMsg{X: 50, Y: 15, Button: tea.MouseWheelDown})
	}
	lay := m.layoutHelp()
	if m.helpScroll != lay.totalLines-lay.rows {
		t.Fatalf("scroll stops at the end: %d of %d", m.helpScroll, lay.totalLines-lay.rows)
	}
	for _, r := range "workspace" {
		upd(textKey(string(r)))
	}
	if !strings.Contains(strings.ToLower(ansi.Strip(m.renderHelpOverlay())), "workspace") {
		t.Fatal("a search shows the first match")
	}
	// A click on a topic selects it.
	upd(tea.KeyPressMsg{Code: tea.KeyF1})
	upd(tea.KeyPressMsg{Code: tea.KeyF1})
	lay = m.layoutHelp()
	x, y := m.dialogOrigin(lay.view)
	upd(tea.MouseClickMsg{X: x + lay.hits[3].col0 + 4, Y: y + lay.hits[3].row, Button: tea.MouseLeft})
	if m.helpSelected != 3 {
		t.Fatalf("clicked topic 3, selected %d", m.helpSelected)
	}
}

func TestSearch_MouseHitsFieldsAndResults(t *testing.T) {
	m, _ := paneModel(t, 3, 120, 34)
	everyWindow["search"](&m)
	m.searchQuery = "hello"
	lay := m.layoutSearch()
	ox, oy := m.dialogOrigin(lay.view)
	m = clickAt(t, m, ox+lay.inCol+2, oy+lay.find) // on the "e": the caret takes the first cell
	if m.searchFocus != 0 || m.searchQueryCur != 1 {
		t.Fatalf("focus %d, caret %d", m.searchFocus, m.searchQueryCur)
	}
	m = clickAt(t, m, ox+lay.inCol, oy+lay.replace)
	if m.searchFocus != 1 {
		t.Fatalf("focus %d", m.searchFocus)
	}
	h := m.layoutSearch().hits[1]
	m = clickAt(t, m, ox+h.col0+3, oy+h.row)
	if m.searchSelected != h.idx {
		t.Fatalf("selected %d, clicked %d", m.searchSelected, h.idx)
	}
}

func TestPreferences_RowsDoWhatTheySay(t *testing.T) {
	m, _ := paneModel(t, 1, 120, 34)
	for i, it := range m.prefsRootItems() {
		m.openPrefsMenuAt(i)
		before := m.prompts.Options[i]
		m.submitConfirmPrompt()
		switch it.id {
		case "mouse", "shadow", "icons", "preview", "rename", "theme", "motion":
			if m.prompts.Kind != prompt.KindPrefs || m.prompts.Selected != i || m.prompts.Options[i] == before {
				t.Errorf("%s: selected %d, row %q", it.id, m.prompts.Selected, m.prompts.Options[m.prompts.Selected])
			}
		case "media", "policy", "caret", "keymap":
			if !m.backFromSubmenu() || m.prompts.Selected != i {
				t.Errorf("%s: going back selects row %d, want %d", it.id, m.prompts.Selected, i)
			}
		case "keys":
			if m.prompts.Kind != prompt.KindHelp {
				t.Errorf("keys opened %q", m.prompts.Kind)
			}
		case "close":
			if m.prompts.Active() {
				t.Error("close left the menu open")
			}
		}
	}
}

func TestKeymap_RemapCapturesThePressedKey(t *testing.T) {
	m, _ := paneModel(t, 1, 120, 34)
	m.openKeymapMenu(1)
	target := m.keymapOptions[0]
	m.submitConfirmPrompt()
	next, _ := m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl | tea.ModAlt})
	m = next.(model)
	if m.prompts.Input != "ctrl+alt+j" {
		t.Fatalf("input = %q", m.prompts.Input)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	if got := m.keyActionToCombo[target]; got != "ctrl+alt+j" {
		t.Fatalf("bound to %q", got)
	}
}

func TestOverlay_ShadowFallsRightAndBelow(t *testing.T) {
	bg := strings.TrimSuffix(strings.Repeat(strings.Repeat("a", 20)+"\n", 7), "\n")
	out := overlayDialog(bg, "XXXX\nXXXX", true)
	if ansi.Strip(out) != strings.ReplaceAll(ansi.Strip(overlayCentered(bg, "XXXX\nXXXX")), "\r", "") {
		t.Fatal("a shadow only recolors the text it covers")
	}
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if shaded := strings.Contains(l, "\x1b["); shaded != (i == 3 || i == 4) {
			t.Errorf("line %d shaded = %v: %q", i, shaded, l)
		}
	}
}

func TestCellCutter_PiecesAddUpToTheLine(t *testing.T) {
	line := "\x1b[31mab\x1b[1m日本c\x1b[m déf \x1b[44m📁 x\x1b[0m end"
	want := ansi.Strip(line)
	total := ansi.StringWidth(line)
	for a := range total + 1 {
		for b := a; b <= total; b++ {
			c := cellCutter{s: line}
			head := string(c.take(nil, a, true))
			mid := string(c.take(nil, b-a, false))
			tail := string(c.take(nil, total-b, true))
			if x, y, z := ansi.StringWidth(head), ansi.StringWidth(mid), ansi.StringWidth(tail); x != a || y != b-a || z != total-b {
				t.Fatalf("cut at %d,%d: widths %d,%d,%d", a, b, x, y, z)
			}
			if strings.Contains(mid, "\x1b") {
				t.Fatalf("the plain piece has styles: %q", mid)
			}
			got := ansi.Strip(head + mid + tail)
			// Only a wide character cut in half may turn into spaces.
			if got != want && strings.Count(got, " ") <= strings.Count(want, " ") {
				t.Fatalf("cut at %d,%d: %q", a, b, got)
			}
			skipped := cellCutter{s: line}
			skipped.skip(b)
			if again := string(skipped.take(nil, total-b, true)); again != tail {
				t.Fatalf("skipping to %d gives %q, want %q", b, again, tail)
			}
		}
	}
}
