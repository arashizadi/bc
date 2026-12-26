package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/userdata"
)

func noZoxide(t *testing.T, dirs ...string) {
	t.Helper()
	prev := zoxideDirs
	zoxideDirs = func() []string { return dirs }
	t.Cleanup(func() { zoxideDirs = prev })
}

func TestFrecency_OftenAndRecentFirst(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.visits = map[string]userdata.Visit{
		"/old-but-busy": {Count: 20, Last: time.Now().Add(-30 * 24 * time.Hour)}, // 20 * 0.25 = 5
		"/recent":       {Count: 2, Last: time.Now()},                            // 2 * 4 = 8
		"/rare":         {Count: 1, Last: time.Now().Add(-2 * time.Hour)},        // 1 * 2 = 2
	}
	if got := m.frecentDirs(10); strings.Join(got, ",") != "/recent,/old-but-busy,/rare" {
		t.Fatalf("order = %v", got)
	}
	for range 3 {
		m.recordVisit("/rare")
	}
	if got := m.visits["/rare"].Count; got != 4 {
		t.Fatalf("count = %v", got)
	}
}

func TestFrecency_AgesOldEntriesOut(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.visits = map[string]userdata.Visit{"/busy": {Count: visitAgingSum, Last: time.Now()}, "/once": {Count: 1, Last: time.Now()}}
	m.recordVisit("/busy")
	if _, ok := m.visits["/once"]; ok {
		t.Fatal("entries that shrink below one visit are dropped")
	}
	if m.visits["/busy"].Count >= visitAgingSum {
		t.Fatal("counts should shrink once they add up past the limit")
	}
}

func TestBookmarksAndJumpList(t *testing.T) {
	noZoxide(t, "/from/zoxide")
	root := t.TempDir()
	proj := filepath.Join(root, "projects", "bc")
	other := filepath.Join(root, "music")
	writeFile(t, filepath.Join(proj, "go.mod"), "module x")
	writeFile(t, filepath.Join(other, "a.mp3"), "x")
	m := newTestModel(t, root, root)
	m.visits = nil
	m.navigateTo(m.active(), other, true)
	m.navigateTo(m.active(), proj, true)
	m.toggleBookmark()
	if len(m.bookmarks) != 1 || !strings.Contains(m.status, "Bookmarked") {
		t.Fatalf("bookmarks=%v status=%q", m.bookmarks, m.status)
	}
	m.saveUserData()
	st, _, _ := userdata.Load(m.cfg.UserDataPath)
	if len(st.Bookmarks) != 1 || len(st.Visits) < 2 {
		t.Fatalf("bookmarks and visits should persist: %+v", st)
	}

	m.navigateTo(m.active(), root, true)
	m.openJumpList()
	if m.prompts.Kind != prompt.KindPick || !strings.HasPrefix(m.prompts.Options[0], "★") {
		t.Fatalf("bookmarks come first: %v", m.prompts.Options)
	}
	if !strings.Contains(strings.Join(m.prompts.Options, "\n"), "/from/zoxide") {
		t.Fatalf("zoxide's folders should be listed: %v", m.prompts.Options)
	}
	for _, r := range "music" {
		next, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(model)
	}
	if len(m.prompts.Options) != 1 || !strings.HasSuffix(m.prompts.Options[0], "music") {
		t.Fatalf("typing filters the list: %v", m.prompts.Options)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	for cmd != nil {
		next, cmd = m.Update(cmd())
		m = next.(model)
	}
	if m.active().Path != other {
		t.Fatalf("Enter should jump there, at %q", m.active().Path)
	}

	m.toggleBookmark() // music is not bookmarked: adds
	m.toggleBookmark() // and removes again
	if len(m.bookmarks) != 1 {
		t.Fatalf("toggle should add then remove: %v", m.bookmarks)
	}
}

func TestMyComputer_ListsBookmarks(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.bookmarks = []string{filepath.Join(t.TempDir(), "pinned")}
	found := false
	for _, e := range m.myComputerEntries() {
		if e.Path == m.bookmarks[0] && strings.HasPrefix(e.Name, "★") {
			found = true
		}
	}
	if !found {
		t.Fatal("bookmarks should appear in My Computer")
	}
}

func TestPickScore(t *testing.T) {
	if !(pickScore("music", "mu") > pickScore("my music", "mu") && pickScore("my music", "mu") > pickScore("xmux", "mu") && pickScore("xmux", "mu") > pickScore("m-x-u", "mu") && pickScore("abc", "zz") == 0) {
		t.Fatal("ranking: prefix > word start > substring > in order > none")
	}
}
