package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestNotify_OnlyLongJobsInTheBackground(t *testing.T) {
	var shown []string
	prev := notifySystem
	notifySystem = func(title, body string) { shown = append(shown, body) }
	t.Cleanup(func() { notifySystem = prev })
	m := newTestModel(t, t.TempDir(), t.TempDir())
	if m.notifyDone(time.Minute, "done") != nil || len(shown) != 0 {
		t.Fatal("no notification while the terminal has focus")
	}
	next, _ := m.Update(tea.BlurMsg{})
	m = next.(model)
	if m.notifyDone(time.Second, "quick") != nil {
		t.Fatal("short jobs do not notify")
	}
	cmd := m.notifyDone(time.Minute, "4 items copied\x1b]52;c;x\x07")
	if cmd == nil || len(shown) != 1 || strings.ContainsAny(shown[0], "\x1b\x07") {
		t.Fatalf("expected a clean notification, got %v %q", cmd, shown)
	}
	m.cfg.Notify = "off"
	if m.notifyDone(time.Minute, "x") != nil {
		t.Fatal("notify: off")
	}
	next, _ = m.Update(tea.FocusMsg{})
	m = next.(model)
	m.cfg.Notify = ""
	if m.notifyDone(time.Minute, "x") != nil {
		t.Fatal("focus came back")
	}
}
