package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/arashizadi/bc/internal/safeexec"
)

// OpenPath opens a path with the host operating system default opener.
// Paths are passed as discrete arguments (or via ShellExecute on Windows), never through a
// command shell, so file names containing shell metacharacters cannot run commands.
func OpenPath(path string) error {
	if err := openWithOS(path); err != nil {
		return fmt.Errorf("open path: %w", err)
	}
	return nil
}

// terminalEditors run inside the terminal and must take over the TUI while they run.
var terminalEditors = map[string]bool{
	"vi": true, "vim": true, "nvim": true, "view": true, "nano": true, "pico": true, "micro": true,
	"emacs": true, "emacsclient": true, "hx": true, "helix": true, "kak": true, "joe": true, "ne": true,
	"mcedit": true, "less": true, "more": true, "most": true, "bat": true, "ed": true,
}

// Editor is a resolved editor invocation.
type Editor struct {
	Cmd      *exec.Cmd
	Terminal bool // true when the editor needs the terminal (must be run via tea.ExecProcess)
}

// configuredEditor returns the $VISUAL/$EDITOR command line split into fields.
func configuredEditor() []string {
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	return commandFields(editor)
}

// ConfiguredEditor is $VISUAL or $EDITOR as a program and its arguments (nil when unset).
func ConfiguredEditor() []string { return configuredEditor() }

// commandFields splits a command line at spaces, except inside double quotes. A program
// path with spaces works without quotes too when that file exists.
func commandFields(s string) []string {
	if info, err := os.Stat(s); err == nil && !info.IsDir() {
		return []string{s}
	}
	var out []string
	var cur strings.Builder
	quoted, started := false, false
	for _, r := range s {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case (r == ' ' || r == '\t') && !quoted:
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

// EditorFor builds an editor command for path. readOnly adds a read-only flag for editors that
// support one. ok is false when no editor is configured or the editor cannot open read-only.
func EditorFor(path string, readOnly bool) (Editor, bool) {
	return editorFrom(configuredEditor(), path, readOnly)
}

func editorFrom(fields []string, path string, readOnly bool) (Editor, bool) {
	if len(fields) == 0 {
		return Editor{}, false
	}
	bin := fields[0]
	name := editorName(bin)
	args := append([]string(nil), fields[1:]...)
	if readOnly {
		switch name {
		case "vi", "vim", "nvim", "view":
			args = append(args, "-R")
		case "nano", "pico":
			args = append(args, "-v")
		case "less", "more", "most", "bat":
		default:
			return Editor{}, false
		}
	}
	args = append(args, path)
	return Editor{Cmd: safeexec.Command(bin, args...), Terminal: IsTerminalEditor(bin)}, true
}

// IsTerminalEditor reports whether an editor binary runs inside the terminal.
func IsTerminalEditor(bin string) bool {
	return terminalEditors[editorName(bin)]
}

func editorName(bin string) string {
	// Both separators everywhere: under WSL, EDITOR may name a Windows program.
	name := strings.ToLower(bin[strings.LastIndexAny(bin, `/\`)+1:])
	switch ext := filepath.Ext(name); ext {
	case ".exe", ".cmd", ".bat":
		return strings.TrimSuffix(name, ext)
	}
	return name
}

// TerminalEditorCommand returns the editor command line to run on a remote host (default vi).
func TerminalEditorCommand() string {
	fields := configuredEditor()
	if len(fields) == 0 || !IsTerminalEditor(fields[0]) {
		return "vi"
	}
	return strings.Join(fields, " ")
}
