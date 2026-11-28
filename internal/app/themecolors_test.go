package app

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A light theme in a dark terminal (or the reverse) must not leave text in a color meant
// for the other background: the screen takes the theme's colors, and dialog fills set the
// text color along with the background.
func TestThemeColors_ReadableOnEitherTerminal(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	t.Cleanup(func() { m.themeOverride = ""; m.applyCurrentTheme() })

	for _, c := range []struct {
		theme, term string
		paint       bool
	}{
		{"minimal-light", "dark", true},
		{"minimal-light", "", true}, // no answer yet: assumed dark
		{"minimal-light", "light", false},
		{"minimal-dark", "dark", false},
		{"minimal-dark", "light", true},
		{"terminal", "light", false},
	} {
		m.themeOverride, m.termBg = c.theme, c.term
		m.applyCurrentTheme()
		bg, fg := m.screenColors()
		if (bg != nil && fg != nil) != c.paint {
			t.Errorf("%s in a %q terminal: screen colors %v/%v, want painted=%v", c.theme, c.term, bg, fg, c.paint)
		}
		if v := m.buildView(); (v.BackgroundColor != nil) != c.paint {
			t.Errorf("%s in a %q terminal: view background %v", c.theme, c.term, v.BackgroundColor)
		}
	}

	m.themeOverride, m.termBg = "minimal-light", "dark"
	m.applyCurrentTheme()
	box := drawBox("plain text", 30, modalFrame(30).spec)
	row := strings.Split(box, "\n")[1]
	want, _ := sgr(lipgloss.NewStyle().Foreground(colText))
	if fgSeq := strings.TrimSuffix(strings.TrimPrefix(want, "\x1b["), "m"); !strings.Contains(row, fgSeq) {
		t.Errorf("the dialog fill sets no text color: %q", row)
	}
	if !strings.Contains(ansi.Strip(box), "plain text") {
		t.Error("content lost")
	}
}
