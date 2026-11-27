package tabs

import "testing"

func TestManager_Table(t *testing.T) {
	tests := []struct {
		name  string
		run   func(*Manager)
		check func(*testing.T, *Manager)
	}{
		{
			name: "new and current",
			run:  func(m *Manager) { *m = New("/a", "/b") },
			check: func(t *testing.T, m *Manager) {
				c := m.Current()
				if c == nil || c.LeftPath != "/a" || c.RightPath != "/b" || m.Active != 0 {
					t.Fatalf("bad current tab: %#v / %#v", c, m)
				}
			},
		},
		{
			name: "add and next prev",
			run: func(m *Manager) {
				*m = New("/a", "/b")
				m.Add("/c", "/d")
				m.Prev()
				m.Next()
			},
			check: func(t *testing.T, m *Manager) {
				if len(m.Items) != 2 || m.Active != 1 {
					t.Fatalf("unexpected manager state: %#v", m)
				}
			},
		},
		{
			name: "close active keeps at least one",
			run: func(m *Manager) {
				*m = New("/a", "/b")
				m.CloseActive()
				m.Add("/c", "/d")
				m.CloseActive()
			},
			check: func(t *testing.T, m *Manager) {
				if len(m.Items) != 1 {
					t.Fatalf("expected one tab remaining, got %d", len(m.Items))
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var m Manager
			tc.run(&m)
			tc.check(t, &m)
		})
	}
}
