package app

import (
	"context"
	"github.com/arashizadi/bc/internal/aichat"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/config"
	bcfs "github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/userdata"
	"github.com/charmbracelet/x/ansi"
)

func TestTheme_ConfigPresetOverridesAndPreferenceCycle(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	t.Cleanup(func() { m.themeOverride = ""; m.cfg.Theme.Preset = ""; m.applyCurrentTheme() })

	m.cfg.Theme.Preset = "high-contrast"
	m.cfg.Theme.Overrides = map[string]string{"accent": "#123456"}
	m.applyCurrentTheme()
	if colAccent != lipgloss.Color("#123456") {
		t.Fatalf("accent override not applied: %v", colAccent)
	}
	if colModalBg != lipgloss.Color("16") {
		t.Fatalf("high-contrast background not applied: %v", colModalBg)
	}

	m.cycleTheme() // high-contrast -> terminal
	if m.themePreset() != "terminal" {
		t.Fatalf("cycle went to %q", m.themePreset())
	}
	if _, ok := colModalBg.(lipgloss.NoColor); !ok {
		t.Fatalf("terminal preset must not force a background, got %v", colModalBg)
	}
	st, ok, err := userdata.Load(m.cfg.UserDataPath)
	if err != nil || !ok || st.ThemePreset != "terminal" {
		t.Fatalf("preference not persisted: %+v ok=%v err=%v", st, ok, err)
	}
}

func TestReducedMotion_DisablesShadows(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.renderShadows = true
	if !m.shadowsOn() {
		t.Fatal("shadows should be on")
	}
	m.reducedMotion = true
	if m.shadowsOn() {
		t.Fatal("reduced motion must disable shadows")
	}
}

func TestKeybindings_ConfigRemapAndPreferenceLayering(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.Keybindings = map[string]string{"copy": "ctrl+k", "quit": "f3", "bogus": "x"}
	m.applyConfigKeybindings()

	press := func(code rune, mod tea.KeyMod) KeyAction {
		return m.resolveAction(tea.KeyPressMsg{Code: code, Mod: mod})
	}
	if got := press('k', tea.ModCtrl); got != ActionStageCopy {
		t.Fatalf("ctrl+k should copy, got %v", got)
	}
	if got := press(tea.KeyF8, 0); got != ActionNone {
		t.Fatalf("F8 should stop copying once copy is rebound, got %v", got)
	}
	if got := press(tea.KeyF3, 0); got != ActionQuitPrompt {
		t.Fatalf("RFC alias 'quit' should bind F3, got %v", got)
	}

	// Config bindings are the base: saving preferences must not copy them into user data.
	m.saveUserData()
	st, _, _ := userdata.Load(m.cfg.UserDataPath)
	if len(st.KeyOverrides) != 0 {
		t.Fatalf("config bindings leaked into user data: %v", st.KeyOverrides)
	}
	m.keyActionToCombo[ActionStageMove] = "ctrl+j"
	m.saveUserData()
	st, _, _ = userdata.Load(m.cfg.UserDataPath)
	if st.KeyOverrides["move"] != "ctrl+j" || len(st.KeyOverrides) != 1 {
		t.Fatalf("preference remap not saved alone: %v", st.KeyOverrides)
	}
	m.resetKeyBindingsToDefault()
	if m.keyActionToCombo[ActionStageCopy] != "ctrl+k" {
		t.Fatal("reset should return to config bindings, not raw defaults")
	}
}

func TestOpenFiles_TerminalRuleRunsInForeground(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main")
	m := newTestModel(t, root, root)
	m.cfg.Openers = map[string]config.OpenerRule{
		".go":  {Terminal: []string{"go", "version"}},
		".bin": {Terminal: []string{"definitely-not-installed-bc"}},
	}
	if cmd := m.openFiles([]string{filepath.Join(root, "main.go")}); cmd == nil || m.openErr != "" {
		t.Fatalf("expected an exec command, err=%q", m.openErr)
	}
	if m.openFiles([]string{filepath.Join(root, "x.bin")}); !strings.Contains(m.openErr, "not installed") {
		t.Fatalf("missing tool should be reported, got %q", m.openErr)
	}
}

func TestUserCommands_KeyPaletteConfirmAndPlaceholders(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	m := newTestModel(t, root, root)
	m.cfg.Commands = []config.UserCommand{
		{Name: "Version", Key: "shift+f1", Run: []string{"go", "version"}},
		{Name: "Env", Key: "shift+f2", Run: []string{"go", "env", "GOOS"}, Confirm: true},
	}
	cursorTo(t, &m, "a.txt")

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyF1, Mod: tea.ModShift})
	m = next.(model)
	if cmd == nil {
		t.Fatal("shift+f1 should run the user command")
	}
	done := msgOf[userCommandDoneMsg](t, cmd)
	run := m.runByID(done.ID)
	if done.Err != nil || done.Code != 0 || run == nil || !strings.Contains(strings.Join(run.snapshot(), "\n"), "go version") {
		t.Fatalf("unexpected result %#v", done)
	}
	m.handleUserCommandDone(done)
	if !strings.Contains(m.status, "Version finished") {
		t.Fatalf("status = %q", m.status)
	}

	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF2, Mod: tea.ModShift})
	m = next.(model)
	if m.prompts.Kind != prompt.KindUserCommand {
		t.Fatalf("confirm command should ask first, got %q", m.prompts.Kind)
	}

	vars, err := m.userCommandVars()
	if err != nil || vars["name"][0] != "a.txt" || vars["dir"][0] != root {
		t.Fatalf("vars = %v err = %v", vars, err)
	}
	m.openUserCommandPalette()
	// The run from above comes first, then the two configured commands.
	if m.prompts.Kind != prompt.KindUserCommandPalette || len(m.prompts.Options) != 3 || !strings.Contains(m.prompts.Options[0], "Version") {
		t.Fatalf("palette not shown: %v", m.prompts.Options)
	}
}

func TestWatcher_ExternalChangeRefreshesPaneKeepingCursor(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "b.txt"), "x")
	m := newTestModel(t, root, root)
	w, err := bcfs.NewWatcher(50 * time.Millisecond)
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	m.watcher = w
	m.syncWatches()
	cursorTo(t, &m, "b.txt")

	writeFile(t, filepath.Join(root, "a.txt"), "new file sorts before b.txt")
	msg := waitDirChange(w)()
	m.handleDirChanged(msg.(dirChangedMsg).Dir)

	if e, _ := m.currentEntry(); e.Name != "b.txt" {
		t.Fatalf("cursor moved to %q", e.Name)
	}
	found := false
	for _, e := range m.panes[0].Entries {
		found = found || e.Name == "a.txt"
	}
	if !found {
		t.Fatal("new file not shown after external change")
	}
}

func TestLayouts_FitAndMouseHitsTheDrawnRow(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(root, n), "x")
	}
	for _, layout := range layoutNames {
		for _, bar := range []bool{false, true} {
			m := newTestModel(t, root, root)
			m.layout = layout
			m.showMonitorBar = bar
			var mm tea.Model = m
			mm, _ = mm.Update(tea.WindowSizeMsg{Width: 90, Height: 26})
			m = mm.(model)
			if got := len(strings.Split(m.View().Content, "\n")); got > 26 {
				t.Errorf("%s bar=%v: %d lines", layout, bar, got)
			}
			// Click the row that shows "b.txt" in the last pane (entries start r.top below its first line).
			rects := m.paneRects()
			r := rects[len(rects)-1]
			p := &m.panes[r.idx]
			want := -1
			for i, e := range p.Entries {
				if e.Name == "b.txt" {
					want = i
				}
			}
			side, idx, ok := m.paneHit(r.x+3, r.y+r.top+want)
			if !ok || side != r.idx || idx != want {
				t.Errorf("%s bar=%v: hit side=%d idx=%d ok=%v, want side=%d idx=%d", layout, bar, side, idx, ok, r.idx, want)
			}
		}
	}
}

func TestMouseClickOnParentEntryDoesNotSelectIt(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	writeFile(t, filepath.Join(child, "f.txt"), "x")
	m := newTestModel(t, child, child)
	m.width, m.height = 90, 26
	r := m.paneRects()[0]
	m.handlePaneMouse(mouseEvent{X: r.x + 3, Y: r.y + r.top, Press: true}, 1)
	if len(m.panes[0].LocalSelection) != 0 {
		t.Fatalf("'..' must not be selected by a click: %v", m.panes[0].LocalSelection)
	}
}

func TestTabs_SwitchingKeepsEachTabsLocation(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	m := newTestModel(t, a, a)
	m.navTabs.Add(a, a)
	m.switchToTab(1)
	m.navigateTo(m.active(), b, true)
	m.switchToTab(0)
	m.switchToTab(1)
	if m.panes[0].Path != b {
		t.Fatalf("tab 2 lost its location: %q", m.panes[0].Path)
	}
}

func TestSession_RestoresTabsLayoutAndGlobalSelection(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(a, "keep.txt"), "x")
	dir := t.TempDir()
	cfg := config.Config{SortBy: "name", SortAsc: true, SessionPath: filepath.Join(dir, "s.json"), UserDataPath: filepath.Join(dir, "u.json"), PersistentGlobalSelection: true}
	m, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m.panes[0].Path, m.panes[1].Path = a, b
	m.refreshAll()
	m.navTabs.Add(b, a)
	m.navTabs.Active = 0
	m.layout = layoutStacked
	m.globalSelection[filepath.Join(a, "keep.txt")] = struct{}{}
	m.globalSelection[filepath.Join(a, "deleted-since.txt")] = struct{}{}
	m.saveSession()

	r, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.navTabs.Items) != 2 || r.navTabs.Items[1].LeftPath != b || r.currentLayout() != layoutStacked {
		t.Fatalf("tabs/layout not restored: %+v layout=%q", r.navTabs.Items, r.layout)
	}
	if _, ok := r.globalSelection[filepath.Join(a, "keep.txt")]; !ok || len(r.globalSelection) != 1 {
		t.Fatalf("global selection not restored (missing files dropped): %v", r.globalSelection)
	}
}

func TestMonitor_GPUSectionRendersWhenSampled(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.width, m.height = 160, 60
	if _, ok := monitor.GPUTool(""); !ok {
		t.Skip("no GPU tool")
	}
	prev := startGPUStreamFunc
	startGPUStreamFunc = monitor.StartGPUStream
	defer func() { startGPUStreamFunc = prev }()
	m.startGPUStream()
	defer m.gpuStream.Stop()
	var msg monitorSampleMsg
	for deadline := time.Now().Add(10 * time.Second); len(msg.G) == 0 && time.Now().Before(deadline); {
		msg = m.monitorSampleCmd(sampleOptions{full: true, gpu: true})().(monitorSampleMsg)
		time.Sleep(100 * time.Millisecond)
	}
	m.applyMonitorSample(msg)
	if len(msg.G) == 0 {
		t.Fatal("nvidia-smi is installed but the GPU stream produced nothing")
	}
	if body := strings.Join(m.monitorBodyLines(), "\n"); !strings.Contains(body, msg.G[0].Name[:10]) {
		t.Fatalf("GPU card missing from monitor body")
	}
}

func TestTerminal_ToggleTypeAndRender(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = mm.(model)
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	m = next.(model)
	if m.term == nil || !m.termFocus || cmd == nil {
		t.Skipf("terminal not started: %s", m.status)
	}
	defer m.term.Close()
	for _, r := range "echo bc-in-pane" {
		next, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(model)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	// The output is a line of its own; the typed command may be wrapped by a long prompt.
	printed := func(content string) bool {
		for _, line := range strings.Split(ansi.Strip(content), "\n") {
			if strings.TrimSpace(line) == "bc-in-pane" {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(20 * time.Second)
	for !printed(m.View().Content) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	view := m.View()
	if !printed(view.Content) {
		t.Fatalf("shell output not shown:\n%s", view.Content)
	}
	if view.Cursor == nil {
		t.Fatal("terminal should position the real cursor")
	}
	if lines := strings.Split(view.Content, "\n"); len(lines) > 30 {
		t.Fatalf("terminal view overflows: %d lines", len(lines))
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	m = next.(model)
	if m.termFocus || m.term == nil {
		t.Fatal("Ctrl+O should return to panes and keep the shell running")
	}
}

type fakeAI struct {
	block chan struct{}
	got   []string
}

func (f *fakeAI) Name() string { return "Fake" }
func (f *fakeAI) Send(ctx context.Context, req aichat.Request, onText func(string)) (*aichat.Plan, error) {
	f.got = append(f.got, req.Text)
	for _, part := range []string{"Use ", "`ls -la`"} {
		onText(part)
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}
func (f *fakeAI) PlanOutcome(string, string) {}

func TestAIChat_StreamsReplyAndCancels(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.width, m.height = 100, 30
	fake := &fakeAI{}
	m.ai, m.aiEvents = fake, make(chan tea.Msg, 64)
	next, _ := m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	m = next.(model)
	if m.prompts.Kind != prompt.KindAIChat {
		t.Fatalf("ctrl+k should open AI chat, got %q", m.prompts.Kind)
	}
	for _, r := range "list files" {
		next, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(model)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	for cmd != nil {
		next, cmd = m.Update(cmd())
		m = next.(model)
	}
	if m.aiBusy || len(m.aiLog) != 2 || m.aiLog[1].text != "Use `ls -la`" {
		t.Fatalf("transcript = %+v busy=%v", m.aiLog, m.aiBusy)
	}
	if !strings.HasPrefix(fake.got[0], "list files") || !strings.Contains(fake.got[0], "Current folder") {
		t.Fatalf("message sent: %q", fake.got[0])
	}
	if v := m.View().Content; !strings.Contains(v, "ls -la") || len(strings.Split(v, "\n")) > 30 {
		t.Fatal("reply not rendered or panel overflows")
	}

	fake.block = make(chan struct{})
	m.prompts.Input = "slow one"
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	for m.aiBusy {
		next, _ = m.Update(cmd())
		m = next.(model)
		cmd = waitAI(m.aiEvents)
	}
	if !strings.Contains(m.aiLog[len(m.aiLog)-1].text, "canceled") || m.prompts.Active() {
		t.Fatalf("Esc should cancel and close: %+v", m.aiLog[len(m.aiLog)-1])
	}
}

func TestLookTool_ConfiguredPathWins(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "ffprobe-custom")
	writeFile(t, fake, "")
	prev := toolOverrides
	toolOverrides = map[string]string{"ffprobe": fake}
	t.Cleanup(func() { toolOverrides = prev })
	if got, err := lookTool("ffprobe"); err != nil || got != fake {
		t.Fatalf("got %q err=%v", got, err)
	}
	if _, err := lookTool("definitely-not-a-tool-bc"); err == nil {
		t.Fatal("missing tool should report not found")
	}
}

func TestExport_MenuWritesChosenFormat(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "hello")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "a.txt")
	m.openExportMenu(false)
	if m.prompts.Kind != prompt.KindExport || len(m.prompts.Options) != 4 {
		t.Fatalf("export menu: %v", m.prompts.Options)
	}
	m.prompts.Selected = 1 // html
	m.submitConfirmPrompt()
	files, _ := filepath.Glob(filepath.Join(exportDir(), "export-*.html"))
	if len(files) == 0 {
		t.Fatalf("no html export written (%s)", m.status)
	}
	b, _ := os.ReadFile(files[len(files)-1])
	if !strings.Contains(string(b), "a.txt") || m.exportFormat != "html" {
		t.Fatalf("export content/format: %q %q", b, m.exportFormat)
	}
}

func TestBreadcrumb_RenderAndClickNavigates(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "alpha", "beta")
	writeFile(t, filepath.Join(deep, "f.txt"), "x")
	m := newTestModel(t, deep, deep)
	m.width, m.height = 200, 30
	crumbs := m.breadcrumbs(deep)
	if crumbs[len(crumbs)-1].label != "beta" || crumbs[len(crumbs)-2].path != filepath.Join(root, "alpha") {
		t.Fatalf("crumbs = %+v", crumbs)
	}
	r := m.paneRects()[0]
	line, spans := breadcrumbLine(crumbs, r.w-4)
	if !strings.Contains(line, "alpha"+crumbSep+"beta") {
		t.Fatalf("line = %q", line)
	}
	alpha := spans[len(spans)-2]
	m.handlePaneMouse(mouseEvent{X: r.x + 2 + alpha[0], Y: r.y + 1, Press: true}, 1)
	if m.panes[0].Path != filepath.Join(root, "alpha") {
		t.Fatalf("click on 'alpha' went to %q", m.panes[0].Path)
	}
	// Truncated lines keep the tail and still map clicks correctly.
	line, spans = breadcrumbLine(crumbs, 12)
	if !strings.HasPrefix(line, "…") || spans[len(spans)-1][0] < 1 || spans[0][0] != -1 {
		t.Fatalf("truncation: %q %v", line, spans)
	}
}
