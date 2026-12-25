package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Windows Terminal binds some keys bc uses (F11 toggles fullscreen), and a bound key never
// reaches the program running inside it. These helpers find Windows Terminal's settings,
// report whether a key is still bound, and unbind it the documented way: an entry
// {"id": null, "keys": "<key>"} in "keybindings" disables a default binding.

// wtSettingsFiles lists the Windows Terminal settings files that exist (stable, Preview,
// and the unpackaged build).
func wtSettingsFiles() []string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return nil
	}
	candidates := []string{
		filepath.Join(local, "Packages", "Microsoft.WindowsTerminal_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(local, "Packages", "Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(local, "Microsoft", "Windows Terminal", "settings.json"),
	}
	var out []string
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// inWindowsTerminal reports whether bc runs inside a Windows Terminal tab.
func inWindowsTerminal() bool { return os.Getenv("WT_SESSION") != "" }

// stripJSONC removes // and /* */ comments and trailing commas, which Windows Terminal's
// settings allow, so encoding/json can read the file.
func stripJSONC(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) // Notepad may add a byte order mark
	out := make([]byte, 0, len(b))
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			if i < len(b) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
		case c == ']' || c == '}':
			// Drop trailing commas (all of them) before the closing bracket.
			for {
				j := len(out) - 1
				for j >= 0 && (out[j] == ' ' || out[j] == '\t' || out[j] == '\r' || out[j] == '\n') {
					j--
				}
				if j < 0 || out[j] != ',' {
					break
				}
				out = append(out[:j], out[j+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

// wtKeyUnbound reports whether settings disable the default binding of key.
func wtKeyUnbound(settings []byte, key string) (bool, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(stripJSONC(settings), &doc); err != nil {
		return false, err
	}
	for _, section := range []string{"keybindings", "actions"} {
		var entries []map[string]json.RawMessage
		if raw, ok := doc[section]; ok {
			if err := json.Unmarshal(raw, &entries); err != nil {
				continue
			}
		}
		for _, e := range entries {
			if !keysInclude(e["keys"], key) {
				continue
			}
			id, hasID := e["id"]
			cmd, hasCmd := e["command"]
			switch {
			case hasID && string(bytes.TrimSpace(id)) == "null":
				return true, nil
			case hasCmd && (string(bytes.TrimSpace(cmd)) == "null" || string(bytes.TrimSpace(cmd)) == `"unbound"`):
				return true, nil
			case hasID || hasCmd:
				return false, nil // the user bound the key to another command
			}
		}
	}
	return false, nil
}

func keysInclude(raw json.RawMessage, key string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return strings.EqualFold(strings.TrimSpace(one), key)
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, k := range many {
			if strings.EqualFold(strings.TrimSpace(k), key) {
				return true
			}
		}
	}
	return false
}

// wtUnbindKey returns settings with {"id": null, "keys": key} added at the start of the
// top-level "keybindings" array (created when missing). Everything else in the file,
// comments included, is kept as it was.
func wtUnbindKey(settings []byte, key string) ([]byte, error) {
	if _, err := wtKeyUnbound(settings, key); err != nil {
		return nil, fmt.Errorf("settings are not valid JSON: %w", err)
	}
	entry := fmt.Sprintf(`{ "id": null, "keys": %q }`, key)
	rootOpen, arrOpen, arrEmpty, keys := scanJSONCTop(settings, "keybindings")
	switch {
	case rootOpen < 0:
		return nil, errors.New("settings do not contain a JSON object")
	case keys > 1:
		return nil, errors.New(`settings name "keybindings" more than once`)
	case keys == 1 && arrOpen < 0:
		return nil, errors.New(`"keybindings" in the settings is not a list`)
	}
	var out bytes.Buffer
	switch {
	case arrOpen >= 0:
		out.Write(settings[:arrOpen+1])
		out.WriteString("\n        " + entry)
		if !arrEmpty {
			out.WriteString(",")
		}
		out.Write(settings[arrOpen+1:])
	default:
		out.Write(settings[:rootOpen+1])
		out.WriteString("\n    \"keybindings\": [\n        " + entry + "\n    ]")
		if !jsoncObjectEmpty(settings[rootOpen+1:]) {
			out.WriteString(",")
		}
		out.Write(settings[rootOpen+1:])
	}
	return out.Bytes(), nil
}

// scanJSONCTop finds the offset of the root '{' and, for the top-level member name, the
// offset of its '[', whether that array is empty, and how often the member appears.
// Offsets are -1 when not found.
func scanJSONCTop(b []byte, name string) (rootOpen, arrOpen int, arrEmpty bool, keys int) {
	rootOpen, arrOpen = -1, -1
	depth := 0
	lastKey := ""
	expectValue := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if depth == 1 && !expectValue {
				lastKey = string(b[i+1 : min(j, len(b))])
			}
			expectValue = false
			i = j
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
		case c == ':':
			expectValue = depth == 1
			if depth == 1 && lastKey == name {
				keys++
			}
		case c == '{' || c == '[':
			if depth == 0 && c == '{' && rootOpen < 0 {
				rootOpen = i
			}
			if depth == 1 && c == '[' && expectValue && lastKey == name && arrOpen < 0 {
				arrOpen = i
				arrEmpty = jsoncArrayEmpty(b[i+1:])
			}
			expectValue = false
			depth++
		case c == '}' || c == ']':
			depth--
		case c == ',':
			expectValue = false
		}
	}
	return rootOpen, arrOpen, arrEmpty, keys
}

// jsoncArrayEmpty reports whether the text after '[' closes the array before any value.
func jsoncArrayEmpty(rest []byte) bool {
	return firstSignificant(rest) == ']'
}

func jsoncObjectEmpty(rest []byte) bool {
	return firstSignificant(rest) == '}'
}

func firstSignificant(b []byte) byte {
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
		default:
			return c
		}
	}
	return 0
}

// unbindWTKey unbinds key in the Windows Terminal settings file at path, keeping a backup
// next to it. It reports false when the key was already unbound.
func unbindWTKey(path, key string) (changed bool, backup string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, "", err
	}
	if done, err := wtKeyUnbound(data, key); err != nil {
		return false, "", err
	} else if done {
		return false, "", nil
	}
	out, err := wtUnbindKey(data, key)
	if err != nil {
		return false, "", err
	}
	backup = path + ".bak-bc-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(backup, data, 0o644); err != nil {
		return false, "", fmt.Errorf("back up %s: %w", path, err)
	}
	// Windows Terminal watches this file and reloads it; write in place (no rename) so the
	// package's file permissions stay as they are.
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return false, backup, err
	}
	return true, backup, nil
}

// wtKeyHintMsg carries the startup check of Windows Terminal key bindings.
type wtKeyHintMsg struct{ bound bool }

// wtKeyHintCmd checks, off the UI thread, whether Windows Terminal still swallows F11.
func wtKeyHintCmd() tea.Cmd {
	if !inWindowsTerminal() {
		return nil
	}
	return func() tea.Msg {
		for _, f := range wtSettingsFiles() {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			if ok, err := wtKeyUnbound(data, "f11"); err == nil && !ok {
				return wtKeyHintMsg{bound: true}
			}
		}
		return wtKeyHintMsg{}
	}
}
