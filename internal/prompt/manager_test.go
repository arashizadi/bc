package prompt

import "testing"

func TestManagerLifecycle_Table(t *testing.T) {
	tests := []struct {
		name  string
		run   func(*Manager)
		check func(*testing.T, Manager)
	}{
		{
			name: "open basic prompt",
			run:  func(m *Manager) { m.Open(KindCreate, "Create", "foo") },
			check: func(t *testing.T, m Manager) {
				if !m.Active() || m.Kind != KindCreate || m.Title != "Create" || m.Input != "foo" || m.ConfirmMode {
					t.Fatalf("unexpected manager state: %#v", m)
				}
			},
		},
		{
			name: "open confirm prompt",
			run:  func(m *Manager) { m.OpenConfirm(KindDelete, "Delete?", []string{"No", "Yes"}, 1) },
			check: func(t *testing.T, m Manager) {
				if !m.Active() || m.Kind != KindDelete || !m.ConfirmMode || len(m.Options) != 2 || m.Selected != 1 {
					t.Fatalf("unexpected manager state: %#v", m)
				}
			},
		},
		{
			name: "open confirm clamps selection",
			run:  func(m *Manager) { m.OpenConfirm(KindDelete, "Delete?", []string{"No", "Yes"}, 9) },
			check: func(t *testing.T, m Manager) {
				if m.Selected != 0 {
					t.Fatalf("expected clamped selected=0, got %d", m.Selected)
				}
			},
		},
		{
			name: "close resets state",
			run:  func(m *Manager) { m.Open(KindCreate, "Create", "foo"); m.Close() },
			check: func(t *testing.T, m Manager) {
				if m.Active() || m.Kind != KindNone || m.Title != "" || m.Input != "" || m.ConfirmMode || len(m.Options) != 0 || m.Selected != 0 {
					t.Fatalf("unexpected manager state after close: %#v", m)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var m Manager
			tc.run(&m)
			tc.check(t, m)
		})
	}
}
