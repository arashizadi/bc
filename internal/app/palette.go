package app

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The command palette (Ctrl+E or Alt+X) lists every action bc has, with its key, plus the
// user commands, and runs the one picked: the way to find a command without knowing (or
// having) its key, e.g. when a terminal swallows an F-key.

// paletteCommands are commands that have no key of their own; features register here.
var paletteCommands []paletteCommand

type paletteCommand struct {
	id, label string
	run       func(m *model) tea.Cmd
}

func (m *model) openCommandPalette() {
	var items, exits []pickItem
	for _, s := range actionSpecs {
		key := m.keyActionToCombo[s.action]
		if key == "" {
			key = s.key
		}
		label := s.label
		if key != "" {
			label += "\t" + keyDisplay(key)
		}
		it := pickItem{Label: label, Value: "action:" + s.id}
		if s.action == ActionFastExit || s.action == ActionQuitPrompt {
			exits = append(exits, it) // never the row a stray Enter would run
			continue
		}
		items = append(items, it)
	}
	for _, c := range paletteCommands {
		items = append(items, pickItem{Label: c.label, Value: "extra:" + c.id})
	}
	for i, c := range m.cfg.Commands {
		name := c.Name
		if c.Plugin != "" {
			name += " · " + c.Plugin
		}
		label := uiText("palette_user_command", map[string]any{"Name": name}, "Run: "+name)
		if c.Key != "" {
			label += "\t" + keyDisplay(c.Key)
		}
		items = append(items, pickItem{Label: label, Value: "cmd:" + strconv.Itoa(i)})
	}
	items = append(items, exits...)
	m.openPick(uiText("m_title_palette", nil, "Command palette"), items, func(m *model, it pickItem) tea.Cmd {
		return m.runPaletteItem(it.Value)
	})
}

// runPaletteItem runs an action, an extra command, or a user command by its palette value.
func (m *model) runPaletteItem(v string) tea.Cmd {
	kind, id, _ := strings.Cut(v, ":")
	switch kind {
	case "action":
		a, ok := actionFromName(id)
		if !ok {
			return nil
		}
		cmd, _ := m.handleAction(tea.KeyPressMsg{}, a)
		return cmd
	case "extra":
		for _, c := range paletteCommands {
			if c.id == id {
				return c.run(m)
			}
		}
	case "cmd":
		if i, err := strconv.Atoi(id); err == nil {
			return m.requestUserCommand(i)
		}
	}
	return nil
}

// keyDisplay writes a key the way people read it: "ctrl+shift+f11" -> "Ctrl+Shift+F11".
func keyDisplay(k string) string {
	if k == "" {
		return ""
	}
	parts := strings.Split(k, "+")
	for i, p := range parts {
		switch {
		case p == "": // the key is "+" itself
		case len(p) == 1:
			parts[i] = strings.ToUpper(p)
		case p == "pgup":
			parts[i] = "PgUp"
		case p == "pgdown":
			parts[i] = "PgDn"
		case strings.HasPrefix(p, "f") && len(p) <= 3:
			parts[i] = strings.ToUpper(p)
		default:
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "+")
}
