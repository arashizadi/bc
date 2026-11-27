package app

import (
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// Keymap presets (config "keymap:", or Preferences > Keyboard Mapping) make bc feel like
// the file manager your fingers know: Midnight Commander, Total Commander, or vim-style
// keys (as in ranger and lf). A preset sits between the built-in keys and your own
// "keybindings:", which always win.
//
// Each entry binds a key to an action id. The first key listed for a remappable action
// becomes its main key (shown in menus and the F-key bar, and a built-in key it collides
// with is dropped); further keys, keys for navigation, case-sensitive letters ("G") and
// two-key sequences ("g g") form an extra layer.

type keyPreset struct {
	name, label string
	binds       [][2]string // key, action id
}

var keymapPresets = []keyPreset{
	{name: "default", label: "bc (default)"},
	{name: "mc", label: "Midnight Commander", binds: [][2]string{
		{"f2", "user_commands"}, // the user menu
		{"f3", "view"},
		{"f4", "edit"},
		{"shift+f4", "create"},
		{"f5", "copy"},
		{"f6", "move"},
		{"shift+f6", "rename"},
		{"f7", "mkdir"},
		{"f8", "delete"},
		{"delete", "delete"},
		{"f9", "command_palette"}, // the pull-down menu
		{"insert", "local_select_toggle"},
		{"ctrl+r", "refresh"},
		{`ctrl+\`, "jump"},  // the directory hotlist
		{"alt+?", "search"}, // find file
		{"alt+shift+?", "search"},
		{"alt+f1", "drive_switch"},
		{"alt+f2", "connections"},
	}},
	{name: "tc", label: "Total Commander", binds: [][2]string{
		{"f3", "view"},
		{"f4", "edit"},
		{"shift+f4", "create"},
		{"f5", "copy"},
		{"f6", "move"},
		{"shift+f6", "rename"},
		{"f7", "mkdir"},
		{"f8", "delete"},
		{"delete", "delete"},
		{"insert", "local_select_toggle"},
		{"alt+f7", "search"},
		{"ctrl+d", "jump"}, // the directory hotlist
		{"ctrl+r", "refresh"},
		{"ctrl+q", "toggle_info_pane"}, // quick view
		{"alt+n", "bulk_rename"},       // keeps its key: legacy terminals send Ctrl+M as Enter
		{"ctrl+m", "bulk_rename"},      // multi-rename tool
		{"alt+f5", "compress"},         // pack
		{"alt+f9", "extract"},          // unpack
		{"alt+f1", "drive_switch"},
		{"alt+f2", "connections"},
		{"ctrl+f", "connections"}, // FTP connect
		{"ctrl+tab", "next_tab"},
		{"ctrl+shift+tab", "prev_tab"},
	}},
	{name: "vim", label: "vim (ranger / lf style)", binds: [][2]string{
		{"j", "down"},
		{"k", "up"},
		{"h", "parent"},
		{"l", "open"},
		{"g g", "home"},
		{"G", "end"},
		{"ctrl+d", "page_down"},
		{"ctrl+u", "page_up"},
		{"v", "local_select_toggle"},
		{"y y", "copy"},
		{"d d", "move"},
		{"d D", "delete"},
		{"p p", "execute_queue"},
		{"r", "rename"},
		{"u", "undo"},
		{"i", "view"},
		{"e", "edit"},
		{"z h", "toggle_hidden"},
		{"q", "quit_prompt"},
	}},
}

// presetActions are actions a preset can bind that have no remappable entry of their own.
var presetActions = map[string]KeyAction{
	"up": ActionUp, "down": ActionDown, "home": ActionHome, "end": ActionEnd,
	"page_up": ActionPageUp, "page_down": ActionPageDown, "open": ActionEnter, "parent": ActionBack,
}

func presetByName(name string) *keyPreset {
	name = strings.ToLower(strings.TrimSpace(name))
	for i := range keymapPresets {
		if keymapPresets[i].name == name {
			return &keymapPresets[i]
		}
	}
	return nil
}

// keymapName is the preset in effect: a Preferences choice wins over config.
func (m model) keymapName() string {
	if m.keymapOverride != "" {
		return m.keymapOverride
	}
	if p := presetByName(m.cfg.Keymap); p != nil {
		return p.name
	}
	return "default"
}

// keyToken is how a key appears in presets and sequences: a printable character as typed
// (so "G" and "g" differ), anything else in its normalized name ("ctrl+d").
func keyToken(msg tea.KeyPressMsg) string {
	if kindOf(msg) == kindRunes && utf8.RuneCountInString(msg.Text) == 1 && msg.Text != " " {
		return msg.Text
	}
	return normalizeKey(msg.String())
}

// presetToken normalizes a key written in a preset or config the same way.
func presetToken(k string) string {
	if utf8.RuneCountInString(k) == 1 {
		return k
	}
	return normalizeKey(k)
}

// applyKeymapPreset layers the preset over the built-in keys. It returns the actions
// whose main key the preset set.
func (m *model) applyKeymapPreset() map[KeyAction]bool {
	m.presetKeys = map[string]KeyAction{}
	m.keySeqs = map[string]KeyAction{}
	m.keySeqPrefixes = map[string]bool{}
	set := map[KeyAction]bool{}
	p := presetByName(m.keymapName())
	if p == nil {
		return set
	}
	var taken []string // keys the preset uses: built-in bindings on them are dropped
	for _, b := range p.binds {
		a, ok := actionFromName(b[1])
		if !ok {
			a, ok = presetActions[b[1]]
		}
		if !ok {
			continue
		}
		if first, second, seq := strings.Cut(b[0], " "); seq {
			first, second = presetToken(first), presetToken(second)
			m.keySeqs[first+" "+second] = a
			m.keySeqPrefixes[first] = true
			taken = append(taken, first)
			continue
		}
		k := presetToken(b[0])
		_, remappable := specFor(a)
		if remappable && !set[a] && utf8.RuneCountInString(k) > 1 {
			m.keyActionToCombo[a] = k
			set[a] = true
		} else {
			m.presetKeys[k] = a
		}
		taken = append(taken, k)
	}
	for _, k := range taken {
		for b, combo := range m.keyActionToCombo {
			if !set[b] && combo != "" && combo == strings.ToLower(k) {
				m.keyActionToCombo[b] = ""
			}
		}
	}
	return set
}

// keySeqTimeout is how long the first key of a sequence waits for the second.
const keySeqTimeout = 1500 * time.Millisecond

// handleKeySequence completes two-key sequences ("g g"). It reports true when the key
// was consumed.
func (m *model) handleKeySequence(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if len(m.keySeqPrefixes) == 0 {
		return nil, false
	}
	k := keyToken(msg)
	if m.keySeqPending != "" {
		first := m.keySeqPending
		m.keySeqPending = ""
		if time.Since(m.keySeqAt) <= keySeqTimeout {
			if a, ok := m.keySeqs[first+" "+k]; ok {
				cmd, _ := m.handleAction(msg, a)
				return cmd, true
			}
			if k == "esc" {
				m.status = ""
				return nil, true
			}
		}
	}
	if m.keySeqPrefixes[k] {
		m.keySeqPending, m.keySeqAt = k, time.Now()
		m.status = uiText("m_status_key_sequence", map[string]any{"Key": k}, k+"…")
		return nil, true
	}
	return nil, false
}

// setKeymapPreset switches presets from Preferences. Remaps made in Preferences keep
// their keys on top of the new preset.
func (m *model) setKeymapPreset(name string) {
	remaps := map[KeyAction]string{}
	for a, combo := range m.keyActionToCombo {
		if combo != m.baseKeyBindings[a] {
			remaps[a] = combo
		}
	}
	m.keymapOverride = name
	m.applyConfigKeybindings()
	for a, combo := range remaps {
		m.keyActionToCombo[a] = combo
	}
	m.rebuildKeyOverrideIndex()
	m.saveUserData()
	label := name
	if p := presetByName(name); p != nil {
		label = p.label
	}
	m.status = uiText("m_status_keymap_set", map[string]any{"Name": label}, "Keymap: "+label)
}

// nextKeymapPreset is the preset after the current one, for the Preferences toggle.
func (m model) nextKeymapPreset() string {
	cur := m.keymapName()
	for i, p := range keymapPresets {
		if p.name == cur {
			return keymapPresets[(i+1)%len(keymapPresets)].name
		}
	}
	return keymapPresets[0].name
}

func (m model) keymapPresetLabel() string {
	label := m.keymapName()
	if p := presetByName(label); p != nil {
		label = p.label
	}
	return uiText("m_opt_keymap_preset", map[string]any{"Name": label}, "Keymap preset: "+label)
}

// editCursorFile opens the file under the cursor in the editor, writable.
func (m *model) editCursorFile() tea.Cmd {
	p := m.active()
	if p.Cursor < 0 || p.Cursor >= len(p.Entries) || p.Entries[p.Cursor].IsDir || p.Entries[p.Cursor].Name == ".." {
		m.status = uiText("m_status_edit_needs_file", nil, "Put the cursor on a file to edit it")
		return nil
	}
	path := p.Entries[p.Cursor].Path
	if isArcPath(path) || strings.HasPrefix(path, kubeScheme) || strings.HasPrefix(path, "remote://") {
		m.status = uiText("m_status_edit_needs_file", nil, "Put the cursor on a file to edit it")
		return nil
	}
	cmd, err := m.openInEditor(path, false)
	if err != nil {
		m.status = uiText("st_writable_open_failed", map[string]any{"Value": err.Error()}, "Writable open failed: "+err.Error())
		return nil
	}
	m.status = uiText("st_opened_writable", map[string]any{"Value": path}, "Opened writable: "+path)
	return cmd
}
