package app

import (
	"path"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/clipboard"
)

// clipboardWrite is replaced in tests so they never touch the real clipboard.
var clipboardWrite = clipboard.Write

// copyPaths puts the selected (or cursor) items' full paths, or just their names, on the
// clipboard, one per line. Remote items are written as user@host:/path, ready for scp.
// Over SSH the text goes through the terminal (OSC 52) so it lands on the user's own
// computer; locally the system clipboard is used, with OSC 52 as the fallback.
func (m *model) copyPaths(namesOnly bool) tea.Cmd {
	paths := m.operablePaths()
	if len(paths) == 0 {
		if p := m.active(); p.Path != myComputerPath {
			paths = []string{p.Path} // nothing selectable: the folder itself
		}
	}
	if len(paths) == 0 {
		m.status = uiText("m_status_nothing_to_copy", nil, "Nothing to copy")
		return nil
	}
	lines := make([]string, 0, len(paths))
	for _, p := range paths {
		lines = append(lines, m.clipboardForm(p, namesOnly))
	}
	text := strings.Join(lines, "\n")
	what := uiText("m_status_copied_paths", map[string]any{"Count": len(lines), "Names": namesOnly, "Text": safeName(lines[0])}, "Copied")
	if clipboard.Remote() {
		m.status = what + uiText("m_status_copied_via_terminal", nil, " (through the terminal)")
		return tea.SetClipboard(text)
	}
	if err := clipboardWrite(text); err != nil {
		m.status = what + uiText("m_status_copied_via_terminal", nil, " (through the terminal)")
		return tea.SetClipboard(text)
	}
	m.status = what
	return nil
}

// clipboardForm is how one path is written to the clipboard.
func (m *model) clipboardForm(p string, nameOnly bool) string {
	if strings.HasPrefix(p, "ssh://") {
		if c, rp, ok := m.resolveSSHPanePath(p); ok {
			if nameOnly {
				return path.Base(rp)
			}
			if isToolConn(c) {
				return toolPathSpec(c, rp)
			}
			return sshTarget(c) + ":" + rp
		}
	}
	if isArcPath(p) || strings.HasPrefix(p, kubeScheme) {
		// Never bc's own notation, which means nothing outside it.
		if nameOnly {
			return path.Base(filepath.ToSlash(p[strings.LastIndexByte(p, '|')+1:]))
		}
		return displayPath(p)
	}
	if nameOnly {
		return filepath.Base(p)
	}
	return p
}
