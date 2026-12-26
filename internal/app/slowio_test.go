package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
)

func TestLocalListing_SlowFolderLoadsInBackground(t *testing.T) {
	root := t.TempDir()
	slow := filepath.Join(root, "share")
	writeFile(t, filepath.Join(slow, "far.txt"), "x")
	m := newTestModel(t, root, root)

	prevRead, prevBudget := readDirFunc, localListBudget
	t.Cleanup(func() { readDirFunc, localListBudget = prevRead, prevBudget })
	localListBudget = 20 * time.Millisecond
	readDirFunc = func(dir string, hidden bool, mode fs.SortMode, asc bool) ([]fs.Entry, error) {
		if dir == slow {
			time.Sleep(300 * time.Millisecond) // a sleeping network drive
		}
		return fs.ReadDir(dir, hidden, mode, asc)
	}
	m.pendingCmds = nil
	start := time.Now()
	m.navigateTo(m.active(), slow, true)
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("navigation blocked for %v", time.Since(start))
	}
	if !m.active().Loading || len(m.pendingCmds) == 0 {
		t.Fatalf("slow folder should load in the background (loading=%v cmds=%d)", m.active().Loading, len(m.pendingCmds))
	}
	var msg tea.Msg
	for _, c := range m.pendingCmds {
		if lm, ok := c().(localListedMsg); ok {
			msg = lm
		}
	}
	next, _ := m.Update(msg)
	m = next.(model)
	if m.active().Loading {
		t.Fatal("pane should stop loading once the listing arrives")
	}
	cursorTo(t, &m, "far.txt")
}

func TestInfoPane_SlowReadShowsLoadingThenContent(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "hello info")
	m := paneFixture(t, 160, 40)
	m.panes[0].Path = root
	m.refreshAll()
	m.activePane = 0
	cursorTo(t, &m, "a.txt")

	prevReader, prevBudget := infoReader, infoBudget
	t.Cleanup(func() { infoReader, infoBudget = prevReader, prevBudget })
	infoBudget = 20 * time.Millisecond
	infoReader = func(e fs.Entry, hidden, icons bool) infoView {
		time.Sleep(200 * time.Millisecond)
		return localInfoView(e, hidden, icons)
	}
	m.addPane(0)
	m.toggleInfoPane(1)
	m.activePane = 0
	m.infoCache = infoView{}
	m.pendingCmds = nil
	start := time.Now()
	m.syncInfoPane()
	if time.Since(start) > 150*time.Millisecond {
		t.Fatalf("info pane blocked for %v", time.Since(start))
	}
	if !strings.Contains(m.infoCache.Note, "Loading") || len(m.pendingCmds) != 1 {
		t.Fatalf("expected a loading placeholder: %+v (cmds=%d)", m.infoCache, len(m.pendingCmds))
	}
	m.applyInfoView(m.pendingCmds[0]().(infoViewMsg))
	if len(m.infoCache.Body) == 0 || !strings.Contains(m.infoCache.Body[0], "hello info") {
		t.Fatalf("info view = %+v", m.infoCache)
	}
}
