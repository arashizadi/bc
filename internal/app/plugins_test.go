package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/charmbracelet/x/ansi"
	"go.yaml.in/yaml/v3"
)

// installPlugin writes a plugin whose programs are this test binary (see helperMain) and
// points the model at it.
func installPlugin(t *testing.T, m *model, manifest map[string]any) {
	t.Helper()
	dir := t.TempDir()
	b, err := yaml.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "p", "plugin.yaml"), string(b))
	prev := pluginsDir
	pluginsDir = func() string { return dir }
	t.Cleanup(func() { pluginsDir = prev })
	m.loadPlugins()
	if len(m.pluginErrs) > 0 {
		t.Fatalf("plugin errors: %v", m.pluginErrs)
	}
}

func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestPlugins_CommandRunsWithPlaceholdersAndEnv(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	m := newTestModel(t, root, root)
	installPlugin(t, &m, map[string]any{"name": "demo", "commands": []map[string]any{
		{"name": "Echo", "key": "alt+9", "run": []string{testBinary(t), "{name}", "{plugin}"}},
	}})
	if n := len(m.cfg.Commands); n != 1 || m.cfg.Commands[0].Plugin != "demo" {
		t.Fatalf("commands %+v", m.cfg.Commands)
	}
	t.Setenv("BC_TEST_HELPER", "echo")
	cursorTo(t, &m, "a.txt")
	i, ok := m.userCommandForKey("alt+9")
	if !ok {
		t.Fatal("the plugin's key runs its command")
	}
	m = applyAll(t, m, m.requestUserCommand(i))
	out := strings.Join(m.cmdRuns[len(m.cmdRuns)-1].snapshot(), "\n")
	if !strings.Contains(out, "args: a.txt|"+m.plugins[0].Dir) || !strings.Contains(out, "BC_PATH="+filepath.Join(root, "a.txt")) {
		t.Fatalf("output:\n%s", out)
	}
}

func TestPlugins_PreviewerOutputIsSanitizedAndTabShowsSource(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "x.data")
	writeFile(t, p, "raw source text\n")
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	installPlugin(t, &m, map[string]any{"name": "viewer", "previewers": []map[string]any{
		{"match": []string{"*.DATA"}, "run": []string{testBinary(t), "{path}"}},
	}})
	t.Setenv("BC_TEST_HELPER", "color")
	m = applyAll(t, m, m.openFilePreview(p))
	frame := m.renderFilePreviewModal()
	assertInert(t, frame)
	text := ansi.Strip(frame)
	if !strings.Contains(text, "red plain") || !strings.Contains(text, "looks-safe") || !regexp.MustCompile(`Previewer +viewer`).MatchString(text) {
		t.Fatalf("previewer output should show:\n%s", text)
	}
	if !strings.Contains(m.previewLines[0], "\x1b[31m") {
		t.Fatal("colors are kept")
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(model)
	if !strings.Contains(ansi.Strip(m.renderFilePreviewModal()), "raw source text") {
		t.Fatal("Tab shows the file itself")
	}
}

func TestPlugins_FailingPreviewerFallsBack(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "x.data")
	writeFile(t, p, "the file text\n")
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	installPlugin(t, &m, map[string]any{"name": "viewer", "previewers": []map[string]any{
		{"match": []string{"*.data"}, "run": []string{testBinary(t), "{path}"}},
	}})
	t.Setenv("BC_TEST_HELPER", "fail")
	m = applyAll(t, m, m.openFilePreview(p))
	text := ansi.Strip(m.renderFilePreviewModal())
	if !strings.Contains(text, "the file text") || !strings.Contains(text, "boom: no such thing") {
		t.Fatalf("a failed previewer explains itself and the file still shows:\n%s", text)
	}
	missing := newTestModel(t, root, root)
	installPlugin(t, &missing, map[string]any{"name": "viewer", "previewers": []map[string]any{
		{"match": []string{"*.data"}, "run": []string{"bc-no-such-program-xyz", "{path}"}},
	}})
	missing.width, missing.height = 140, 40
	missing = applyAll(t, missing, missing.openFilePreview(p))
	if !strings.Contains(ansi.Strip(missing.renderFilePreviewModal()), "the file text") {
		t.Fatal("a missing previewer program falls back too")
	}
}

func TestPlugins_HooksRunAfterJobs(t *testing.T) {
	m, a1, _, d1, _ := jobFixture(t)
	record := filepath.Join(t.TempDir(), "hooks.log")
	installPlugin(t, &m, map[string]any{"name": "audit", "hooks": []map[string]any{
		{"on": []string{"copy"}, "run": []string{testBinary(t)}},
		{"on": []string{"delete"}, "run": []string{testBinary(t)}},
	}})
	t.Setenv("BC_TEST_HELPER", "record")
	t.Setenv("BC_TEST_RECORD", record)
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	// Like pumpJob, but keep what the last Update returns: the hooks are among it (the
	// earlier ones only wait for more job events).
	var last tea.Cmd
	for len(m.jobs) > 0 {
		next, cmd := m.Update(<-m.jobs[0].events)
		m = next.(model)
		last = cmd
	}
	m = applyAll(t, m, last)
	b, _ := os.ReadFile(record)
	if got := strings.TrimSpace(string(b)); got != "copy ok "+a1 {
		t.Fatalf("hook record %q", got)
	}
	if strings.Contains(m.status, "audit") {
		t.Fatalf("a successful hook stays quiet: %q", m.status)
	}
}

func TestPlugins_ListShowsPluginsAndErrors(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "good", "plugin.yaml"), "name: good\ndescription: does things\ncommands:\n  - name: Hi\n    run: [echo]\n")
	writeFile(t, filepath.Join(dir, "bad", "plugin.yaml"), "name: bad\nprevewers: []\n")
	writeFile(t, filepath.Join(dir, "off", "plugin.yaml"), "name: off\n")
	prev := pluginsDir
	pluginsDir = func() string { return dir }
	t.Cleanup(func() { pluginsDir = prev })
	m.cfg.Plugins.Disabled = []string{"off"}
	m.loadPlugins()
	m.width, m.height = 140, 40
	m.showPlugins()
	text := ansi.Strip(m.renderFilePreviewModal())
	for _, want := range []string{"good — does things", "command   Hi", "bad", "prevewers"} {
		if !strings.Contains(text, want) {
			t.Errorf("plugin list lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "off") && strings.Contains(text, "name: off") {
		t.Fatal("disabled plugins are not loaded")
	}
	for _, p := range m.plugins {
		if p.Name == "off" {
			t.Fatal("disabled plugins are not loaded")
		}
	}
}
