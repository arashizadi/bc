package app

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/termpane"
	uv "github.com/charmbracelet/ultraviolet"
)

type termUpdateMsg struct{ t *termpane.Terminal }
type termExitedMsg struct{ t *termpane.Terminal }

// waitTerm delivers the next screen update or the shell's exit.
func waitTerm(t *termpane.Terminal) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.Exited:
			return termExitedMsg{t}
		case <-t.Updates:
			return termUpdateMsg{t}
		}
	}
}

// termSize is the area the terminal occupies: everything between the header and status.
func (m model) termSize() (w, h int) {
	return max(10, m.width), max(3, m.paneRows()+paneChrome)
}

// toggleTerminal swaps the panes for an embedded shell (RFC K4), starting it on first use
// in the active folder. The shell keeps running while the panes are shown.
func (m *model) toggleTerminal() tea.Cmd {
	if m.termFocus {
		m.termFocus = false
		m.status = uiText("m_status_terminal_hidden", nil, "Terminal hidden (Ctrl+O to return)")
		return nil
	}
	if m.term == nil {
		dir := m.active().Path
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			dir, _ = os.UserHomeDir()
		}
		w, h := m.termSize()
		t, err := termpane.Start(termpane.DefaultShell(), dir, w, h)
		if err != nil {
			m.status = uiText("m_err_terminal_start", map[string]any{"Error": err.Error()}, "Cannot start terminal: "+err.Error())
			return nil
		}
		m.term = t
		m.termFocus = true
		m.status = uiText("m_status_terminal_shown", nil, "Terminal (Ctrl+O returns to panes)")
		return waitTerm(t)
	}
	m.termFocus = true
	m.status = uiText("m_status_terminal_shown", nil, "Terminal (Ctrl+O returns to panes)")
	return nil
}

// handleTerminalKey forwards a key to the shell unless it is the toggle key.
func (m *model) handleTerminalKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.resolveAction(msg) == ActionToggleTerminal {
		return m.toggleTerminal()
	}
	m.term.SendKey(uv.Key(msg))
	return nil
}

func (m *model) handleTermMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case termUpdateMsg:
		if msg.t != m.term {
			return nil, true
		}
		return waitTerm(msg.t), true
	case termExitedMsg:
		if msg.t == m.term {
			m.term.Close()
			m.term = nil
			m.termFocus = false
			m.status = uiText("m_status_terminal_exited", nil, "Shell exited")
			m.refreshAll()
		}
		return nil, true
	}
	return nil, false
}

// renderTerminal draws the emulated screen padded to the terminal area.
func (m model) renderTerminal() string {
	w, h := m.termSize()
	lines := strings.Split(m.term.Render(), "\n")
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = ansiTruncatePad(lines[i], w)
	}
	return strings.Join(lines[:h], "\n")
}
