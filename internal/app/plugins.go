package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/integration"
	"github.com/arash/bc/internal/plugin"
)

// Plugins (see internal/plugin and docs/PLUGINS.md) add commands to the Ctrl+R palette
// and the command palette, previewers to the preview window, and hooks that run after
// operations finish.

// pluginsDir is where plugins live; tests point it elsewhere.
var pluginsDir = func() string {
	d, err := config.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "plugins")
}

// loadPlugins reads the installed plugins and adds their commands.
func (m *model) loadPlugins() {
	dir := pluginsDir()
	if dir == "" {
		return
	}
	m.plugins, m.pluginErrs = plugin.LoadAll(dir, m.cfg.Plugins.Disabled)
	for _, err := range m.pluginErrs {
		log.Warn("plugins", "error", err)
	}
	for _, p := range m.plugins {
		for _, c := range p.Commands {
			c.Plugin, c.PluginDir = p.Name, p.Dir
			m.cfg.Commands = append(m.cfg.Commands, c)
		}
	}
}

// pluginEnv passes placeholder values to plugin programs as BC_* variables, the safe way
// for scripts to read file names.
func pluginEnv(vars map[string][]string) []string {
	env := os.Environ()
	for k, v := range vars {
		env = append(env, "BC_"+strings.ToUpper(k)+"="+strings.Join(v, "\n"))
	}
	return env
}

// pluginArgv expands placeholders in a plugin command line, including its program
// ("{plugin}/script.sh"), and finds the program.
func pluginArgv(run []string, vars map[string][]string) (string, []string, error) {
	argv := integration.ExpandArgs(run, vars, false)
	if len(argv) == 0 {
		return "", nil, fmt.Errorf("empty command")
	}
	bin := argv[0]
	if !filepath.IsAbs(bin) && !strings.ContainsAny(bin, `/\`) {
		p, err := exec.LookPath(bin)
		if err != nil {
			return "", nil, err
		}
		bin = p
	}
	return bin, argv[1:], nil
}

// Previewers.

// pluginPreviewMsg carries a previewer's output for an open preview.
type pluginPreviewMsg struct {
	Seq    int
	Path   string
	Plugin string
	Lines  []string
	Err    error
}

// previewerFor returns the first plugin previewer for a local file.
func (m model) previewerFor(path string) (plugin.Previewer, plugin.Manifest, bool) {
	for _, p := range m.plugins {
		for _, pv := range p.Previewers {
			if pv.Matches(path) {
				return pv, p, true
			}
		}
	}
	return plugin.Previewer{}, plugin.Manifest{}, false
}

// previewMaxOutput bounds what a previewer may print.
const previewMaxOutput = 512 << 10

// pluginPreviewCmd runs a previewer in the background.
func pluginPreviewCmd(seq int, path string, pv plugin.Previewer, p plugin.Manifest) tea.Cmd {
	vars := map[string][]string{
		"path": {path}, "name": {filepath.Base(path)}, "dir": {filepath.Dir(path)}, "plugin": {p.Dir},
	}
	return func() tea.Msg {
		msg := pluginPreviewMsg{Seq: seq, Path: path, Plugin: p.Name}
		bin, args, err := pluginArgv(pv.Run, vars)
		if err != nil {
			msg.Err = err
			return msg
		}
		ctx, cancel := context.WithTimeout(context.Background(), plugin.TimeoutOr(pv.Timeout, 3*time.Second))
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = filepath.Dir(path)
		cmd.Env = pluginEnv(vars)
		cmd.WaitDelay = time.Second
		var out, errOut bytes.Buffer
		cmd.Stdout = &limitedWriter{w: &out, n: previewMaxOutput}
		cmd.Stderr = &limitedWriter{w: &errOut, n: 4 << 10}
		if err := cmd.Run(); err != nil {
			if s := strings.TrimSpace(errOut.String()); s != "" {
				err = fmt.Errorf("%w: %s", err, firstLine(s))
			}
			msg.Err = err
			return msg
		}
		text := strings.TrimRight(strings.ReplaceAll(out.String(), "\r\n", "\n"), "\n")
		for l := range strings.SplitSeq(text, "\n") {
			msg.Lines = append(msg.Lines, compactSGR(keepSGR(l)))
		}
		return msg
	}
}

// limitedWriter keeps the first n bytes and discards the rest (the program keeps running
// and is not blocked on a full pipe).
type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return safeLine(strings.TrimSpace(l))
}

// applyPluginPreview shows a previewer's output (Tab shows the file itself), or falls back
// to the built-in preview when the previewer failed.
func (m *model) applyPluginPreview(msg pluginPreviewMsg) tea.Cmd {
	if msg.Seq != m.previewReqSeq || msg.Path != m.previewPath {
		return nil
	}
	meta := uiText("preview_meta_previewer", map[string]any{"Plugin": msg.Plugin}, "Previewer: "+msg.Plugin)
	if msg.Err != nil {
		m.previewMeta = append(m.previewMeta, meta+" — "+uiText("preview_previewer_failed", map[string]any{"Error": safeLine(msg.Err.Error())}, "failed: "+msg.Err.Error()))
		return richPreviewCmd(msg.Seq, m.previewPath, m.previewName, m.previewSource, m.previewBodyWidth(), richDark.Load())
	}
	m.previewMeta = append(m.previewMeta, meta)
	if len(msg.Lines) == 0 {
		msg.Lines = []string{mutedText(uiText("preview_previewer_empty", nil, "(the previewer printed nothing)"))}
	}
	m.previewRendered = msg.Lines
	m.previewMode = previewMarkdown // "rendered": no line numbers, Tab shows the source
	m.previewLines = msg.Lines
	m.previewScroll = 0
	return nil
}

// Hooks.

// runHooks starts the hooks for a finished operation. kind is copy, move, delete, ...;
// paths are the finished sources; target is the destination folder, if any.
func (m *model) runHooks(kind, status string, paths []string, target string) {
	if len(m.plugins) == 0 {
		return
	}
	dir := m.active().Path
	if !filepath.IsAbs(dir) {
		dir, _ = os.UserHomeDir()
	}
	for _, p := range m.plugins {
		for _, h := range p.Hooks {
			if !h.Fires(kind) {
				continue
			}
			vars := map[string][]string{
				"event": {kind}, "status": {status}, "paths": paths, "target": {target},
				"dir": {dir}, "other": {m.otherPane().Path}, "plugin": {p.Dir},
			}
			name := uiText("hook_run_name", map[string]any{"Plugin": p.Name, "Event": kind}, p.Name+" ("+kind+" hook)")
			if c := m.startBackgroundCommand(name, h.Run, vars, dir, plugin.TimeoutOr(h.Timeout, time.Minute), true); c != nil {
				m.pendingCmds = append(m.pendingCmds, c)
			}
		}
	}
}

// Listing.

// showPlugins lists installed plugins, what they add, and load problems.
func (m *model) showPlugins() {
	var lines []string
	if len(m.plugins) == 0 && len(m.pluginErrs) == 0 {
		lines = append(lines, uiText("plugins_none", map[string]any{"Dir": pluginsDir()}, "No plugins installed. A plugin is a folder with a plugin.yaml in "+pluginsDir()))
	}
	for _, p := range m.plugins {
		head := p.Name
		if p.Version != "" {
			head += " " + p.Version
		}
		if p.Description != "" {
			head += " — " + p.Description
		}
		lines = append(lines, head, "  "+p.Dir)
		for _, c := range p.Commands {
			l := "  command   " + c.Name
			if c.Key != "" {
				l += "  [" + c.Key + "]"
			}
			lines = append(lines, l)
		}
		for _, pv := range p.Previewers {
			lines = append(lines, "  preview   "+strings.Join(pv.Match, " ")+"  → "+strings.Join(pv.Run, " "))
		}
		for _, h := range p.Hooks {
			lines = append(lines, "  hook      after "+strings.Join(h.On, ", ")+"  → "+strings.Join(h.Run, " "))
		}
		lines = append(lines, "")
	}
	for _, err := range m.pluginErrs {
		lines = append(lines, uiText("plugins_error", map[string]any{"Error": err.Error()}, "error: "+err.Error()))
	}
	m.openPreviewText("plugins://", uiText("plugins_title", nil, "Plugins"), lines, []string{
		uiText("plugins_meta_dir", map[string]any{"Dir": pluginsDir()}, "Folder: "+pluginsDir()),
	})
}
