package tabs

import "strconv"

// NewTab builds a tab showing paths, one per pane (at least two).
func NewTab(name string, paths []string) NavTab {
	t := NavTab{Name: name}
	t.SetPaths(paths)
	return t
}

// NewManager creates a manager with a single tab showing paths.
func NewManager(paths []string) Manager {
	return Manager{Items: []NavTab{NewTab("Tab 1", paths)}}
}

// AllPaths returns the folder of every pane in the tab. Tabs saved before multi-pane
// support only carry the left and right paths.
func (t NavTab) AllPaths() []string {
	if len(t.Paths) >= 2 {
		return append([]string(nil), t.Paths...)
	}
	return []string{t.LeftPath, t.RightPath}
}

// SetPaths records the folder of every pane; LeftPath/RightPath mirror the first two so
// older builds can still read the session.
func (t *NavTab) SetPaths(paths []string) {
	t.Paths = append([]string(nil), paths...)
	if len(paths) > 0 {
		t.LeftPath = paths[0]
	}
	if len(paths) > 1 {
		t.RightPath = paths[1]
	}
}

// AddPaths appends a tab showing paths and makes it active.
func (m *Manager) AddPaths(paths []string) {
	m.Items = append(m.Items, NewTab("Tab "+strconv.Itoa(len(m.Items)+1), paths))
	m.Active = len(m.Items) - 1
}
