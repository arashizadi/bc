package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/remote/sshtest"
)

// drive runs cmd in the background (like Bubble Tea would) and services authentication
// prompts through the real UI path until cmd's message arrives, which it then applies.
func drive(t *testing.T, m *model, cmd tea.Cmd, answer func(q remote.Question) string) {
	t.Helper()
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev := <-m.authEvents:
			next, _ := m.Update(ev)
			*m = next.(model)
			q := ev.(authAskMsg).Q
			if q.Kind == remote.AskHostKey {
				if m.prompts.Kind != prompt.KindAuth || !m.prompts.ConfirmMode {
					t.Fatalf("host key question should be a yes/no prompt, got %q", m.prompts.Kind)
				}
				m.prompts.Selected = 1 // Yes
			} else {
				if !m.promptSecret {
					t.Fatal("password prompt must be masked")
				}
				m.prompts.Input = answer(q)
				if v := m.promptField(60).View(); strings.Contains(v, m.prompts.Input) {
					t.Fatalf("secret visible in render: %q", v)
				}
			}
			next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			*m = next.(model)
		case msg := <-done:
			next, _ := m.Update(msg)
			*m = next.(model)
			return
		case <-deadline:
			t.Fatal("remote command did not finish")
		}
	}
}

// relist returns the background listing for the remote (right) pane, as refreshAll would.
func relist(m *model) tea.Cmd {
	m.pendingCmds = nil
	return m.remoteListCmd(m.panes[1].Path)
}

func TestRemote_NativeBrowseCopyRenameDelete(t *testing.T) {
	host, port := sshtest.Start(t)
	remote.UseAgent = false
	t.Cleanup(func() { remote.UseAgent = true })
	kh := filepath.Join(t.TempDir(), "known_hosts")
	prev := remote.KnownHostsPath
	remote.KnownHostsPath = func() string { return kh }
	t.Cleanup(func() { remote.KnownHostsPath = prev })
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	local := t.TempDir()
	writeFile(t, filepath.Join(local, "hello.txt"), "hi there")
	m := newTestModel(t, local, local)
	prof := remote.Profile{Name: "test", Type: "ssh", Host: host, Port: port, User: "bc", Backend: "native"}
	m.cfg.Connections = []remote.Profile{prof}
	answer := func(remote.Question) string { return sshtest.Password }

	// Connect the right pane: the listing runs in the background and prompts via the UI.
	m.activePane = 1
	if !m.navigateToSSHProfile(prof, true) {
		t.Fatalf("navigate failed: %s", m.status)
	}
	if !m.panes[1].Loading {
		t.Fatal("remote pane should show a loading state while listing")
	}
	drive(t, &m, relist(&m), answer)
	if m.panes[1].Error != "" || m.panes[1].Loading {
		t.Fatalf("listing failed: %q", m.panes[1].Error)
	}
	if !strings.HasPrefix(m.panes[1].Path, "ssh://") || strings.HasSuffix(m.panes[1].Path, "|~") {
		t.Fatalf("home should resolve to an absolute path: %q", m.panes[1].Path)
	}
	if b, _ := os.ReadFile(kh); len(b) == 0 {
		t.Fatal("accepted host key should be recorded")
	}

	// Copy local -> remote through the background job (native upload with progress).
	m.activePane = 0
	cursorTo(t, &m, "hello.txt")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if !strings.Contains(m.status, "Completed") {
		t.Fatalf("upload job: %q", m.status)
	}
	m.activePane = 1
	drive(t, &m, relist(&m), answer) // refreshAll re-lists the remote pane
	cursorTo(t, &m, "hello.txt")

	// Rename and preview on the remote side use the pooled connection (no prompts).
	// Both run in the background and report back through a message.
	m.beginRename()
	m.prompts.Input = "renamed.txt"
	m.pendingCmds = nil
	m.submitPrompt()
	if len(m.pendingCmds) != 1 || !strings.Contains(m.status, "Renaming") {
		t.Fatalf("remote rename should run in the background: %q", m.status)
	}
	drive(t, &m, m.pendingCmds[0], answer)
	if !strings.Contains(m.status, "Renamed to renamed.txt") {
		t.Fatalf("rename result: %q", m.status)
	}
	drive(t, &m, relist(&m), answer)
	cursorTo(t, &m, "renamed.txt")
	drive(t, &m, m.openRemoteFilePreview(m.panes[1].Entries[m.panes[1].Cursor].Path), answer)
	if !strings.Contains(strings.Join(m.previewLines, "\n"), "hi there") {
		t.Fatalf("remote preview: %v", m.previewLines)
	}
	m.prompts.Close()

	// Copy remote -> local, then delete the remote file.
	writeFile(t, filepath.Join(local, "renamed.txt"), "existing")
	m.queuePolicy = ops.ConflictRename
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(local, "renamed (1).txt")); string(b) != "hi there" {
		t.Fatalf("download with keep-both: %q (%s)", b, m.status)
	}
	drive(t, &m, relist(&m), answer)
	cursorTo(t, &m, "renamed.txt")
	m.requestDelete(false)
	m.confirmDelete()
	pumpJob(t, &m, nil)
	drive(t, &m, relist(&m), answer)
	for _, e := range m.panes[1].Entries {
		if e.Name == "renamed.txt" {
			t.Fatalf("remote delete did not remove the file (%s)", m.status)
		}
	}
}

func TestRemote_MetricsForConnectedHosts(t *testing.T) {
	host, port := sshtest.Start(t)
	remote.UseAgent = false
	t.Cleanup(func() { remote.UseAgent = true })
	kh := filepath.Join(t.TempDir(), "known_hosts")
	prev := remote.KnownHostsPath
	remote.KnownHostsPath = func() string { return kh }
	t.Cleanup(func() { remote.KnownHostsPath = prev })

	prof := remote.Profile{Name: "m", Host: host, Port: port, Backend: "native"}
	pool := remote.NewPool()
	defer pool.Close()
	probes := []connectionProbe{{Name: "m"}}
	attachRemoteMetrics(probes, []remote.Profile{prof}, pool)
	if probes[0].Metrics != nil {
		t.Fatal("metrics must not dial a new connection")
	}
	ask := func(_ context.Context, q remote.Question) (string, error) {
		if q.Kind == remote.AskHostKey {
			return "yes", nil
		}
		return sshtest.Password, nil
	}
	if _, err := pool.Get(context.Background(), connectionKey(prof), prof, ask); err != nil {
		t.Fatal(err)
	}
	attachRemoteMetrics(probes, []remote.Profile{prof}, pool)
	if probes[0].Metrics == nil || probes[0].Metrics.CPUs != 4 {
		t.Fatalf("metrics not collected: %+v", probes[0].Metrics)
	}
}
