package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Function keys come in four layers: plain, Shift, Ctrl, and Ctrl+Shift. The most used
// commands sit on plain F-keys; holding a modifier switches the footer to that layer so
// the other 36 commands are discoverable. Keys are resolved like any other key, so user
// keybindings override these defaults and the footer always shows what a key really does.

type fkeyLayer int

const (
	layerBase fkeyLayer = iota
	layerShift
	layerCtrl
	layerCtrlShift
)

var layerPrefix = [...]string{"", "shift+", "ctrl+", "ctrl+shift+"}

// layerChipWidth is the footer cells used by the modifier indicator " ⇧ ^ ".
const layerChipWidth = 5

// modifierLamp draws a modifier symbol: grey at rest, bright (white on dark themes) while
// the key is held.
func modifierLamp(sym string, held bool) string {
	if held {
		return lipgloss.NewStyle().Foreground(colModifierHeld).Bold(true).Render(sym)
	}
	return mutedText(sym)
}

// fkeyDefaults are the default commands of each layer, F1..F12.
var fkeyDefaults = [4][12]KeyAction{
	layerBase: {
		ActionHelpPrompt, ActionRenamePrompt, ActionSearchPrompt, ActionMonitorsPrompt,
		ActionRefresh, ActionConnectionsPrompt, ActionStageMove, ActionStageCopy,
		ActionExecuteQueue, ActionQuitPrompt, ActionWindowManager, ActionPreferencesPrompt,
	},
	layerShift: {
		ActionCustomFunctionPrompt, ActionCreatePrompt, ActionQuickFinderPrompt, ActionToggleMonitorBar,
		ActionToggleHidden, ActionDriveSwitchPrompt, ActionStageMoveShiftQueue, ActionStageCopyShiftQueue,
		ActionExecuteShiftQueue, ActionOperationHistory, ActionTabManagerPrompt, ActionSort,
	},
	layerCtrl: {
		ActionToggleTerminal, ActionAIChat, ActionQuickCDPrompt, ActionToggleUtility,
		ActionFilterPrompt, ActionExtFilterPrompt, ActionPrintItem, ActionGlobalFilterPrompt,
		ActionTogglePause, ActionCancelOperation, ActionAddPane, ActionRemovePane,
	},
	layerCtrlShift: {
		ActionHistoryPrompt, ActionClearAllFilters, ActionGlobalExtFilterPrompt, ActionNextUtilityTab,
		ActionToggleBlocking, ActionNewTab, ActionCloseTab, ActionPrintGlobal,
		ActionTogglePauseAll, ActionFastExit, ActionCycleLayout, ActionToggleInfoPane,
	},
}

var fkeyCodes = [12]rune{
	tea.KeyF1, tea.KeyF2, tea.KeyF3, tea.KeyF4, tea.KeyF5, tea.KeyF6,
	tea.KeyF7, tea.KeyF8, tea.KeyF9, tea.KeyF10, tea.KeyF11, tea.KeyF12,
}

// fkeyLayerAction is the default action for a normalized key such as "ctrl+f5".
func fkeyLayerAction(key string) (KeyAction, bool) {
	for l := len(layerPrefix) - 1; l >= 0; l-- {
		rest, ok := strings.CutPrefix(key, layerPrefix[l])
		if !ok || !strings.HasPrefix(rest, "f") {
			continue
		}
		for i := range 12 {
			if rest == "f"+strconv.Itoa(i+1) {
				return fkeyDefaults[l][i], true
			}
		}
	}
	return ActionNone, false
}

// fkeyMsg is the key press of F(n+1) in layer l, as the terminal would deliver it.
func fkeyMsg(l fkeyLayer, n int) tea.KeyPressMsg {
	var mod tea.KeyMod
	switch l {
	case layerShift:
		mod = tea.ModShift
	case layerCtrl:
		mod = tea.ModCtrl
	case layerCtrlShift:
		mod = tea.ModCtrl | tea.ModShift
	}
	return tea.KeyPressMsg{Code: fkeyCodes[n], Mod: mod}
}

func layerOf(mod tea.KeyMod) fkeyLayer {
	ctrl, shift := mod.Contains(tea.ModCtrl), mod.Contains(tea.ModShift)
	switch {
	case ctrl && shift:
		return layerCtrlShift
	case ctrl:
		return layerCtrl
	case shift:
		return layerShift
	}
	return layerBase
}

func modifierBit(code rune) tea.KeyMod {
	switch code {
	case tea.KeyLeftShift, tea.KeyRightShift:
		return tea.ModShift
	case tea.KeyLeftCtrl, tea.KeyRightCtrl:
		return tea.ModCtrl
	case tea.KeyLeftAlt, tea.KeyRightAlt:
		return tea.ModAlt
	}
	return 0
}

// layerHintTTL is how long a layer stays shown after a modified key press on terminals
// that do not report modifier keys on their own.
const layerHintTTL = 1500 * time.Millisecond

// layerExpiredMsg redraws the footer once a transient layer hint ends.
type layerExpiredMsg struct{}

// trackModifiers updates the held-modifier state from a key event and returns a command
// that ends a transient layer hint.
func (m *model) trackModifiers(code rune, mod tea.KeyMod, release bool) tea.Cmd {
	held := mod & (tea.ModCtrl | tea.ModShift)
	if bit := modifierBit(code); bit != 0 {
		// A bare modifier press/release: the terminal reports modifier keys, so the
		// footer can follow them exactly.
		m.modKeysSeen = true
		if release {
			held &^= bit
		} else {
			held |= bit & (tea.ModCtrl | tea.ModShift)
		}
		m.heldMods = held
		m.layerUntil = time.Time{}
		return nil
	}
	if release {
		return nil
	}
	m.heldMods = held
	if held == 0 || m.modKeysSeen {
		m.layerUntil = time.Time{}
		return nil
	}
	m.layerUntil = time.Now().Add(layerHintTTL)
	return tea.Tick(layerHintTTL+50*time.Millisecond, func(time.Time) tea.Msg { return layerExpiredMsg{} })
}

// currentLayer is the F-key layer the footer shows.
func (m model) currentLayer() fkeyLayer {
	if m.heldMods != 0 && (m.modKeysSeen || time.Now().Before(m.layerUntil)) {
		return layerOf(m.heldMods)
	}
	return layerBase
}

// fkeyAction is what F(n+1) does in layer l with the current keybindings.
func (m model) fkeyAction(l fkeyLayer, n int) KeyAction {
	return m.resolveAction(fkeyMsg(l, n))
}

// fkeyLabel is the short footer label of an action.
func fkeyLabel(a KeyAction) string {
	if a == ActionNone {
		return ""
	}
	fb, ok := fkeyShortLabels[a]
	if !ok {
		return actionDisplayName(a)
	}
	if id := actionName(a); id != "" {
		return uiText(fkeyTemplate(id), nil, fb)
	}
	return fb
}

// fkeyShortLabels are the footer labels; they must stay short (7 cells or less).
var fkeyShortLabels = map[KeyAction]string{
	ActionHelpPrompt: "Help", ActionRenamePrompt: "Rename", ActionSearchPrompt: "Search",
	ActionMonitorsPrompt: "Monitor", ActionRefresh: "Refresh", ActionConnectionsPrompt: "Connect",
	ActionStageMove: "Move", ActionStageCopy: "Copy", ActionExecuteQueue: "Paste",
	ActionQuitPrompt: "Quit", ActionTabManagerPrompt: "Tabs", ActionPreferencesPrompt: "Prefs",
	ActionCustomFunctionPrompt: "Cmds", ActionCreatePrompt: "New", ActionQuickFinderPrompt: "Find",
	ActionToggleMonitorBar: "MonBar", ActionToggleHidden: "Hidden", ActionDriveSwitchPrompt: "Drives",
	ActionStageMoveShiftQueue: "Move Q2", ActionStageCopyShiftQueue: "Copy Q2", ActionExecuteShiftQueue: "Run Q2",
	ActionOperationHistory: "History", ActionWindowManager: "Panes", ActionSort: "Sort",
	ActionToggleTerminal: "Shell", ActionAIChat: "AI chat", ActionQuickCDPrompt: "Go to",
	ActionToggleUtility: "Utility", ActionFilterPrompt: "Filter", ActionExtFilterPrompt: "Ext",
	ActionPrintItem: "Export", ActionGlobalFilterPrompt: "Global", ActionTogglePause: "Pause",
	ActionCancelOperation: "Abort", ActionAddPane: "+Pane", ActionRemovePane: "−Pane",
	ActionHistoryPrompt: "DirHist", ActionClearAllFilters: "Clear", ActionGlobalExtFilterPrompt: "G.ext",
	ActionNextUtilityTab: "UtilTab", ActionToggleBlocking: "Block", ActionNewTab: "New tab",
	ActionCloseTab: "Del tab", ActionPrintGlobal: "Exp. G", ActionTogglePauseAll: "Freeze",
	ActionFastExit: "Exit!", ActionCycleLayout: "Layout", ActionToggleInfoPane: "Info",
	ActionDeletePrompt: "Delete", ActionDeleteFilesOnly: "DelFile", ActionToggleLocalSelection: "Select",
	ActionView: "View", ActionEdit: "Edit", ActionMkdir: "MkDir", ActionCommandPalette: "Menu",
	ActionJump: "Hotlist", ActionExtract: "Unpack", ActionCompress: "Pack", ActionWorkspaces: "Wkspace",
}

// fkeyCellWidth is the width of one footer button; the 12 buttons share the line after
// the layer chip.
func (m model) fkeyCellWidth() int {
	return max(4, (m.width-layerChipWidth)/12)
}

// fkeyRoomyWidth is the button width from which "F1 Help" fits; narrower footers show
// "1Help", which keeps the labels readable on an 80-column terminal.
const fkeyRoomyWidth = 9

// renderFKeyBar draws the footer: twelve function-key buttons for the current layer.
func (m model) renderFKeyBar() string {
	l := m.currentLayer()
	key := fmt.Sprint(themeGen, m.width, l, m.bindGen, len(m.cfg.Commands), currentLanguage)
	if m.rc != nil && m.rc.fkKey == key {
		return m.rc.fkView
	}
	out := m.drawFKeyBar(l)
	if m.rc != nil {
		m.rc.fkKey, m.rc.fkView = key, out
	}
	return out
}

func (m model) drawFKeyBar(l fkeyLayer) string {
	cw := m.fkeyCellWidth()
	var b strings.Builder
	b.WriteString(" " + modifierLamp("⇧", l == layerShift || l == layerCtrlShift) + " " +
		modifierLamp("^", l == layerCtrl || l == layerCtrlShift) + " ")
	for n := range 12 {
		w := cw
		if n == 11 {
			w = max(0, m.width-layerChipWidth-11*cw)
		}
		label := fkeyLabel(m.fkeyAction(l, n))
		if cw < fkeyRoomyWidth {
			b.WriteString(fnButtonTight(strconv.Itoa(n+1), label, w))
		} else {
			b.WriteString(fnButton("F"+strconv.Itoa(n+1), label, w))
		}
	}
	return ansi.Truncate(b.String(), max(1, m.width), "")
}

// fkeyAt returns which F-key button (0..11) is under column x of the footer.
func (m model) fkeyAt(x int) (int, bool) {
	if x < layerChipWidth || x >= m.width {
		return 0, false
	}
	return min((x-layerChipWidth)/m.fkeyCellWidth(), 11), true
}

// pressFKey runs F(n+1) of the current layer, exactly as if the key had been pressed.
func (m *model) pressFKey(n int) tea.Cmd {
	l := m.currentLayer()
	next, cmd := m.update(fkeyMsg(l, n))
	if nm, ok := next.(model); ok {
		*m = nm
	}
	return cmd
}

// fkeyTemplate is the i18n template holding the footer label of action id.
func fkeyTemplate(id string) string { return "fk_" + id }
