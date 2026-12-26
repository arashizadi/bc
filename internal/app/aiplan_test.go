package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/aichat"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// chatModel opens the AI chat in root with a recording provider.
func chatModel(t *testing.T, root string) (model, *recordingAI) {
	t.Helper()
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	rec := &recordingAI{}
	m.openAIChat()
	m.ai, m.aiEvents = rec, make(chan tea.Msg, 8)
	m.aiLog = nil
	return m, rec
}

func TestAI_AttachmentsAreExplicitAndShown(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "notes.md"), "# plan\nship it")
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "src", "main.go"), "package main")
	m, rec := chatModel(t, root)
	m.prompts.Close()
	m.aiShareFolder = false
	sendChat(t, &m, "no attachments yet")
	if len(rec.reqs[0].Attachments) != 0 {
		t.Fatal("nothing is attached unless the user attaches it")
	}
	for _, n := range []string{"notes.md", "blob.bin", "src"} {
		cursorTo(t, &m, n)
		m.toggleLocalSelection()
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt})
	m = next.(model)
	if len(m.aiAttach) != 3 {
		t.Fatalf("Alt+A attaches the selection: %v (%s)", m.aiAttach, m.status)
	}
	m.openAIChat()
	if v := ansi.Strip(m.renderAIChatModal()); !strings.Contains(v, "src/, blob.bin, notes.md") {
		t.Fatalf("the header lists what will be sent:\n%s", v)
	}
	sendChat(t, &m, "summarize")
	got := rec.reqs[1].Attachments
	if len(got) != 2 || got[1].Name != "notes.md" || got[1].Content != "# plan\nship it" || got[0].Kind != "folder" || !strings.Contains(got[0].Content, "main.go") {
		t.Fatalf("attachments %+v", got)
	}
	log := ""
	for _, l := range m.aiLog {
		log += l.text + "\n"
	}
	if !strings.Contains(log, "blob.bin: binary, not sent") {
		t.Fatalf("a skipped attachment is reported:\n%s", log)
	}
	if len(m.aiAttach) != 0 {
		t.Fatal("attachments go once")
	}
	m.aiAttach = []aiAttachment{{path: filepath.Join(root, "notes.md")}}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if m = next.(model); len(m.aiAttach) != 0 {
		t.Fatal("Ctrl+D removes attachments")
	}
}

func planFixture(t *testing.T) (model, *recordingAI, string) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "A")
	writeFile(t, filepath.Join(root, "b.txt"), "B")
	writeFile(t, filepath.Join(root, "x.txt"), "X")
	writeFile(t, filepath.Join(root, "old.log"), "L")
	writeFile(t, filepath.Join(root, "keep", "k.txt"), "K")
	m, rec := chatModel(t, root)
	m.cfg.ProtectedPaths = []string{filepath.Join(root, "keep")}
	rec.plan = &aichat.Plan{ID: "toolu_1", Summary: "Tidy the folder", Operations: []aichat.PlanOp{
		{Op: "mkdir", To: "docs"},
		{Op: "move", From: "a.md", To: "docs"},
		{Op: "rename", From: "b.txt", To: "c.txt"},
		{Op: "rename", From: "x.txt", To: "c.txt"},    // taken by the step before
		{Op: "copy", From: "missing.txt", To: "docs"}, // does not exist
		{Op: "trash", From: "keep"},                   // protected (config)
		{Op: "trash", From: "old.log"},
	}}
	sendChat(t, &m, "tidy up")
	if m.prompts.Kind != prompt.KindAIPlan {
		t.Fatalf("a proposed plan opens for review, got %q", m.prompts.Kind)
	}
	return m, rec, root
}

func TestAIPlan_DryRunChecksThenApplies(t *testing.T) {
	m, rec, root := planFixture(t)
	want := []struct {
		on      bool
		problem bool
	}{{true, false}, {true, false}, {true, false}, {false, true}, {false, true}, {false, true}, {true, false}}
	for i, w := range want {
		it := m.aiPlanItems[i]
		if it.on != w.on || (it.problem != "") != w.problem {
			t.Errorf("op %d (%s %s→%s): on=%v problem=%q", i, it.op.Op, it.op.From, it.op.To, it.on, it.problem)
		}
	}
	view := ansi.Strip(m.renderPlanReview())
	for _, s := range []string{"Tidy the folder", "new folder docs", "move a.md → docs", "the new name is taken", "does not exist", "protected", "4 of 7"} {
		if !strings.Contains(view, s) {
			t.Errorf("review lacks %q:\n%s", s, view)
		}
	}
	// Turn off the trash step, then apply.
	for range 6 {
		next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		m = next.(model)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = next.(model)
	if m.aiPlanItems[6].on {
		t.Fatal("Space turns an operation off")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "docs", "a.md")); err != nil {
		t.Fatalf("mkdir then move: %s", m.status)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "c.txt")); string(b) != "B" {
		t.Fatal("rename")
	}
	for _, kept := range []string{"x.txt", "old.log"} {
		if _, err := os.Stat(filepath.Join(root, kept)); err != nil {
			t.Fatalf("%s must be untouched", kept)
		}
	}
	if got := rec.outcomes["toolu_1"]; !strings.Contains(got, "applied 3 of 7") || !strings.Contains(got, "3 completed") {
		t.Fatalf("outcome for the model: %q", got)
	}
}

func TestAIPlan_RejectChangesNothing(t *testing.T) {
	m, rec, root := planFixture(t)
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	if m.prompts.Kind != prompt.KindAIChat || len(m.jobs) != 0 {
		t.Fatalf("Esc rejects and returns to the chat: %q", m.prompts.Kind)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatal("a rejected plan changes nothing")
	}
	if !strings.Contains(rec.outcomes["toolu_1"], "rejected") {
		t.Fatalf("outcome %q", rec.outcomes["toolu_1"])
	}
}

func TestAIPlan_RemoteFolderOnlyReviews(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	items := m.resolvePlan(&aichat.Plan{Summary: "x", Operations: []aichat.PlanOp{{Op: "mkdir", To: "a"}}}, "ssh://tool:docker,web,,,,|/app")
	if items[0].on || items[0].problem == "" {
		t.Fatal("plans for remote folders are shown but cannot run")
	}
}
