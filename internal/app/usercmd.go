package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/safeexec"
)

// Background user commands run as jobs: their output is kept (the last cmdKeepLines
// lines) and can be watched live from the Ctrl+R palette, Ctrl+X in the output view
// cancels a running one, an optional per-command timeout stops runaway ones, and the exit
// code is reported.

const (
	cmdKeepLines = 2000
	cmdMaxLine   = 16 << 10
	cmdKeepRuns  = 20
	cmdTick      = 250 * time.Millisecond
)

// userCmdRun is one execution of a user command.
type userCmdRun struct {
	id      int
	name    string
	cancel  context.CancelFunc
	started time.Time

	hook bool // a plugin hook: only failures are reported

	mu       sync.Mutex
	lines    []string
	partial  string
	done     bool
	code     int
	err      error
	ended    time.Time
	timedOut bool
}

// Write collects output; stdout and stderr share it from two goroutines.
func (r *userCmdRun) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	text := r.partial + string(p)
	parts := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	r.partial = parts[len(parts)-1]
	for _, l := range parts[:len(parts)-1] {
		r.lines = append(r.lines, safeLine(lastDrawn(l)))
	}
	// A progress bar redraws one line for as long as it runs, and some programs never end
	// a line: keep what a terminal would show, and never more than a screenful of it.
	if i := strings.LastIndexByte(strings.TrimSuffix(r.partial, "\r"), '\r'); i >= 0 {
		r.partial = r.partial[i+1:]
	}
	if len(r.partial) > cmdMaxLine {
		r.lines = append(r.lines, safeLine(strings.ToValidUTF8(r.partial, "")))
		r.partial = ""
	}
	if over := len(r.lines) - cmdKeepLines; over > 0 {
		r.lines = append(r.lines[:0], r.lines[over:]...)
	}
	return len(p), nil
}

// lastDrawn is what a terminal shows of a line redrawn with carriage returns.
func lastDrawn(l string) string {
	l = strings.TrimRight(l, "\r")
	return l[strings.LastIndexByte(l, '\r')+1:]
}

// snapshot returns the output so far (with a trailing partial line).
func (r *userCmdRun) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string(nil), r.lines...)
	if r.partial != "" {
		out = append(out, safeLine(lastDrawn(r.partial)))
	}
	return out
}

// state describes the run for lists and the output view.
func (r *userCmdRun) state() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !r.done:
		return uiText("cmd_state_running", map[string]any{"For": time.Since(r.started).Round(time.Second).String()}, "running")
	case r.timedOut:
		return uiText("cmd_state_timeout", nil, "timed out")
	case errors.Is(r.err, context.Canceled):
		return uiText("cmd_state_canceled", nil, "canceled")
	case r.err != nil && r.code < 0:
		return uiText("cmd_state_failed", map[string]any{"Error": r.err.Error()}, "failed")
	}
	return uiText("cmd_state_exit", map[string]any{"Code": r.code, "For": r.ended.Sub(r.started).Round(100 * time.Millisecond).String()}, "exit")
}

// userCommandDoneMsg reports a finished user command (RFC G7).
type userCommandDoneMsg struct {
	ID   int
	Name string
	Err  error
	Code int
}

// userCmdTickMsg refreshes the output view while a command runs.
type userCmdTickMsg struct{ ID int }

func userCmdTick(id int) tea.Cmd {
	return tea.Tick(cmdTick, func(time.Time) tea.Msg { return userCmdTickMsg{ID: id} })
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

// openUserCommandPalette lists recent runs (newest first; Enter shows their output) and
// the configured commands (Enter runs them).
func (m *model) openUserCommandPalette() {
	if len(m.cfg.Commands) == 0 && len(m.cmdRuns) == 0 {
		m.status = uiText("m_status_no_user_commands", nil, "No user commands configured (config.yaml: commands)")
		return
	}
	var opts []string
	m.paletteRuns = m.paletteRuns[:0]
	for i := len(m.cmdRuns) - 1; i >= 0; i-- {
		r := m.cmdRuns[i]
		opts = append(opts, uiText("cmd_palette_run", map[string]any{"Name": r.name, "State": r.state()}, "▸ "+r.name+" — "+r.state()))
		m.paletteRuns = append(m.paletteRuns, r.id)
	}
	for _, c := range m.cfg.Commands {
		o := c.Name
		if c.Plugin != "" {
			o += " · " + c.Plugin
		}
		if c.Key != "" {
			o += "  [" + c.Key + "]"
		}
		opts = append(opts, o)
	}
	m.openConfirm(prompt.KindUserCommandPalette, uiText("m_title_user_commands", nil, "User commands"), opts, 0)
}

// submitUserCommandPalette shows a run's output or runs a command.
func (m *model) submitUserCommandPalette(sel int) tea.Cmd {
	if sel < len(m.paletteRuns) {
		m.showCommandOutput(m.paletteRuns[sel])
		return nil
	}
	return m.requestUserCommand(sel - len(m.paletteRuns))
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
	if c.PluginDir != "" {
		vars["plugin"] = []string{c.PluginDir}
	}
	name := c.Name
	if c.Terminal {
		bin, args, err := pluginArgv(c.Run, vars)
		if err != nil {
			m.status = uiText("m_err_user_command_missing", map[string]any{"Name": c.Name, "Bin": c.Run[0]}, c.Run[0]+" not found")
			return nil
		}
		cmd := safeexec.Command(bin, args...)
		cmd.Dir = vars["dir"][0]
		cmd.Env = pluginEnv(vars)
		m.status = uiText("m_status_user_command_started", map[string]any{"Name": name}, "Running "+name)
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return userCommandDoneMsg{Name: name, Err: err, Code: exitCodeOf(err)} })
	}
	var timeout time.Duration
	if c.Timeout != "" {
		if d, err := time.ParseDuration(c.Timeout); err == nil && d > 0 {
			timeout = d
		}
	}
	return m.startBackgroundCommand(name, c.Run, vars, vars["dir"][0], timeout, false)
}

// startBackgroundCommand runs argv (placeholders expanded from vars, which are also
// passed as BC_* variables) as a background run whose output the Ctrl+R palette shows.
// hook runs report only failures.
func (m *model) startBackgroundCommand(name string, argv []string, vars map[string][]string, dir string, timeout time.Duration, hook bool) tea.Cmd {
	bin, args, err := pluginArgv(argv, vars)
	if err != nil {
		m.status = uiText("m_err_user_command_missing", map[string]any{"Name": name, "Bin": argv[0]}, argv[0]+" not found")
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
	}
	cmd := safeexec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = pluginEnv(vars)
	cmd.WaitDelay = 3 * time.Second // do not wait forever for output pipes after a kill
	m.cmdSeq++
	run := &userCmdRun{id: m.cmdSeq, name: name, cancel: cancel, started: time.Now(), hook: hook}
	cmd.Stdout, cmd.Stderr = run, run
	m.cmdRuns = append(m.cmdRuns, run)
	if len(m.cmdRuns) > cmdKeepRuns {
		m.cmdRuns = m.cmdRuns[len(m.cmdRuns)-cmdKeepRuns:]
	}
	if !hook {
		m.status = uiText("m_status_user_command_bg", map[string]any{"Name": name}, "Running "+name+" (Ctrl+R shows its output)")
	}
	return tea.Batch(func() tea.Msg {
		err := cmd.Run()
		defer cancel()
		run.mu.Lock()
		run.done, run.err, run.code, run.ended = true, err, exitCodeOf(err), time.Now()
		run.timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		if errors.Is(ctx.Err(), context.Canceled) {
			run.err = context.Canceled
		}
		run.mu.Unlock()
		return userCommandDoneMsg{ID: run.id, Name: name, Err: run.err, Code: run.code}
	}, userCmdTick(run.id))
}

// exitCodeOf returns the process exit code, 0 for success, or -1 when it did not exit
// normally (not started, killed).
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode()
	}
	return -1
}

func (m *model) runByID(id int) *userCmdRun {
	for _, r := range m.cmdRuns {
		if r.id == id {
			return r
		}
	}
	return nil
}

const cmdOutputScheme = "cmd://"

// showCommandOutput opens (or refreshes) the read-only output view of run id.
func (m *model) showCommandOutput(id int) {
	r := m.runByID(id)
	if r == nil {
		return
	}
	lines := r.snapshot()
	if len(lines) == 0 {
		lines = []string{uiText("cmd_no_output", nil, "(no output yet)")}
	}
	meta := []string{
		uiText("cmd_meta_state", map[string]any{"State": r.state()}, "State: "+r.state()),
		uiText("cmd_meta_started", map[string]any{"Time": r.started.Format("15:04:05")}, "Started: "+r.started.Format("15:04:05")),
	}
	path := fmt.Sprintf("%s%d", cmdOutputScheme, id)
	refresh := m.prompts.Kind == prompt.KindFilePreview && m.previewPath == path
	scroll := m.previewScroll
	follow := scroll >= len(m.previewLines)-m.height/2 // stay at the end while following
	m.openPreviewText(path, uiText("cmd_output_title", map[string]any{"Name": r.name}, "Output: "+r.name), lines, meta)
	switch {
	case !refresh:
		m.previewScroll = max(0, len(lines)-m.height/2)
	case follow:
		m.previewScroll = max(0, len(lines)-m.height/2)
	default:
		m.previewScroll = scroll
	}
}

// commandOutputShown returns the run whose output view is open, if any.
func (m *model) commandOutputShown() *userCmdRun {
	if m.prompts.Kind != prompt.KindFilePreview || !strings.HasPrefix(m.previewPath, cmdOutputScheme) {
		return nil
	}
	var id int
	if _, err := fmt.Sscanf(strings.TrimPrefix(m.previewPath, cmdOutputScheme), "%d", &id); err != nil {
		return nil
	}
	return m.runByID(id)
}

// handleUserCmdTick refreshes a visible output view and keeps ticking while the run lives.
func (m *model) handleUserCmdTick(msg userCmdTickMsg) tea.Cmd {
	r := m.runByID(msg.ID)
	if r == nil {
		return nil
	}
	if shown := m.commandOutputShown(); shown == r {
		m.showCommandOutput(r.id)
	}
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done {
		return nil
	}
	return userCmdTick(r.id)
}

// handleUserCommandDone reports the outcome: exit code and the last output line.
func (m *model) handleUserCommandDone(msg userCommandDoneMsg) {
	if r := m.runByID(msg.ID); r != nil && r.hook {
		if msg.Err != nil {
			m.status = uiText("m_status_hook_failed", map[string]any{"Name": msg.Name, "Error": msg.Err.Error()}, msg.Name+" failed")
			m.record(journal.Entry{Kind: "hook", Source: msg.Name, Status: journal.StatusFailed, Error: msg.Err.Error(), Total: 1})
		}
		m.refreshAll()
		return
	}
	last := ""
	if r := m.runByID(msg.ID); r != nil {
		if lines := r.snapshot(); len(lines) > 0 {
			last = strings.TrimSpace(lines[len(lines)-1])
		}
		if m.commandOutputShown() == r {
			m.showCommandOutput(r.id)
		}
	}
	switch {
	case errors.Is(msg.Err, context.Canceled):
		m.status = uiText("m_status_user_command_canceled", map[string]any{"Name": msg.Name}, msg.Name+" canceled")
	case msg.Err != nil:
		m.status = uiText("m_status_user_command_failed", map[string]any{"Name": msg.Name, "Error": msg.Err.Error(), "Code": msg.Code, "Output": last}, msg.Name+" failed: "+msg.Err.Error())
	default:
		m.status = uiText("m_status_user_command_done", map[string]any{"Name": msg.Name, "Output": last}, msg.Name+" finished")
	}
	if r := m.runByID(msg.ID); r != nil {
		r.mu.Lock()
		took := r.ended.Sub(r.started)
		r.mu.Unlock()
		if c := m.notifyDone(took, m.status); c != nil {
			m.pendingCmds = append(m.pendingCmds, c)
		}
	}
	m.opHistory = append(m.opHistory, "command "+msg.Name+": "+m.status)
	entry := journal.Entry{Kind: "command", Source: msg.Name, Status: journal.StatusOK, Done: 1, Total: 1}
	switch {
	case errors.Is(msg.Err, context.Canceled):
		entry.Status, entry.Done = journal.StatusCanceled, 0
	case msg.Err != nil:
		entry.Status, entry.Error, entry.Done = journal.StatusFailed, msg.Err.Error(), 0
	}
	m.record(entry)
	m.refreshAll()
}

// cancelShownCommand stops the command whose output is on screen.
func (m *model) cancelShownCommand() bool {
	r := m.commandOutputShown()
	if r == nil {
		return false
	}
	r.cancel()
	m.status = uiText("m_status_user_command_canceling", map[string]any{"Name": r.name}, "Stopping "+r.name+"...")
	return true
}
