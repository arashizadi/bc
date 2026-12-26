package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/backup"
)

func replaceModel(t *testing.T, files map[string]string, query, repl string, regex, matchCase bool) (model, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // backups go to a private config dir
	root := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(root, name), content)
	}
	m := newTestModel(t, root, root)
	m.width, m.height = 120, 34
	m.searchQuery, m.searchReplace, m.searchMode = query, repl, true
	m.searchRegex, m.searchCase = regex, matchCase
	m.refreshSearchResults()
	return m, root
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReplaceAll_RegexModeUsesTheRegexAndExpandsGroups(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "v1.2 and v3.4\n"}, `v(\d)\.(\d)`, "v$2.$1", true, false)
	m.applySearchReplaceAll()
	if m.replacePlan == nil || m.replacePlan.total != 2 {
		t.Fatalf("plan should count both matches on the line: %+v", m.replacePlan)
	}
	if v := m.renderSearchModal(); !strings.Contains(v, "2 match(es) in 1 file(s)") || !strings.Contains(v, "→") {
		t.Fatalf("the window should preview the change:\n%s", v)
	}
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "a.txt")); got != "v2.1 and v4.3\n" {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceAll_MatchCaseLeavesOtherCasesAlone(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "Foo foo FOO\n"}, "foo", "bar", false, true)
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "a.txt")); got != "Foo bar FOO\n" {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceAll_IgnoreCaseByDefault(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "Foo foo\n"}, "foo", "x", false, false)
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "a.txt")); got != "x x\n" {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceAll_FileChangedSincePreviewIsLeftAlone(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "foo\n", "b.txt": "foo\n"}, "foo", "bar", false, false)
	m.applySearchReplaceAll()
	writeFile(t, filepath.Join(root, "b.txt"), "foo foo\n") // edited between the two presses
	m.applySearchReplaceAll()
	if got := read(t, filepath.Join(root, "a.txt")); got != "bar\n" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := read(t, filepath.Join(root, "b.txt")); got != "foo foo\n" {
		t.Fatalf("b.txt changed after the preview must not be edited: %q", got)
	}
	if !strings.Contains(m.status, "changed since the preview") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestReplaceAll_AnyOtherKeyCancelsThePlan(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "foo\n"}, "foo", "bar", false, false)
	m.openSearchPrompt()
	m.searchQuery, m.searchReplace, m.searchMode = "foo", "bar", true
	m.refreshSearchResults()
	m.applySearchReplaceAll()
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.replacePlan != nil {
		t.Fatal("moving the selection should cancel the pending replace-all")
	}
	m.applySearchReplaceAll() // arms again instead of applying
	if got := read(t, filepath.Join(root, "a.txt")); got != "foo\n" {
		t.Fatalf("file must not change: %q", got)
	}
}

func TestReplace_BackupAndJournalAllowRestore(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "old one\n"}, "old", "new", false, false)
	f := filepath.Join(root, "a.txt")
	if err := os.Chmod(f, 0o600); err != nil {
		t.Fatal(err)
	}
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if got := read(t, f); got != "new one\n" {
		t.Fatalf("got %q", got)
	}
	entries, _ := m.journal.Recent(1)
	if len(entries) != 1 || entries[0].Kind != "replace" || entries[0].Backup == "" {
		t.Fatalf("journal = %+v", entries)
	}
	set, err := backup.Open(entries[0].Backup)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := set.Restore(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, f); got != "old one\n" {
		t.Fatalf("restore = %q", got)
	}
}

func TestReplaceSelected_RegexExpandsAgainstTheMatchItself(t *testing.T) {
	m, root := replaceModel(t, map[string]string{"a.txt": "id=7 id=8\n"}, `^id=(\d)`, "n=$1", true, false)
	if len(m.searchResults) != 1 {
		t.Fatalf("hits = %+v", m.searchResults)
	}
	m.searchSelected = 0
	m.applySearchReplaceSelected()
	if got := read(t, filepath.Join(root, "a.txt")); got != "n=7 id=8\n" {
		t.Fatalf("got %q", got)
	}
}
