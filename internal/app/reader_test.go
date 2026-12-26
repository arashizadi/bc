package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
	"go.yaml.in/yaml/v3"
)

// fakeReaders makes the named programs run the test binary as a "reader" (see helperMain).
func fakeReaders(t *testing.T, mode string, names ...string) {
	t.Helper()
	exe := testBinary(t)
	prev := lookReader
	t.Cleanup(func() { lookReader = prev })
	lookReader = func(name string) (string, error) {
		if slices.Contains(names, name) {
			return exe, nil
		}
		return "", exec.ErrNotFound
	}
	t.Setenv("BC_TEST_HELPER", mode)
}

func previewOf(t *testing.T, name, content string, rules map[string]config.ReaderRule) model {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	writeFile(t, p, content)
	m := newTestModel(t, root, root)
	m.width, m.height = 120, 40
	m.cfg.Readers = rules
	return applyAll(t, m, m.openFilePreview(p))
}

func TestReader_RendersMarkdownPreview(t *testing.T) {
	fakeReaders(t, "reader", "md-reader")
	m := previewOf(t, "a.md", "# title\n", nil)
	text := ansi.Strip(m.renderFilePreviewModal())
	for _, want := range []string{"read by reader print|--style|dark|--width|" + "106", "# TITLE", "md-reader"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m = next.(model); !strings.Contains(ansi.Strip(m.renderFilePreviewModal()), "# title") {
		t.Error("Tab shows the source")
	}
	// A new size renders again, once, for the width at the end.
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 90, Height: 40})
	m = next.(model)
	next, cmd2 := m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	if m = applyAll(t, next.(model), tea.Batch(cmd, cmd2)); !strings.Contains(ansi.Strip(m.previewRendered[0]), "|--width|66|") {
		t.Errorf("after a resize: %q", m.previewRendered[0])
	}
}

func TestReader_ConfiguredProgramGetsThePath(t *testing.T) {
	fakeReaders(t, "reader", "mybat")
	m := previewOf(t, "a.go", "package a\n", map[string]config.ReaderRule{"*": {Preview: []string{"mybat", "-n", "{path}"}}})
	if got := ansi.Strip(m.previewLines[0]); !strings.Contains(got, "read by reader -n|") || !strings.Contains(got, "a.go") {
		t.Fatalf("first line %q", got)
	}
}

func TestReader_FallsBackAndSaysWhy(t *testing.T) {
	for _, c := range []struct {
		name, mode string
		rules      map[string]config.ReaderRule
		note       string // in the file details; "" when there is nothing to report
	}{
		{"md-reader is not installed", "reader", nil, ""},
		{"a configured one is not installed", "reader", map[string]config.ReaderRule{".md": {Preview: []string{"glow"}}}, "not installed"},
		{"it fails", "fail", map[string]config.ReaderRule{".md": {Preview: []string{"works"}}}, "boom"},
		{"builtin", "reader", map[string]config.ReaderRule{"*": {Preview: []string{"builtin"}}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeReaders(t, c.mode, "works")
			m := previewOf(t, "a.md", "some *text*\n", c.rules)
			view := ansi.Strip(m.renderFilePreviewModal())
			if !strings.Contains(view, "text") {
				t.Errorf("the text is not shown:\n%s", view)
			}
			meta := strings.Join(m.previewMeta, "\n")
			if c.note == "" && strings.Contains(meta, "Reader: ") || !strings.Contains(meta, c.note) {
				t.Errorf("details:\n%s", meta)
			}
		})
	}
}

func TestReader_ReadOnlyCommand(t *testing.T) {
	root := t.TempDir()
	md, code, bin := filepath.Join(root, "a.md"), filepath.Join(root, "a.go"), filepath.Join(root, "a.bin")
	wide := filepath.Join(root, "utf16.txt")
	writeFile(t, md, "# x")
	writeFile(t, code, "package a")
	writeFile(t, bin, "\x00\x01")
	writeFile(t, wide, "\xff\xfeh\x00i\x00")
	fakeReaders(t, "reader", "md-reader", "less", "gui")
	star := map[string]config.ReaderRule{"*": {Terminal: []string{"less", "-R"}}}
	for _, c := range []struct {
		name     string
		rules    map[string]config.ReaderRule
		path     string
		args     string // "" when the editor or the system opens the file
		terminal bool
		fails    bool
	}{
		{"markdown", nil, md, "view|" + md, true, false},
		{"code", nil, code, "view|--source|" + code, true, false},
		{"utf-16", nil, wide, "view|--source|" + wide, true, false},
		{"binary", nil, bin, "", false, false},
		{"star", star, code, "-R|" + code, true, false},
		{"star leaves binary files alone", star, bin, "", false, false},
		{"rule for binary files", map[string]config.ReaderRule{".bin": {Terminal: []string{"less"}}}, bin, bin, true, false},
		{"own window", map[string]config.ReaderRule{".md": {Command: []string{"gui", "--ro={path}"}}}, md, "--ro=" + md, false, false},
		{"second choice", map[string]config.ReaderRule{".md": {Terminal: []string{"nope"}, Command: []string{"gui"}}}, md, md, false, false},
		{"editor", map[string]config.ReaderRule{"*": {Terminal: []string{"editor"}}}, md, "", false, false},
		{"missing", map[string]config.ReaderRule{"*": {Terminal: []string{"nope"}}}, md, "", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := model{cfg: config.Config{Readers: c.rules}}
			cmd, terminal, err := m.readOnlyCommand(c.path)
			got := ""
			if cmd != nil {
				got = strings.Join(cmd.Args[1:], "|")
			}
			if got != c.args || terminal != c.terminal || (err != nil) != c.fails {
				t.Errorf("got %q terminal=%v err=%v", got, terminal, err)
			}
		})
	}
}

func TestReader_EnterInPreviewOpensItAndClosingSaysSo(t *testing.T) {
	fakeReaders(t, "reader", "md-reader")
	m := previewOf(t, "a.md", "# x\n", nil)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	if cmd == nil || m.prompts.Kind == prompt.KindFilePreview && m.prompts.Active() {
		t.Fatalf("Enter should hand the terminal to the reader (cmd %v, status %q)", cmd != nil, m.status)
	}
	next, _ = m.Update(editorDoneMsg{Path: "a.md", Reader: "md-reader"})
	if m = next.(model); m.status != "Closed a.md" {
		t.Fatalf("status %q", m.status)
	}
}

func TestInfoPane_RendersMarkdownAndFollowsChanges(t *testing.T) {
	fakeReaders(t, "reader", "md-reader")
	root := t.TempDir()
	p := filepath.Join(root, "a.md")
	writeFile(t, p, "first\n")
	m := newTestModel(t, root, root)
	m = applyAll(t, m, func() tea.Msg { return tea.WindowSizeMsg{Width: 120, Height: 34} })
	m.panes[1].Mode = paneModeInfo
	cursorTo(t, &m, "a.md")
	nop := func() tea.Msg { return layerExpiredMsg{} }
	m = applyAll(t, m, nop)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "FIRST") {
		t.Fatalf("the pane should show the rendered file:\n%s", view)
	}
	writeFile(t, p, "second version\n")
	m.refreshAll()
	cursorTo(t, &m, "a.md")
	next, cmd := m.Update(layerExpiredMsg{})
	m = next.(model)
	if !strings.Contains(strings.Join(m.infoCache.Body, "\n"), "FIRST") {
		t.Error("the old text stays until the new one is rendered")
	}
	if m = applyAll(t, m, cmd); !strings.Contains(strings.Join(m.infoCache.Body, "\n"), "SECOND VERSION") {
		t.Errorf("a changed file is rendered again: %q", m.infoCache.Body)
	}
	// Moving on before the delay is over starts nothing.
	key := m.infoCache.asked
	m.infoCache = infoView{}
	if m.startInfoRender(key) != nil {
		t.Error("a file the cursor left must not be rendered")
	}
}

func TestExampleConfig_ReadersParse(t *testing.T) {
	// The commented examples must be valid once uncommented.
	var lines []string
	in := false
	for l := range strings.Lines(exampleConfig) {
		switch {
		case strings.HasPrefix(l, "readers:"):
			in = true
		case in && strings.TrimSpace(l) == "":
			in = false
		case in:
			l = strings.Replace(l, "# ", "", 1)
		}
		if in {
			lines = append(lines, l)
		}
	}
	var cfg config.Config
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "")), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Readers) != 2 || len(cfg.Readers["*"].Terminal) == 0 || len(cfg.Readers[".md"].Preview) == 0 {
		t.Fatalf("%+v", cfg.Readers)
	}
}

func TestReader_FilesInArchivesOpenAsACopy(t *testing.T) {
	root := t.TempDir()
	zp := filepath.Join(root, "a.zip")
	makeZip(t, zp, map[string]string{"docs/readme.md": "# bundle", "tool.exe": "MZ\x00\x01"})
	m := newTestModel(t, root, root)
	open := func(inner string) remoteDownloadedMsg {
		cmd, err := m.openInEditor(arcPath(zp, inner), true)
		if err != nil || cmd == nil {
			t.Fatalf("%s: cmd=%v err=%v", inner, cmd != nil, err)
		}
		return cmd().(remoteDownloadedMsg)
	}
	msg := open("docs/readme.md")
	if msg.Err != nil {
		t.Fatal(msg.Err)
	}
	t.Cleanup(func() { os.RemoveAll(filepath.Dir(msg.Local)) })
	if b, err := os.ReadFile(msg.Local); err != nil || string(b) != "# bundle" || filepath.Base(msg.Local) != "readme.md" {
		t.Fatalf("copy %s: %q %v", msg.Local, b, err)
	}
	if msg := open("tool.exe"); msg.Err == nil {
		t.Error("a program in an archive must not be handed to the system")
	} else if _, err := os.Stat(filepath.Dir(msg.Local)); err == nil {
		t.Error("the refused copy should be removed")
	}
	if _, err := m.openInEditor(arcPath(zp, "docs/readme.md"), false); err == nil {
		t.Error("editing inside an archive should be refused")
	}
}
