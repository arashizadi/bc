package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/userdata"
)

func TestKeymapPresets_WellFormed(t *testing.T) {
	for _, p := range keymapPresets {
		seen := map[string]string{}
		for _, b := range p.binds {
			if _, ok := actionFromName(b[1]); !ok {
				if _, ok := presetActions[b[1]]; !ok {
					t.Errorf("%s: unknown action %q", p.name, b[1])
				}
			}
			if prev, ok := seen[b[0]]; ok && prev != b[1] {
				t.Errorf("%s: %q is bound to both %s and %s", p.name, b[0], prev, b[1])
			}
			seen[b[0]] = b[1]
		}
	}
}

// presetModel is a model with the given preset from config.
func presetModel(t *testing.T, preset string, root string) model {
	t.Helper()
	m := newTestModel(t, root, t.TempDir())
	m.cfg.Keymap = preset
	m.applyConfigKeybindings()
	return m
}

func fkey(code rune, mod tea.KeyMod) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: mod} }

func runeKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func mustAction(t *testing.T, name string) KeyAction {
	t.Helper()
	a, ok := actionFromName(name)
	if !ok {
		t.Fatalf("no action %q", name)
	}
	return a
}

func TestKeymapMC(t *testing.T) {
	m := presetModel(t, "mc", t.TempDir())
	for _, tc := range []struct {
		msg  tea.KeyPressMsg
		want string
	}{
		{fkey(tea.KeyF5, 0), "copy"},
		{fkey(tea.KeyF6, 0), "move"},
		{fkey(tea.KeyF6, tea.ModShift), "rename"},
		{fkey(tea.KeyF7, 0), "mkdir"},
		{fkey(tea.KeyF8, 0), "delete"},
		{fkey(tea.KeyDelete, 0), "delete"},
		{fkey(tea.KeyF3, 0), "view"},
		{fkey(tea.KeyF4, 0), "edit"},
		{fkey(tea.KeyF2, 0), "user_commands"},
		{fkey('r', tea.ModCtrl), "refresh"},
		{fkey(tea.KeyInsert, 0), "local_select_toggle"},
		{fkey(tea.KeyF10, 0), "quit_prompt"},
		{fkey(tea.KeyF1, 0), "help"},
	} {
		if got := m.resolveAction(tc.msg); got != mustAction(t, tc.want) {
			t.Errorf("%s: got %s, want %s", tc.msg.String(), actionName(got), tc.want)
		}
	}
	if m.keymapName() != "mc" {
		t.Fatal(m.keymapName())
	}
}

func TestKeymapTC(t *testing.T) {
	m := presetModel(t, "tc", t.TempDir())
	for _, tc := range []struct {
		msg  tea.KeyPressMsg
		want string
	}{
		{fkey(tea.KeyF5, 0), "copy"},
		{fkey('q', tea.ModCtrl), "toggle_info_pane"},
		{fkey(tea.KeyF9, tea.ModAlt), "extract"},
		{fkey(tea.KeyF5, tea.ModAlt), "compress"},
		{fkey('d', tea.ModCtrl), "jump"},
		{fkey('n', tea.ModAlt), "bulk_rename"},
		{fkey('m', tea.ModCtrl), "bulk_rename"},
		{fkey(tea.KeyF7, tea.ModAlt), "search"},
	} {
		if got := m.resolveAction(tc.msg); got != mustAction(t, tc.want) {
			t.Errorf("%s: got %s, want %s", tc.msg.String(), actionName(got), tc.want)
		}
	}
}

func TestKeymap_ConfigKeybindingsWinOverPreset(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.Keymap = "mc"
	m.cfg.Keybindings = map[string]string{"refresh": "f5"}
	m.applyConfigKeybindings()
	if got := m.resolveAction(fkey(tea.KeyF5, 0)); got != ActionRefresh {
		t.Fatalf("F5 = %s, want refresh", actionName(got))
	}
}

func pressKeys(t *testing.T, m *model, msgs ...tea.KeyPressMsg) {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		*m = next.(model)
	}
}

func TestKeymapVim_NavigationAndSequences(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(root, n), n)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := presetModel(t, "vim", root)
	p := func() *pane { return m.active() }
	start := p().Cursor
	pressKeys(t, &m, runeKey('j'), runeKey('j'))
	if p().Cursor != start+2 {
		t.Fatalf("j moves down: cursor %d", p().Cursor)
	}
	pressKeys(t, &m, runeKey('k'))
	if p().Cursor != start+1 {
		t.Fatal("k moves up")
	}
	pressKeys(t, &m, runeKey('G'))
	if p().Cursor != len(p().Entries)-1 {
		t.Fatal("G goes to the end")
	}
	pressKeys(t, &m, runeKey('g'))
	if m.keySeqPending != "g" {
		t.Fatal("g waits for the second key")
	}
	pressKeys(t, &m, runeKey('g'))
	if p().Cursor != 0 || m.keySeqPending != "" {
		t.Fatal("g g goes to the top")
	}
	cursorTo(t, &m, "sub")
	pressKeys(t, &m, runeKey('l'))
	if filepath.Base(p().Path) != "sub" {
		t.Fatalf("l opens the folder, now in %s", p().Path)
	}
	pressKeys(t, &m, runeKey('h'))
	if p().Path != root {
		t.Fatalf("h goes to the parent, now in %s", p().Path)
	}
	cursorTo(t, &m, "a.txt")
	pressKeys(t, &m, runeKey('y'), runeKey('y'))
	if m.prompts.Kind != prompt.KindCopy {
		t.Fatalf("y y copies, got prompt %q", m.prompts.Kind)
	}
	m.prompts.Close()
	pressKeys(t, &m, runeKey('d'), runeKey('D'))
	if !m.prompts.Active() || !m.deletePending {
		t.Fatalf("d D deletes, got prompt %q", m.prompts.Kind)
	}
	m.cancelDelete()
	m.prompts.Close()
	hidden := m.cfg.ShowHidden
	pressKeys(t, &m, runeKey('z'), runeKey('h'))
	if m.cfg.ShowHidden == hidden {
		t.Fatal("z h toggles hidden files")
	}
	// Not a sequence: the second key is handled on its own.
	before := p().Cursor
	pressKeys(t, &m, runeKey('g'), runeKey('j'))
	if p().Cursor != before+1 || m.keySeqPending != "" {
		t.Fatal("g then j: j still moves down")
	}
	// A late second key starts over.
	pressKeys(t, &m, runeKey('g'))
	m.keySeqAt = time.Now().Add(-2 * keySeqTimeout)
	cur := p().Cursor
	pressKeys(t, &m, runeKey('g'))
	if p().Cursor != cur || m.keySeqPending != "g" {
		t.Fatal("a sequence times out; the late key starts a new one")
	}
	if got := m.resolveAction(fkey('u', tea.ModCtrl)); got != ActionPageUp {
		t.Fatalf("ctrl+u pages up in vim mode, got %s", actionName(got))
	}
}

func TestKeymap_PreferencesSwitchKeepsRemapsAndPersists(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	checksum := mustAction(t, "checksum")
	m.keyActionToCombo[checksum] = "alt+k" // a Preferences remap
	m.rebuildKeyOverrideIndex()
	m.setKeymapPreset("vim")
	if m.keymapName() != "vim" || m.keyActionToCombo[checksum] != "alt+k" {
		t.Fatalf("preset %s, checksum on %q", m.keymapName(), m.keyActionToCombo[checksum])
	}
	if got := m.resolveAction(runeKey('j')); got != ActionDown {
		t.Fatal("vim keys apply at once")
	}
	st, _, err := userdata.Load(m.cfg.UserDataPath)
	if err != nil || st.KeymapPreset != "vim" || st.KeyOverrides["checksum"] != "alt+k" {
		t.Fatalf("saved %+v, %v", st, err)
	}
	// The next start restores both.
	m2 := newTestModel(t, t.TempDir(), t.TempDir())
	m2.cfg.UserDataPath = m.cfg.UserDataPath
	m2.applyUserData(st)
	if m2.keymapName() != "vim" || m2.resolveAction(fkey('k', tea.ModAlt)) != checksum || m2.resolveAction(runeKey('j')) != ActionDown {
		t.Fatal("preset and remaps restored from user data")
	}
	if m.nextKeymapPreset() != "default" {
		t.Fatal("the Preferences toggle cycles back to the default")
	}
}

func TestMkdirAndViewActions(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "notes.txt"), "hello")
	m := presetModel(t, "mc", root)
	pressKeys(t, &m, fkey(tea.KeyF7, 0))
	if m.prompts.Kind != prompt.KindCreate {
		t.Fatalf("F7 opens New folder, got %q", m.prompts.Kind)
	}
	m.prompts.Input = "made"
	m.submitPrompt()
	if fi, err := os.Stat(filepath.Join(root, "made")); err != nil || !fi.IsDir() {
		t.Fatal("New folder makes a folder without a trailing slash")
	}
	m.refreshAll()
	cursorTo(t, &m, "notes.txt")
	pressKeys(t, &m, fkey(tea.KeyF3, 0))
	if m.prompts.Kind != prompt.KindFilePreview {
		t.Fatalf("F3 views the file, got %q", m.prompts.Kind)
	}
	m.prompts.Close()
	cursorTo(t, &m, "made")
	pressKeys(t, &m, fkey(tea.KeyF4, 0))
	if m.status != uiText("m_status_edit_needs_file", nil, "") {
		t.Fatalf("F4 on a folder explains itself: %q", m.status)
	}
}
