package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/arashizadi/bc/internal/safeexec"
)

// "Open in VS Code" (Alt+V) and "Open a terminal here" (Alt+T) start the program detached,
// in the folder (or on the file) under the cursor.

// startDetached starts argv without waiting; tests replace it.
var startDetached = func(dir string, argv ...string) error {
	cmd := safeexec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	ownConsole(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// lookFirst returns the first installed program among names.
var lookFirst = func(names ...string) (string, bool) {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, true
		}
	}
	return "", false
}

// cursorTarget is the item under the cursor, or the pane's folder.
func (m *model) cursorTarget() (path string, isDir bool) {
	if e, ok := m.currentEntry(); ok && e.Name != ".." && m.isOperableEntry(m.active(), e) {
		return e.Path, e.IsDir
	}
	return m.active().Path, true
}

// openInCode opens the cursor item in VS Code (or Cursor / VSCodium). Remote folders open
// through VS Code's Remote-SSH extension.
func (m *model) openInCode() {
	code, ok := lookFirst("code", "code-insiders", "cursor", "codium")
	if !ok {
		m.status = uiText("m_status_no_code", nil, "VS Code (code) is not installed or not on PATH")
		return
	}
	target, isDir := m.cursorTarget()
	var args []string
	switch {
	case strings.HasPrefix(target, "ssh://"):
		c, rp, ok := m.resolveSSHPanePath(target)
		if !ok {
			return
		}
		if isToolConn(c) {
			m.status = uiText("m_status_open_here_unsupported", nil, "This place cannot be opened in another program")
			return
		}
		if !isDir {
			rp = filepathDirSlash(rp)
		}
		args = []string{"--remote", "ssh-remote+" + sshTarget(c), rp}
	case !filepath.IsAbs(target):
		m.status = uiText("m_status_open_here_unsupported", nil, "This place cannot be opened in another program")
		return
	case isDir:
		args = []string{target}
	default:
		args = []string{"--goto", target}
	}
	if err := startDetached("", append([]string{code}, args...)...); err != nil {
		m.status = uiText("m_status_open_failed", map[string]any{"Error": err.Error()}, "Could not start: "+err.Error())
		return
	}
	m.status = uiText("m_status_opened_in_code", map[string]any{"Path": safeName(displayPath(target))}, "Opened in VS Code")
}

func filepathDirSlash(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "/"
}

// openTerminalHere opens a new terminal window or tab in the cursor folder.
func (m *model) openTerminalHere() {
	dir, isDir := m.cursorTarget()
	if !isDir {
		dir = filepath.Dir(dir)
	}
	if !filepath.IsAbs(dir) {
		m.status = uiText("m_status_open_here_unsupported", nil, "This place cannot be opened in another program")
		return
	}
	argv, err := terminalCommand(dir)
	if err == nil {
		err = startDetached(dir, argv...)
	}
	if err != nil {
		m.status = uiText("m_status_open_failed", map[string]any{"Error": err.Error()}, "Could not start: "+err.Error())
		return
	}
	m.status = uiText("m_status_terminal_opened", map[string]any{"Path": safeName(dir)}, "Opened a terminal in "+dir)
}

// terminalCommand picks a terminal for this system.
func terminalCommand(dir string) ([]string, error) {
	switch runtime.GOOS {
	case "windows":
		if wt, ok := lookFirst("wt"); ok {
			// A tab in the current window. wt splits its command line at ";".
			return []string{wt, "-w", "0", "new-tab", "-d", strings.ReplaceAll(dir, ";", `\;`)}, nil
		}
		// These start in their working directory, which is dir.
		if sh, ok := lookFirst("pwsh", "powershell"); ok {
			return []string{sh, "-NoExit"}, nil
		}
		return []string{"cmd"}, nil
	case "darwin":
		return []string{"open", "-a", "Terminal", dir}, nil
	}
	if t := os.Getenv("TERMINAL"); t != "" {
		if p, ok := lookFirst(t); ok {
			return []string{p}, nil // started with its working directory set to dir
		}
	}
	if p, ok := lookFirst("x-terminal-emulator", "gnome-terminal", "konsole", "xfce4-terminal", "kitty", "alacritty", "wezterm", "foot", "xterm"); ok {
		return []string{p}, nil
	}
	return nil, errors.New(uiText("m_err_no_terminal", nil, "no terminal program found (set $TERMINAL)"))
}
