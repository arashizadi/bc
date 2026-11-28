package app

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/atomicfile"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/session"
	"github.com/arash/bc/internal/tabs"
)

// Named workspaces (Alt+W): the tabs, the panes (paths and info panes), the layout and
// the focus, saved under a name and brought back in one step. They live in
// workspaces.json next to the session file; "bc --workspace NAME" starts in one.

type workspace struct {
	Name  string        `json:"name"`
	Saved time.Time     `json:"saved"`
	State session.State `json:"state"`
}

func (m model) workspacesPath() string {
	if m.cfg.SessionPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(m.cfg.SessionPath), "workspaces.json")
}

func loadWorkspaces(path string) ([]workspace, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ws []workspace
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, fmt.Errorf("workspaces.json: %w", err)
	}
	return ws, nil
}

func saveWorkspaces(path string, ws []workspace) error {
	if path == "" {
		return errors.New("no place to save workspaces")
	}
	slices.SortFunc(ws, func(a, b workspace) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	b, err := json.Marshal(ws, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, b, 0o644)
}

// sessionState is a snapshot of the window: what the session file and workspaces keep.
func (m *model) sessionState() session.State {
	m.syncCurrentPathsToTab()
	st := session.State{
		LeftPath: m.panes[0].Path, RightPath: m.panes[1].Path, ActivePane: m.activePane, ShowHidden: m.cfg.ShowHidden,
		Tabs: slices.Clone(m.navTabs.Items), ActiveTab: m.navTabs.Active, Layout: m.currentLayout(),
		Panes: m.panePaths(), PrevPane: m.prevPane, PanesPerScreen: m.panesPerScreen, Grid: gridSpec(m.grid),
	}
	for _, p := range m.panes {
		st.PaneModes = append(st.PaneModes, p.Mode)
	}
	return st
}

// workspacePath keeps a saved path that can be shown now: remote and cluster places
// (they list in the background), and local folders that still exist.
func workspacePath(p string) (string, bool) {
	switch {
	case p == "":
		return "", false
	case p == myComputerPath || strings.HasPrefix(p, "ssh://") || strings.HasPrefix(p, "remote://") || strings.HasPrefix(p, kubeScheme):
		return p, true
	case isArcPath(p):
		a, _, _ := parseArcPath(p)
		if _, err := os.Stat(a); err != nil {
			return "", false
		}
		return p, true
	}
	return restorablePath(p)
}

// applySessionState brings back a snapshot: panes, tabs, layout and focus.
func (m *model) applySessionState(st session.State) {
	fix := func(paths []string) []string {
		out := make([]string, len(paths))
		for i, raw := range paths {
			p, ok := workspacePath(raw)
			if !ok {
				p = myComputerPath
			}
			out[i] = p
		}
		return out
	}
	st.Panes = fix(st.Panes)
	st.LeftPath, st.RightPath = fix([]string{st.LeftPath})[0], fix([]string{st.RightPath})[0]
	m.restorePanes(st)
	if validLayout(st.Layout) {
		m.layout = st.Layout
	}
	m.navTabs = tabs.NewManager(m.panePaths())
	var restored []tabs.NavTab
	for _, t := range st.Tabs {
		if paths := fix(t.AllPaths()); len(paths) >= 2 {
			restored = append(restored, tabs.NewTab(t.Name, paths))
		}
	}
	if len(restored) > 0 {
		m.navTabs.Items = restored
		m.navTabs.Active = min(max(st.ActiveTab, 0), len(restored)-1)
		m.navTabs.Current().SetPaths(m.panePaths())
	}
	m.activePane = min(max(st.ActivePane, 0), len(m.panes)-1)
	if m.panes[m.activePane].isInfo() {
		m.activePane = m.firstNavPane()
	}
	m.cfg.ShowHidden = st.ShowHidden
	m.refreshAll()
	m.ensurePaneVisible()
}

// openWorkspaceMenu lists saved workspaces, with save and delete.
func (m *model) openWorkspaceMenu() {
	ws, err := loadWorkspaces(m.workspacesPath())
	if err != nil {
		m.status = err.Error()
		return
	}
	items := []pickItem{{Label: uiText("ws_save_as", nil, "Save the current window as a workspace…"), Value: "save"}}
	for _, w := range ws {
		// Plain text: dialog options are sanitized, so a color code would show up as "[90m".
		label := safeName(w.Name) + "   " + workspaceSummary(w)
		if w.Name == m.workspace {
			label = "● " + label
		}
		items = append(items, pickItem{Label: label, Value: "open:" + w.Name})
	}
	if len(ws) > 0 {
		items = append(items, pickItem{Label: uiText("ws_delete", nil, "Delete a workspace…"), Value: "delete"})
	}
	m.openPick(uiText("ws_title", nil, "Workspaces"), items, func(m *model, it pickItem) tea.Cmd {
		switch {
		case it.Value == "save":
			name := m.workspace
			if name == "" {
				name = filepath.Base(m.active().Path)
			}
			m.openPrompt(prompt.KindWorkspaceName, uiText("ws_name_prompt", nil, "Save workspace as"), name)
		case it.Value == "delete":
			m.openWorkspaceDelete(ws)
		default:
			m.openWorkspace(strings.TrimPrefix(it.Value, "open:"))
		}
		return nil
	})
}

// workspaceSummary describes a workspace: "3 tabs · 4 panes · grid · saved 2026-11-27".
func workspaceSummary(w workspace) string {
	panes := len(w.State.Panes)
	if panes == 0 {
		panes = 2
	}
	return uiText("ws_summary", map[string]any{
		"Tabs": max(1, len(w.State.Tabs)), "Panes": panes, "Layout": layoutLabel(w.State.Layout), "Saved": w.Saved.Local().Format("2006-01-02 15:04"),
	}, fmt.Sprintf("%d tabs · %d panes", len(w.State.Tabs), panes))
}

func (m *model) openWorkspaceDelete(ws []workspace) {
	items := make([]pickItem, len(ws))
	for i, w := range ws {
		items[i] = pickItem{Label: safeName(w.Name), Value: w.Name}
	}
	m.openPick(uiText("ws_delete_title", nil, "Delete which workspace?"), items, func(m *model, it pickItem) tea.Cmd {
		m.pendingWorkspace = it.Value
		m.openConfirm(prompt.KindWorkspaceDelete, uiText("ws_delete_confirm", map[string]any{"Name": safeName(it.Value)}, "Delete workspace "+it.Value+"?"),
			[]string{uiText("m_opt_no", nil, "No"), uiText("ws_delete_yes", nil, "Delete")}, 0)
		return nil
	})
}

// validWorkspaceName refuses names that cannot be told apart or shown.
func validWorkspaceName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New(uiText("ws_err_empty", nil, "A workspace needs a name"))
	case len(name) > 64:
		return errors.New(uiText("ws_err_long", nil, "Workspace names are at most 64 characters"))
	case safeName(name) != name:
		return errors.New(uiText("ws_err_chars", nil, "Workspace names cannot contain control characters"))
	}
	return nil
}

// saveWorkspaceAs stores the current window under name (replacing one of that name).
func (m *model) saveWorkspaceAs(name string) {
	name = strings.TrimSpace(name)
	if err := validWorkspaceName(name); err != nil {
		m.status = err.Error()
		return
	}
	path := m.workspacesPath()
	ws, err := loadWorkspaces(path)
	if err != nil {
		m.status = err.Error()
		return
	}
	ws = slices.DeleteFunc(ws, func(w workspace) bool { return w.Name == name })
	ws = append(ws, workspace{Name: name, Saved: time.Now(), State: m.sessionState()})
	if err := saveWorkspaces(path, ws); err != nil {
		m.status = uiText("ws_save_failed", map[string]any{"Error": err.Error()}, "Could not save: "+err.Error())
		return
	}
	m.workspace = name
	m.status = uiText("ws_saved", map[string]any{"Name": name}, "Saved workspace "+name)
}

// openWorkspace switches the window to a saved workspace.
func (m *model) openWorkspace(name string) bool {
	ws, err := loadWorkspaces(m.workspacesPath())
	if err != nil {
		m.status = err.Error()
		return false
	}
	i := slices.IndexFunc(ws, func(w workspace) bool { return w.Name == name })
	if i < 0 {
		names := make([]string, len(ws))
		for j, w := range ws {
			names[j] = w.Name
		}
		m.status = uiText("ws_not_found", map[string]any{"Name": name, "Known": strings.Join(names, ", ")}, "No workspace "+name)
		return false
	}
	m.applySessionState(ws[i].State)
	m.workspace = name
	m.status = uiText("ws_opened", map[string]any{"Name": name}, "Workspace "+name)
	return true
}

// deleteWorkspace removes a saved workspace.
func (m *model) deleteWorkspace(name string) {
	path := m.workspacesPath()
	ws, err := loadWorkspaces(path)
	if err != nil {
		m.status = err.Error()
		return
	}
	n := len(ws)
	ws = slices.DeleteFunc(ws, func(w workspace) bool { return w.Name == name })
	if len(ws) == n {
		return
	}
	if err := saveWorkspaces(path, ws); err != nil {
		m.status = err.Error()
		return
	}
	if m.workspace == name {
		m.workspace = ""
	}
	m.status = uiText("ws_deleted", map[string]any{"Name": name}, "Deleted workspace "+name)
}
