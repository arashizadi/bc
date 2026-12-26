package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

func pasteInto(t *testing.T, m *model, text string) {
	t.Helper()
	next, _ := m.Update(tea.PasteMsg{Content: text})
	*m = next.(model)
}

func TestSearchReplace_AnchorsMeanTheLine(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "one\r\nfoo\r\nfoo bar\r\n", "b.txt": "x\nfoo"}, `^foo$`, "baz", true, false)
	if len(m.searchResults) != 2 {
		t.Fatalf("hits = %+v", m.searchResults)
	}
	m.applySearchReplaceSelected()
	if got := read(t, filepath.Join(root, "a.txt")); got != "one\r\nbaz\r\nfoo bar\r\n" {
		t.Fatalf("replace selected: %q", got)
	}
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "b.txt")); got != "x\nbaz" {
		t.Fatalf("replace all: %q (%s)", got, m.status)
	}

	m, root = replaceModel(t, map[string]string{"c.txt": "a \r\n\r\nb\r\n"}, `\s*$`, ";", true, false)
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "c.txt")); got != "a;\r\n;\r\nb;\r\n" {
		t.Fatalf("line endings must stay: %q", got)
	}
}

func TestReplaceSelected_ChecksTheMatchIsStillThere(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "old text\n"}, "old", "new", false, false)
	writeFile(t, filepath.Join(root, "a.txt"), "precious\n")
	m.applySearchReplaceSelected()
	if got := read(t, filepath.Join(root, "a.txt")); got != "precious\n" {
		t.Fatalf("replaced other text: %q", got)
	}
}

func TestSearch_LateAnswersAndAdvertisedKeys(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "foo\n")
	m := newTestModel(t, root, root)
	m.openSearchPrompt()
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = next.(model)
	late := cmd()
	pressKey(t, &m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	next, _ = m.Update(late)
	if m = next.(model); len(m.searchResults) != 0 {
		t.Fatal("an answer for a deleted query was shown")
	}
	m.openSearchPrompt()
	next, _ = m.Update(late)
	if m = next.(model); len(m.searchResults) != 0 {
		t.Fatal("an answer for an earlier search was shown")
	}
	pressKey(t, &m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.searchCase {
		t.Fatal("Ctrl+E switches match case, as the window says")
	}
	m.searchQuery, m.searchReplace, m.searchMode = "foo", "bar", true
	m.refreshSearchResults()
	pressKey(t, &m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if m.replacePlan == nil {
		t.Fatalf("Ctrl+A replaces all, as the window says (%s)", m.status)
	}
	m.prompts.Close()
	m.active().Path = "ssh://x/home"
	m.openSearchPrompt()
	if m.prompts.Active() || !strings.Contains(m.status, "on this computer") {
		t.Fatalf("a remote folder cannot be searched: %q", m.status)
	}
}

func TestPaste_IsTextNeverKeys(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	m := newTestModel(t, root, root)
	for _, word := range []string{"left", "delete", "enter", "a  b"} {
		m.openPrompt(prompt.KindCreate, "Create", "")
		pasteInto(t, &m, word+"\r\n")
		if m.prompts.Kind != prompt.KindCreate || m.prompts.Input != word {
			t.Fatalf("pasting %q gave %q (%s)", word, m.prompts.Input, m.prompts.Kind)
		}
	}
	m.openConfirm(prompt.KindExit, "Exit?", []string{"No", "Yes"}, 1)
	pasteInto(t, &m, "y")
	if m.quitRequested || m.prompts.Kind != prompt.KindExit {
		t.Fatal("pasting answered the question")
	}
	reply := make(chan authReply, 1)
	m.prompts.Close()
	next, _ := m.Update(authAskMsg{Q: remote.Question{Kind: remote.AskPassword, Text: "Password", Secret: true}, Reply: reply})
	m = next.(model)
	pasteInto(t, &m, " two  spaces \n")
	pressKey(t, &m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if r := <-reply; r.Answer != " two  spaces " {
		t.Fatalf("password changed: %q", r.Answer)
	}
}

func TestConfirm_YMeansYesOrIsTyped(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.openConfirm(prompt.KindExit, "Exit?", []string{"No", "Yes"}, 0)
	next, _ := m.handleConfirmKey(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if next == nil || !m.quitRequested {
		t.Fatal("y answers yes")
	}
	m.quitRequested = false
	m.cmdHistory = []string{"/yellow", "/blue"}
	m.openCommandHistory()
	pressKey(t, &m, tea.KeyPressMsg{Code: 'y', Text: "y"})
	if m.prompts.Kind != prompt.KindCmdHistory || m.cmdHistFilter != "y" {
		t.Fatalf("y is typed into the filter: %q %q", m.prompts.Kind, m.cmdHistFilter)
	}
	pressKey(t, &m, tea.KeyPressMsg{Code: 'é', Text: "é"})
	m.handleCommandHistoryBackspace()
	if m.cmdHistFilter != "y" {
		t.Fatalf("filter = %q", m.cmdHistFilter)
	}
}

func TestPickScore_ComparesCharacters(t *testing.T) {
	if pickScore("Ĺondon", "9") != 0 { // Ĺ is U+0139: its low byte is "9"
		t.Fatal("matched a different character")
	}
	if pickScore("größe messen", "gßm") == 0 {
		t.Fatal("letters in order should match")
	}
}

func TestTargets_DrivesAndServerPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("drive letters")
	}
	m := newTestModel(t, t.TempDir(), t.TempDir())
	if got, err := m.resolvePathInput("C:"); err != nil || got != `C:\` {
		t.Fatalf("C: = %q %v", got, err)
	}
	if got := m.resolveOpTarget("C:"); got != `C:\` {
		t.Fatalf("target C: = %q", got)
	}
	c := remote.Profile{Name: "srv", Type: "ssh", User: "u", Host: "h", Port: 22}
	m.cfg.Connections = []remote.Profile{c}
	m.active().Path = buildSSHPanePath(connectionKey(c), "/home/u")
	if got := m.resolveOpTarget("/tmp"); got != buildSSHPanePath(connectionKey(c), "/tmp") {
		t.Fatalf("/tmp in a remote pane = %q", got)
	}
}
