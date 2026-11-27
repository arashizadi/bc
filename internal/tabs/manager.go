package tabs

import "strconv"

type NavTab struct {
	Name      string   `json:"name"`
	LeftPath  string   `json:"left_path"`
	RightPath string   `json:"right_path"`
	Paths     []string `json:"paths,omitzero"` // every pane, left to right (multi-pane)
}

type Manager struct {
	Items  []NavTab
	Active int
}

// New creates a tabs manager initialized with a single navigation tab.
func New(leftPath, rightPath string) Manager {
	return Manager{Items: []NavTab{{Name: "Tab 1", LeftPath: leftPath, RightPath: rightPath}}}
}

// Current returns the active navigation tab.
func (m *Manager) Current() *NavTab {
	if len(m.Items) == 0 {
		return nil
	}
	if m.Active < 0 || m.Active >= len(m.Items) {
		m.Active = 0
	}
	return &m.Items[m.Active]
}

// Add appends a navigation tab and makes it active.
func (m *Manager) Add(leftPath, rightPath string) {
	name := "Tab " + strconv.Itoa(len(m.Items)+1)
	m.Items = append(m.Items, NavTab{Name: name, LeftPath: leftPath, RightPath: rightPath})
	m.Active = len(m.Items) - 1
}

// CloseActive closes the active tab while keeping at least one tab alive.
func (m *Manager) CloseActive() {
	if len(m.Items) <= 1 {
		return
	}
	m.Items = append(m.Items[:m.Active], m.Items[m.Active+1:]...)
	if m.Active >= len(m.Items) {
		m.Active = len(m.Items) - 1
	}
}

// Next advances active tab focus clockwise.
func (m *Manager) Next() {
	if len(m.Items) == 0 {
		return
	}
	m.Active = (m.Active + 1) % len(m.Items)
}

// Prev moves active tab focus counter-clockwise.
func (m *Manager) Prev() {
	if len(m.Items) == 0 {
		return
	}
	m.Active--
	if m.Active < 0 {
		m.Active = len(m.Items) - 1
	}
}
