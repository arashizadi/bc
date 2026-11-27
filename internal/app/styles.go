package app

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/theme"
)

// Theme-derived colors and styles. They are rebuilt by applyTheme whenever the theme
// changes; rendering only ever reads them.
var (
	colText, colMuted, colAccent, colWarning, colSuccess, colError color.Color
	colModalBg, colBorderFocused, colBorderUnfocused               color.Color
	colShadowHi, colShadowEdge, colShadowDepth                     color.Color
	colButton, colButtonText, colKeyCap, colKeyCapText             color.Color
	colHighlight, colHighlightText, colModifierHeld                color.Color
	colSeries                                                      [4]color.Color
	colPalette                                                     []color.Color

	focusedBorder, unfocusedBorder, headerStyle, dirStyle, cursorStyle lipgloss.Style
	statusStyle, jobStyle, helpStyle, localSelStyle, globalSelStyle    lipgloss.Style
	queuedStyle                                                        lipgloss.Style
)

func init() {
	t, _ := theme.Resolve(theme.Default, nil)
	applyTheme(t)
}

// tokenColor converts a token spec to a color; "" means no color (terminal default).
func tokenColor(spec string) color.Color {
	if spec == "" {
		return lipgloss.NoColor{}
	}
	return lipgloss.Color(spec)
}

// themeGen changes whenever the theme does, invalidating caches of styled output.
var themeGen int

func applyTheme(t theme.Tokens) {
	themeGen++
	colText = tokenColor(t.Text)
	colMuted = tokenColor(t.Muted)
	colAccent = tokenColor(t.Accent)
	colWarning = tokenColor(t.Warning)
	colSuccess = tokenColor(t.Success)
	colError = tokenColor(t.Error)
	colModalBg = tokenColor(t.Background)
	colBorderFocused = tokenColor(t.BorderFocused)
	colBorderUnfocused = tokenColor(t.BorderUnfocused)
	colShadowHi = tokenColor(t.ShadowHighlight)
	colShadowEdge = tokenColor(t.ShadowEdge)
	colShadowDepth = tokenColor(t.ShadowDepth)
	colButton = tokenColor(t.Button)
	colButtonText = tokenColor(t.ButtonText)
	colKeyCap = tokenColor(t.KeyCap)
	colKeyCapText = tokenColor(t.KeyCapText)
	colHighlight = tokenColor(t.Highlight)
	colHighlightText = tokenColor(t.HighlightText)
	colModifierHeld = tokenColor(t.ModifierHeld)
	for i, s := range t.Series {
		colSeries[i] = tokenColor(s)
	}
	colPalette = []color.Color{colSeries[0], colSeries[1], colSeries[2], colSeries[3], colAccent, colError, colWarning}

	focusedBorder = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colBorderFocused).Padding(0, 1)
	unfocusedBorder = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colBorderUnfocused).Padding(0, 1)
	headerStyle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	dirStyle = lipgloss.NewStyle().Foreground(tokenColor(t.Directory))
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	statusStyle = lipgloss.NewStyle().Foreground(colText)
	jobStyle = lipgloss.NewStyle().Foreground(tokenColor(t.Progress))
	helpStyle = lipgloss.NewStyle().Foreground(colMuted)
	localSelStyle = lipgloss.NewStyle().Background(tokenColor(t.SelectionLocal)).Foreground(tokenColor(t.SelectionLocalF))
	globalSelStyle = lipgloss.NewStyle().Background(tokenColor(t.SelectionGlobal)).Foreground(tokenColor(t.SelectionGlobF))
	queuedStyle = lipgloss.NewStyle().Foreground(tokenColor(t.Queued))
}

// modalStyle is the shared frame for prompt-like overlays.
func modalStyle() lipgloss.Style {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Background(colModalBg)
}
