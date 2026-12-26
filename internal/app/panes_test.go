package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/charmbracelet/x/ansi"
)

func paneFixture(t *testing.T, w, h int) model {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "one.txt"), "hello\nworld\n")
	writeFile(t, filepath.Join(root, "b", "two.txt"), "x")
	m := newTestModel(t, filepath.Join(root, "a"), filepath.Join(root, "b"))
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model)
}

func press(t *testing.T, m model, k tea.KeyPressMsg) model {
	t.Helper()
	next, _ := m.Update(k)
	return next.(model)
}

func TestWindowManager_AddRemoveAndLimits(t *testing.T) {
	m := paneFixture(t, 160, 30)
	if len(m.panes) != 2 {
		t.Fatalf("want 2 panes, got %d", len(m.panes))
	}
	if m.removePane(0) || len(m.panes) != 2 {
		t.Fatal("removing below two panes must be refused")
	}
	m.addPane(1)
	if len(m.panes) != 3 || m.activePane != 2 || m.panes[2].Path != m.panes[1].Path {
		t.Fatalf("added pane should copy its neighbour and get focus: active=%d panes=%v", m.activePane, m.panePaths())
	}
	m.setPaneCount(maxPanes + 3)
	if len(m.panes) != maxPanes {
		t.Fatalf("pane count capped at %d, got %d", maxPanes, len(m.panes))
	}
	m.setPaneCount(2)
	if len(m.panes) != 2 {
		t.Fatalf("setPaneCount(2) left %d panes", len(m.panes))
	}
	if m.activePane >= len(m.panes) || m.prevPane >= len(m.panes) {
		t.Fatalf("focus indexes out of range: active=%d prev=%d", m.activePane, m.prevPane)
	}
}

func TestWindowManager_InfoPaneRules(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.toggleInfoPane(1)
	if !m.panes[1].isInfo() {
		t.Fatal("pane 2 should be an info pane")
	}
	m.toggleInfoPane(0)
	if m.panes[0].isInfo() {
		t.Fatal("the last navigator must not become an info pane")
	}
	if m.removePane(0) {
		t.Fatal("the last navigator must not be removable")
	}
	// Only one info pane: choosing another one moves the role.
	m.addPane(0)
	m.toggleInfoPane(0)
	infos := 0
	for _, p := range m.panes {
		if p.isInfo() {
			infos++
		}
	}
	if infos != 1 || !m.panes[0].isInfo() {
		t.Fatalf("exactly one info pane expected, modes=%v", modes(m))
	}
}

func modes(m model) []string {
	out := make([]string, len(m.panes))
	for i, p := range m.panes {
		out[i] = p.Mode
		if out[i] == "" {
			out[i] = "nav"
		}
	}
	return out
}

func TestInfoPane_ShowsCursorItemAndFollowsSource(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.activePane = 0
	m.toggleQuickInfo() // pane 2 peeks at pane 1
	if !m.panes[1].isInfo() {
		t.Fatalf("quick info should turn the target pane into an info pane: %v", modes(m))
	}
	cursorTo(t, &m, "one.txt")
	m.syncInfoPane()
	if m.infoCache.Title != "one.txt" || len(m.infoCache.Body) != 2 || m.infoCache.Body[0] != "hello" {
		t.Fatalf("info view = %+v", m.infoCache)
	}
	view := ansi.Strip(m.render())
	if !strings.Contains(view, "hello") || !strings.Contains(view, "Size") {
		t.Fatalf("info pane not rendered:\n%s", view)
	}
	// Focusing the info pane keeps arrows moving the navigator it shows.
	m.focusPane(1)
	if m.active() != &m.panes[0] {
		t.Fatal("with the info pane focused, commands must act on its navigator")
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
	if e, _ := m.infoTarget(); e.Name == "one.txt" {
		t.Fatal("Up in the info pane should move the source cursor")
	}
	m.toggleQuickInfo()
	if m.hasInfoPane() {
		t.Fatal("quick info toggles the info pane off again")
	}
}

func TestInfoPane_BinaryAndSanitized(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(bin, []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if lines, _, note := fileHead(bin); lines != nil || note == "" {
		t.Fatalf("binary file: lines=%v note=%q", lines, note)
	}
	esc := filepath.Join(dir, "esc.txt")
	if err := os.WriteFile(esc, []byte("a\x1b[31mred\tb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, _, _ := fileHead(esc)
	if len(lines) != 1 || strings.ContainsRune(lines[0], 0x1b) || !strings.Contains(lines[0], "    b") {
		t.Fatalf("control characters must be neutralized: %q", lines)
	}
}

func TestLayouts_PaneRectsTileAndAccordion(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.setPaneCount(5)
	for _, layout := range layoutNames {
		m.setLayout(layout)
		for focus := range m.panes {
			m.focusPane(focus)
			rects := m.paneRects()
			found := false
			for _, r := range rects {
				if r.idx == m.activePane {
					found = true
				}
				if r.w < minPaneWidth && layout != layoutStacked {
					t.Errorf("%s: pane %d only %d wide", layout, r.idx, r.w)
				}
			}
			if !found {
				t.Errorf("%s: focused pane %d not visible (%v)", layout, focus, rects)
			}
			// Every rendered line fits the terminal.
			for i, l := range strings.Split(m.render(), "\n") {
				if w := ansi.StringWidth(l); w > m.width {
					t.Fatalf("%s focus %d: line %d is %d wide (> %d)", layout, focus, i, w, m.width)
				}
			}
			if n := strings.Count(m.render(), "\n") + 1; n > m.height {
				t.Fatalf("%s focus %d: %d lines for height %d", layout, focus, n, m.height)
			}
		}
	}
	m.setLayout(layoutAccordion)
	_, count := m.visibleWindow()
	if count != 4 { // 160/40 = 4 panes on screen, more than the minimum of 3
		t.Fatalf("accordion at width 160 should show 4 panes, got %d", count)
	}
	m.width = 90
	_, count = m.visibleWindow()
	if count != 3 {
		t.Fatalf("accordion keeps at least 3 panes per screen when they fit, got %d", count)
	}
	m.panesPerScreen = 1
	m.width = 160
	_, count = m.visibleWindow()
	if count != 4 {
		t.Fatalf("wide screens show extra panes regardless of the minimum, got %d", count)
	}
}

func TestLayouts_GutterClickScrolls(t *testing.T) {
	m := paneFixture(t, 130, 30)
	m.setPaneCount(5)
	m.setLayout(layoutAccordion)
	m.focusPane(0)
	start, count := m.visibleWindow()
	if start != 0 || count >= 5 {
		t.Fatalf("window = %d+%d", start, count)
	}
	m.handlePaneMouse(mouseEvent{X: m.width - 1, Y: 10, Press: true}, 1)
	if m.activePane != count {
		t.Fatalf("right gutter click should focus pane %d, got %d", count, m.activePane)
	}
	if s, _ := m.visibleWindow(); s != 1 {
		t.Fatalf("window should scroll by one, start=%d", s)
	}
}

func TestFKeyLayers_ResolveAndFooter(t *testing.T) {
	m := paneFixture(t, 160, 30)
	cases := map[string]KeyAction{
		"f5": ActionRefresh, "f11": ActionWindowManager, "shift+f11": ActionTabManagerPrompt, "ctrl+f1": ActionToggleTerminal,
		"ctrl+f11": ActionAddPane, "ctrl+shift+f12": ActionToggleInfoPane, "shift+f7": ActionStageMoveShiftQueue,
	}
	for key, want := range cases {
		l, n := parseFKey(t, key)
		if got := m.fkeyAction(l, n); got != want {
			t.Errorf("%s resolved to %v, want %v", key, actionName(got), actionName(want))
		}
	}
	// Holding Ctrl (reported by the terminal) switches the footer to the Ctrl layer.
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeftCtrl, Mod: tea.ModCtrl})
	if m.currentLayer() != layerCtrl || !strings.Contains(ansi.Strip(m.renderFKeyBar()), "Shell") {
		t.Fatalf("ctrl layer footer: %q", ansi.Strip(m.renderFKeyBar()))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeftShift, Mod: tea.ModCtrl | tea.ModShift})
	if m.currentLayer() != layerCtrlShift {
		t.Fatalf("ctrl+shift held: layer %d", m.currentLayer())
	}
	next, _ := m.Update(tea.KeyReleaseMsg{Code: tea.KeyLeftShift, Mod: tea.ModCtrl})
	m = next.(model)
	if m.currentLayer() != layerCtrl {
		t.Fatalf("after releasing shift: layer %d", m.currentLayer())
	}
	next, _ = m.Update(tea.KeyReleaseMsg{Code: tea.KeyLeftCtrl})
	m = next.(model)
	if m.currentLayer() != layerBase || !strings.Contains(ansi.Strip(m.renderFKeyBar()), "Help") {
		t.Fatalf("base footer after release: %q", ansi.Strip(m.renderFKeyBar()))
	}
	for _, l := range strings.Split(m.renderFKeyBar(), "\n") {
		if ansi.StringWidth(l) > m.width {
			t.Fatalf("footer wider than terminal: %d", ansi.StringWidth(l))
		}
	}
}

// User keybindings beat layer defaults, and the footer shows the rebound key's action.
func TestFKeyLayers_KeybindingsOverride(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.cfg.Keybindings = map[string]string{"preferences": "ctrl+f1"}
	m.applyConfigKeybindings()
	if got := m.fkeyAction(layerCtrl, 0); got != ActionPreferencesPrompt {
		t.Fatalf("ctrl+f1 = %v, want preferences", actionName(got))
	}
	if got := m.fkeyAction(layerBase, 11); got == ActionPreferencesPrompt {
		t.Fatal("F12 should no longer open preferences once rebound")
	}
}

func parseFKey(t *testing.T, key string) (fkeyLayer, int) {
	t.Helper()
	for l := len(layerPrefix) - 1; l >= 0; l-- {
		if rest, ok := strings.CutPrefix(key, layerPrefix[l]); ok && strings.HasPrefix(rest, "f") {
			for n := range 12 {
				if normalizeKey(fkeyMsg(fkeyLayer(l), n).String()) == key {
					return fkeyLayer(l), n
				}
			}
		}
	}
	t.Fatalf("bad key %q", key)
	return 0, 0
}

func TestFooterAndHeaderClicks(t *testing.T) {
	m := paneFixture(t, 160, 30)
	// F11 (Panes) button.
	x := layerChipWidth + 10*m.fkeyCellWidth() + 1
	m.handleMouse(mouseEvent{X: x, Y: m.height - 1, Press: true, Button: tea.MouseLeft})
	if m.prompts.Kind != prompt.KindWindows {
		t.Fatalf("clicking F11 should open the pane manager, got %q", m.prompts.Kind)
	}
	m.prompts.Close()
	m.navTabs.AddPaths(m.panePaths())
	m.switchToTab(0)
	_, spans := m.renderHeader()
	if len(spans) != 2 {
		t.Fatalf("header tabs: %v", spans)
	}
	m.handleMouse(mouseEvent{X: spans[1].start, Y: 0, Press: true, Button: tea.MouseLeft})
	if m.navTabs.Active != 1 {
		t.Fatal("clicking a header tab should switch to it")
	}
}

func TestDialog_ClickSelectsAndDoubleClickConfirms(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.openConfirm(prompt.KindExit, "Are you sure you want to exit?", []string{"No", "Yes"}, 0)
	lay := m.layoutDialog()
	ox, oy := m.dialogOrigin(lay.view)
	if len(lay.hits) != 2 {
		t.Fatalf("hits = %v", lay.hits)
	}
	yes := lay.hits[1]
	// The recorded hit area must be where "Yes" is drawn on screen.
	screen := strings.Split(ansi.Strip(m.render()), "\n")
	row := screen[oy+yes.row]
	if got := ansi.Cut(row, ox+yes.col0, ox+yes.col1); !strings.Contains(got, "Yes") {
		t.Fatalf("hit area shows %q, want the Yes button", got)
	}
	m.handlePromptMouse(ox+yes.col0+1, oy+yes.row, 1)
	if m.prompts.Selected != 1 {
		t.Fatalf("click should select Yes, selected=%d", m.prompts.Selected)
	}
}

func TestSession_RestoresPanesModesAndLayout(t *testing.T) {
	m := paneFixture(t, 160, 30)
	m.addPane(1)
	m.toggleInfoPane(2)
	m.setLayout(layoutAccordion)
	m.panesPerScreen = 4
	m.saveSession()
	r, err := newModel(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.panes) != 3 || !r.panes[2].isInfo() || r.currentLayout() != layoutAccordion || r.panesPerScreen != 4 {
		t.Fatalf("restored panes=%v modes=%v layout=%s perScreen=%d", r.panePaths(), modes(r), r.currentLayout(), r.panesPerScreen)
	}
	if got := r.navTabs.Current().AllPaths(); len(got) != 3 {
		t.Fatalf("tab should remember all pane paths, got %v", got)
	}
}

// fakeKubectl answers the explorer's kubectl calls from canned JSON.
func fakeKubectl(t *testing.T) {
	t.Helper()
	prev := kubectl
	t.Cleanup(func() { kubectl = prev })
	kubectl = func(loc kubeLoc, args ...string) ([]byte, error) {
		if loc.Context != "arn:aws:eks:cluster/prod" {
			return nil, errors.New("unknown context " + loc.Context)
		}
		switch strings.Join(args, " ") {
		case "get namespaces -o json":
			return []byte(`{"items":[{"metadata":{"name":"default","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"phase":"Active"}},
				{"metadata":{"name":"web"},"status":{"phase":"Active"}}]}`), nil
		case "get deployments -n web -o json":
			return []byte(`{"apiVersion":"apps/v1","items":[{"metadata":{"name":"api","namespace":"web"},
				"spec":{"replicas":3,"selector":{"matchLabels":{"app":"api","tier":"be"}},
				"template":{"spec":{"containers":[{"name":"api","image":"ghcr.io/x/api:1.2"}]}}},
				"status":{"readyReplicas":2,"updatedReplicas":3,"availableReplicas":2}}]}`), nil
		case "get deployment api -n web -o json":
			return []byte(`{"spec":{"selector":{"matchLabels":{"tier":"be","app":"api"}}}}`), nil
		case "get pods -n web -l app=api,tier=be -o json":
			return []byte(`{"items":[
				{"metadata":{"name":"api-7d9-abc"},"spec":{"nodeName":"n1"},"status":{"phase":"Running","podIP":"10.0.0.5",
				 "containerStatuses":[{"name":"api","ready":true,"restartCount":1,"state":{"running":{}}}]}},
				{"metadata":{"name":"api-7d9-def"},"spec":{"nodeName":"n2"},"status":{"phase":"Pending",
				 "containerStatuses":[{"name":"api","ready":false,"restartCount":4,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}]}`), nil
		case "describe pod api-7d9-abc -n web":
			return []byte("Name:         api-7d9-abc\nNamespace:    web\nStatus:       Running\n"), nil
		}
		return nil, errors.New("unexpected kubectl " + strings.Join(args, " "))
	}
}

// runPending executes queued background commands and feeds their results back.
func runPending(t *testing.T, m model) model {
	t.Helper()
	cmds := m.pendingCmds
	m.pendingCmds = nil
	return feed(t, m, tea.Batch(cmds...), 0)
}

// pressRun presses k and runs the commands it starts, feeding their results back.
func pressRun(t *testing.T, m model, k tea.KeyPressMsg) model {
	t.Helper()
	next, cmd := m.Update(k)
	return feed(t, next.(model), cmd, 0)
}

func feed(t *testing.T, m model, cmd tea.Cmd, depth int) model {
	t.Helper()
	if cmd == nil || depth > 5 {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = feed(t, m, c, depth+1)
		}
		return m
	}
	if msg == nil {
		return m
	}
	next, more := m.Update(msg)
	return feed(t, next.(model), more, depth+1)
}

func TestKube_SelectorWithExpressions(t *testing.T) {
	prev := kubectl
	t.Cleanup(func() { kubectl = prev })
	for spec, want := range map[string]string{
		`{"matchLabels":{"tier":"be","app":"api"}}`: "app=api,tier=be",
		`{"matchLabels":{"app":"api"},"matchExpressions":[
			{"key":"tier","operator":"In","values":["be","fe"]},
			{"key":"track","operator":"NotIn","values":["canary"]},
			{"key":"team","operator":"Exists"},
			{"key":"legacy","operator":"DoesNotExist"}]}`: "app=api,tier in (be,fe),track notin (canary),team,!legacy",
		`{"matchExpressions":[{"key":"app","operator":"In","values":["api"]}]}`: "app in (api)",
	} {
		kubectl = func(kubeLoc, ...string) ([]byte, error) {
			return []byte(`{"spec":{"selector":` + spec + `}}`), nil
		}
		got, err := kubeDeploymentSelector(kubeLoc{Context: "c", Namespace: "n", Deployment: "d"})
		if err != nil || got != want {
			t.Errorf("selector %s = %q, %v; want %q", spec, got, err, want)
		}
	}
	kubectl = func(kubeLoc, ...string) ([]byte, error) { return []byte(`{"spec":{"selector":{}}}`), nil }
	if got, err := kubeDeploymentSelector(kubeLoc{Context: "c", Namespace: "n", Deployment: "d"}); err == nil {
		t.Errorf("an empty selector would list every pod, got %q", got)
	}
}

func TestKube_PathRoundTrip(t *testing.T) {
	l := kubeLoc{Context: "arn:aws:eks:cluster/prod", Namespace: "web", Deployment: "api", Pod: "api-1"}
	got, ok := parseKubePath(l.path())
	if !ok || got != l {
		t.Fatalf("round trip: %v %v (path %s)", got, ok, l.path())
	}
	if p, _ := parseKubePath(l.parent()); p.Pod != "" || p.Deployment != "api" {
		t.Fatalf("parent = %v", p)
	}
	if (kubeLoc{Context: "c"}).parent() != myComputerPath {
		t.Fatal("the context root's parent is My Computer")
	}
	for _, bad := range []string{"kube://", "kube://a/b/c/d/e", "kube://a//b"} {
		if _, ok := parseKubePath(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestKube_ExplorerNavigatesToPodDescribe(t *testing.T) {
	fakeKubectl(t)
	prevK9s := findK9s
	findK9s = func() (string, error) { return "", errors.New("not installed") }
	t.Cleanup(func() { findK9s = prevK9s })

	m := paneFixture(t, 160, 30)
	if cmd := m.openKubeContext(remote.Profile{Name: "arn:aws:eks:cluster/prod", Type: "kube"}, false); cmd != nil {
		t.Fatal("without k9s the built-in explorer opens in the pane")
	}
	if !m.active().Loading {
		t.Fatal("listing should run in the background")
	}
	m = runPending(t, m)
	p := m.active()
	if p.Error != "" || len(p.Entries) != 3 || p.Entries[0].Name != ".." || p.Entries[2].Name != "web" {
		t.Fatalf("namespaces: err=%q entries=%v", p.Error, names(p.Entries))
	}
	cursorTo(t, &m, "web")
	m = pressRun(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	p = m.active()
	if len(p.Entries) != 2 || p.Entries[1].Name != "api" {
		t.Fatalf("deployments: err=%q %v", p.Error, names(p.Entries))
	}
	if it := m.kubeItems[p.Entries[1].Path]; it.Status != "2/3 ready" || !it.Warn {
		t.Fatalf("deployment status = %+v", it)
	}
	if !strings.Contains(ansi.Strip(m.render()), "2/3 ready") {
		t.Fatal("deployment readiness should be shown next to its name")
	}
	cursorTo(t, &m, "api")
	m = pressRun(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	p = m.active()
	if len(p.Entries) != 3 || p.Entries[1].Name != "api-7d9-abc" || p.Entries[1].IsDir {
		t.Fatalf("pods: err=%q %v", p.Error, names(p.Entries))
	}
	if it := m.kubeItems[p.Entries[2].Path]; !strings.Contains(it.Status, "CrashLoopBackOff") || !it.Warn {
		t.Fatalf("failing pod status = %+v", it)
	}
	// Info pane shows pod details.
	m.toggleQuickInfo()
	cursorTo(t, &m, "api-7d9-abc")
	m.syncInfoPane()
	if !strings.Contains(ansi.Strip(m.render()), "10.0.0.5") {
		t.Fatal("info pane should show the pod IP")
	}
	// Shift+Enter on a pod shows kubectl describe (Enter opens its files).
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = next.(model)
	if m.prompts.Kind != prompt.KindFilePreview {
		t.Fatalf("describe should open the preview, got %q", m.prompts.Kind)
	}
	next, _ = m.Update(msgOf[kubeDescribedMsg](t, cmd))
	m = next.(model)
	if len(m.previewLines) < 3 || !strings.HasPrefix(m.previewLines[0], "Name:") {
		t.Fatalf("describe output: %q", m.previewLines)
	}
	// Enter closes the describe preview instead of trying to open it in an editor.
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prompts.Active() {
		t.Fatal("Enter should close the describe view")
	}
	// Backspace climbs back up to the deployment list, then namespaces, then My Computer.
	m = pressRun(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if loc, _ := parseKubePath(m.active().Path); loc.depth() != 2 {
		t.Fatalf("back from pods: %s", m.active().Path)
	}
	if e, _ := m.currentEntry(); e.Name != "api" {
		t.Fatalf("cursor should return to the deployment, at %q", e.Name)
	}
	m = pressRun(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = pressRun(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.active().Path != myComputerPath {
		t.Fatalf("back from the context root should reach My Computer, at %s", m.active().Path)
	}
}

func TestKube_FileOperationsRefused(t *testing.T) {
	m := paneFixture(t, 160, 30)
	if m.isOperablePath(kubeLoc{Context: "c", Namespace: "n"}.path()) {
		t.Fatal("kube objects must not be copied, moved, renamed, or deleted")
	}
}

func TestKube_K9sPreferredWhenInstalled(t *testing.T) {
	prev := findK9s
	findK9s = func() (string, error) { return os.Args[0], nil }
	t.Cleanup(func() { findK9s = prev })
	m := paneFixture(t, 160, 30)
	before := m.active().Path
	if cmd := m.openKubeContext(remote.Profile{Name: "ctx", Type: "kube"}, false); cmd == nil {
		t.Fatal("k9s should be launched")
	}
	if m.active().Path != before {
		t.Fatal("launching k9s must not navigate the pane")
	}
	next, _ := m.Update(k9sDoneMsg{Context: "ctx"})
	m = next.(model)
	if m.active().Path != before || !strings.Contains(m.status, "k9s") {
		t.Fatalf("after k9s: path=%s status=%q", m.active().Path, m.status)
	}
	// Shift+Enter (builtin) skips k9s.
	if cmd := m.openKubeContext(remote.Profile{Name: "ctx", Type: "kube"}, true); cmd != nil {
		t.Fatal("builtin explorer requested")
	}
}

func names(es []fs.Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Name
	}
	return out
}

// The ⇧ and ^ marks light up only while their key is held, and go back to grey on release.
func TestFKeyLayers_ModifierLamps(t *testing.T) {
	m := paneFixture(t, 160, 30)
	litShift, litCtrl := modifierLamp("⇧", true), modifierLamp("^", true)
	has := func(s string) bool { return strings.Contains(m.renderFKeyBar(), s) }
	if has(litShift) || has(litCtrl) {
		t.Fatal("nothing held: both marks grey")
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeftShift, Mod: tea.ModShift})
	if !has(litShift) || has(litCtrl) || !strings.Contains(ansi.Strip(m.renderFKeyBar()), "Tabs") {
		t.Fatalf("shift held: %q", ansi.Strip(m.renderFKeyBar()))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeftCtrl, Mod: tea.ModShift | tea.ModCtrl})
	if !has(litShift) || !has(litCtrl) {
		t.Fatal("ctrl+shift held: both marks lit")
	}
	next, _ := m.Update(tea.KeyReleaseMsg{Code: tea.KeyLeftShift, Mod: tea.ModCtrl})
	m = next.(model)
	if has(litShift) || !has(litCtrl) {
		t.Fatal("shift released: only ^ lit")
	}
	next, _ = m.Update(tea.KeyReleaseMsg{Code: tea.KeyLeftCtrl})
	m = next.(model)
	if has(litShift) || has(litCtrl) || !strings.Contains(ansi.Strip(m.renderFKeyBar()), "F11 Panes") {
		t.Fatalf("all released: back to normal: %q", ansi.Strip(m.renderFKeyBar()))
	}
}
