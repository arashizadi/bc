package app

import tea "charm.land/bubbletea/v2"

// keyKind classifies a key press for the prompt/menu handlers. Special keys only match when
// no modifier is held (shift+up is not "up"), mirroring how the handlers were designed.
type keyKind int

const (
	kindOther keyKind = iota
	kindRunes
	kindEsc
	kindEnter
	kindTab
	kindSpace
	kindUp
	kindDown
	kindLeft
	kindRight
	kindHome
	kindEnd
	kindPgUp
	kindPgDown
	kindBackspace
	kindInsert
	kindDelete
)

// lockMods are toggles reported alongside keys; they must not change what a key means.
const lockMods = tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock

var specialKinds = map[rune]keyKind{
	tea.KeyEscape:    kindEsc,
	tea.KeyEnter:     kindEnter,
	tea.KeyKpEnter:   kindEnter,
	tea.KeyTab:       kindTab,
	tea.KeySpace:     kindSpace,
	tea.KeyUp:        kindUp,
	tea.KeyDown:      kindDown,
	tea.KeyLeft:      kindLeft,
	tea.KeyRight:     kindRight,
	tea.KeyHome:      kindHome,
	tea.KeyEnd:       kindEnd,
	tea.KeyPgUp:      kindPgUp,
	tea.KeyPgDown:    kindPgDown,
	tea.KeyBackspace: kindBackspace,
	tea.KeyInsert:    kindInsert,
	tea.KeyDelete:    kindDelete,
}

func kindOf(k tea.KeyPressMsg) keyKind {
	mods := k.Mod &^ lockMods
	if k.Code == tea.KeySpace && mods == 0 {
		return kindSpace
	}
	// Printable text (shift allowed: it only selects the character).
	if len(k.Text) > 0 && mods&^tea.ModShift == 0 {
		return kindRunes
	}
	if mods != 0 {
		return kindOther
	}
	if kind, ok := specialKinds[k.Code]; ok {
		return kind
	}
	return kindOther
}

// keyRunes returns the text a key press would insert.
func keyRunes(k tea.KeyPressMsg) []rune {
	return []rune(k.Text)
}

// isShiftKey reports a bare shift press/release (delivered when keyboard enhancements
// are available: Windows console input and terminals implementing the kitty protocol).
func isShiftKey(code rune) bool {
	return code == tea.KeyLeftShift || code == tea.KeyRightShift
}

// textKey builds a key press carrying text, as the terminal would deliver it.
func textKey(s string) tea.KeyPressMsg {
	r := []rune(s)
	if len(r) == 0 {
		return tea.KeyPressMsg{}
	}
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

// mouseEvent is the subset of mouse input the UI reacts to.
type mouseEvent struct {
	X, Y    int
	Press   bool // button press (false for motion)
	Release bool // button release
	Wheel   int  // -1 up, +1 down, 0 none
	Button  tea.MouseButton
	Ctrl    bool
	Shift   bool
}

func toMouseEvent(msg tea.MouseMsg) (mouseEvent, bool) {
	m := msg.Mouse()
	ev := mouseEvent{X: m.X, Y: m.Y, Button: m.Button, Ctrl: m.Mod.Contains(tea.ModCtrl), Shift: m.Mod.Contains(tea.ModShift)}
	switch msg.(type) {
	case tea.MouseClickMsg:
		ev.Press = true
	case tea.MouseReleaseMsg:
		ev.Release = true
	case tea.MouseMotionMsg:
	case tea.MouseWheelMsg:
		switch m.Button {
		case tea.MouseWheelUp:
			ev.Wheel = -1
		case tea.MouseWheelDown:
			ev.Wheel = 1
		default:
			return ev, false
		}
	default:
		return ev, false
	}
	return ev, true
}
