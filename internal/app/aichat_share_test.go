package app

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/aichat"
	"github.com/arashizadi/bc/internal/prompt"
)

// recordingAI records what would be sent and can propose a plan.
type recordingAI struct {
	sent     []string
	reqs     []aichat.Request
	plan     *aichat.Plan // returned by the next Send
	outcomes map[string]string
}

func (r *recordingAI) Send(_ context.Context, req aichat.Request, onText func(string)) (*aichat.Plan, error) {
	r.sent = append(r.sent, req.Text)
	r.reqs = append(r.reqs, req)
	onText("ok")
	p := r.plan
	r.plan = nil
	return p, nil
}
func (r *recordingAI) PlanOutcome(id, outcome string) {
	if r.outcomes == nil {
		r.outcomes = map[string]string{}
	}
	r.outcomes[id] = outcome
}
func (r *recordingAI) Name() string { return "test" }

func sendChat(t *testing.T, m *model, text string) {
	t.Helper()
	m.prompts.Input = text
	cmd := m.sendAI()
	for cmd != nil {
		msg := cmd()
		var c tea.Cmd
		c, _ = m.handleAIMsg(msg)
		if _, done := msg.(aiDoneMsg); done {
			break
		}
		cmd = c
	}
}

func TestAIChat_FolderSharingIsVisibleAndToggles(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	m.width, m.height = 160, 40
	rec := &recordingAI{}
	m.openAIChat()
	m.ai, m.aiEvents = rec, make(chan tea.Msg, 8)
	m.aiLog = nil
	if m.prompts.Kind != prompt.KindAIChat || !m.aiShareFolder {
		t.Fatal("chat should open with folder sharing on by default")
	}
	if v := m.renderAIChatModal(); !strings.Contains(v, "folder path") {
		t.Fatalf("header must say what is sent:\n%s", v)
	}
	sendChat(t, &m, "hello")
	if len(rec.sent) != 1 || !strings.Contains(rec.sent[0], "Current folder in bc:") {
		t.Fatalf("sent %q", rec.sent)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	m = next.(model)
	if m.aiShareFolder {
		t.Fatal("Ctrl+F should stop sharing the folder")
	}
	if v := m.renderAIChatModal(); !strings.Contains(v, "messages only") {
		t.Fatalf("header should show messages-only:\n%s", v)
	}
	sendChat(t, &m, "again")
	if len(rec.sent) != 2 || strings.Contains(rec.sent[1], "Current folder") || rec.sent[1] != "again" {
		t.Fatalf("second message should carry no path: %q", rec.sent[1])
	}
}

func TestAIChat_ConfigCanDisableSharing(t *testing.T) {
	off := false
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.AI.ShareFolder = &off
	m.openAIChat()
	if m.aiShareFolder {
		t.Fatal("ai.share_folder: false must be respected")
	}
}
