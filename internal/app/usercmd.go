package app

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/integration"
	"github.com/arash/bc/internal/journal"
	"github.com/arash/bc/internal/prompt"
)

// userCommandDoneMsg reports a finished user command (RFC G7).
type userCommandDoneMsg struct {
	Name   string
	Output string
	Err    error
}

// userCommandForKey returns the index of the configured command bound to key.
func (m model) userCommandForKey(key string) (int, bool) {
	for i, c := range m.cfg.Commands {
		if c.Key != "" && normalizeKey(c.Key) == key && len(c.Run) > 0 {
			return i, true
		}
	}
	return 0, false
}

// requestUserCommand runs command i, asking first when it is marked confirm.
func (m *model) requestUserCommand(i int) tea.Cmd {
	if i < 0 || i >= len(m.cfg.Commands) {
		return nil
	}
	c := m.cfg.Commands[i]
	if c.Confirm {
		m.pendingUserCommand = i
		m.openConfirm(prompt.KindUserCommand, uiText("m_title_run_command", map[string]any{"Name": c.Name}, "Run "+c.Name+"?"),
			[]string{uiText("m_opt_no", nil, "No"), uiText("m_opt_yes", nil, "Yes")}, 0)
		return nil
	}
	return m.runUserCommand(c)
}

// openUserCommandPalette lists all configured commands.
func (m *model) openUserCommandPalette() {
	if len(m.cfg.Commands) == 0 {
		m.status = uiText("m_status_no_user_commands", nil, "No user commands configured (config.yaml: commands)")
		return
	}
	opts := make([]string, len(m.cfg.Commands))
	for i, c := range m.cfg.Commands {
		opts[i] = c.Name
		if c.Key != "" {
			opts[i] += "  [" + c.Key + "]"
		}
	}
	m.openConfirm(prompt.KindUserCommandPalette, uiText("m_title_user_commands", nil, "User commands"), opts, 0)
}

// userCommandVars builds placeholder values from the current panes.
func (m *model) userCommandVars() (map[string][]string, error) {
	p := m.active()
	if p.Path == myComputerPath || strings.HasPrefix(p.Path, "ssh://") || strings.HasPrefix(p.Path, "remote://") {
		return nil, errors.New(uiText("m_err_user_command_local_only", nil, "User commands run in local folders only"))
	}
	vars := map[string][]string{"dir": {p.Path}, "other": {m.otherPane().Path}}
	paths := m.operablePaths()
	vars["paths"] = paths
	if e, ok := m.currentEntry(); ok && m.isOperableEntry(p, e) {
		vars["path"] = []string{e.Path}
		vars["name"] = []string{e.Name}
	} else {
		vars["path"] = []string{p.Path}
		vars["name"] = []string{filepath.Base(p.Path)}
	}
	return vars, nil
}

func (m *model) runUserCommand(c config.UserCommand) tea.Cmd {
	vars, err := m.userCommandVars()
	if err != nil {
		m.status = err.Error()
		return nil
	}
	bin, err := exec.LookPath(c.Run[0])
	if err != nil {
		m.status = uiText("m_err_user_command_missing", map[string]any{"Name": c.Name, "Bin": c.Run[0]}, c.Run[0]+" not found")
		return nil
	}
	cmd := exec.Command(bin, integration.ExpandArgs(c.Run[1:], vars, false)...)
	cmd.Dir = vars["dir"][0]
	name := c.Name
	m.status = uiText("m_status_user_command_started", map[string]any{"Name": name}, "Running "+name)
	if c.Terminal {
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return userCommandDoneMsg{Name: name, Err: err} })
	}
	return func() tea.Msg {
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		err := cmd.Run()
		return userCommandDoneMsg{Name: name, Output: out.String(), Err: err}
	}
}

// handleUserCommandDone shows the outcome: the last output line, or the error.
func (m *model) handleUserCommandDone(msg userCommandDoneMsg) {
	last := ""
	if lines := strings.Split(strings.TrimSpace(msg.Output), "\n"); len(lines) > 0 {
		last = strings.TrimSpace(lines[len(lines)-1])
	}
	if msg.Err != nil {
		m.status = uiText("m_status_user_command_failed", map[string]any{"Name": msg.Name, "Error": msg.Err.Error(), "Output": last}, msg.Name+" failed: "+msg.Err.Error())
	} else {
		m.status = uiText("m_status_user_command_done", map[string]any{"Name": msg.Name, "Output": last}, msg.Name+" finished")
	}
	m.opHistory = append(m.opHistory, "command "+msg.Name+": "+m.status)
	entry := journal.Entry{Kind: "command", Source: msg.Name, Status: journal.StatusOK, Done: 1, Total: 1}
	if msg.Err != nil {
		entry.Status, entry.Error, entry.Done = journal.StatusFailed, msg.Err.Error(), 0
	}
	m.record(entry)
	m.refreshAll()
}
