package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

func pressKey(t *testing.T, m *model, k tea.KeyPressMsg) {
	t.Helper()
	next, _ := m.Update(k)
	*m = next.(model)
}

func TestQuestions_WaitForTheWindowTheUserIsIn(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "new")
	writeFile(t, filepath.Join(dst, "a.txt"), "old")
	writeFile(t, filepath.Join(src, "b.txt"), "b")
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "b.txt")
	m.beginRename()
	m.prompts.Input = "half-typed"
	m.startJob("direct", []ops.Task{{ID: newTaskID(), Type: ops.TaskCopy, Sources: []string{filepath.Join(src, "a.txt")}, Target: dst, ConflictPolicy: ops.ConflictAsk}})
	j := m.jobs[0]
	for len(m.pendingAsks) == 0 {
		next, _ := m.Update(<-j.events)
		m = next.(model)
	}
	if m.prompts.Kind != prompt.KindRename || m.prompts.Input != "half-typed" {
		t.Fatalf("the question replaced what the user was typing: %q %q", m.prompts.Kind, m.prompts.Input)
	}
	reply := make(chan authReply, 1)
	next, _ := m.Update(authAskMsg{Q: remote.Question{Kind: remote.AskPassword, Text: "Password", Secret: true}, Reply: reply})
	m = next.(model)
	if m.prompts.Kind != prompt.KindRename || len(reply) != 0 {
		t.Fatalf("a password question must wait too: %q", m.prompts.Kind)
	}
	pressKey(t, &m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.prompts.Kind != prompt.KindAuth || !m.promptSecret {
		t.Fatalf("the password question comes first now: %q", m.prompts.Kind)
	}
	m.prompts.Input = "pw"
	pressKey(t, &m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if r := <-reply; r.Answer != "pw" || r.Err != nil {
		t.Fatalf("reply = %+v", r)
	}
	if m.prompts.Kind != prompt.KindConflict {
		t.Fatalf("then the conflict: %q", m.prompts.Kind)
	}
	m.prompts.Selected = 1 // Overwrite
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "new" {
		t.Fatalf("content %q (%s)", b, m.status)
	}
}

func TestPrompts_ActOnWhatWasShownWhenTheyOpened(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(src, n), n)
	}
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "b.txt")
	m.beginRename()
	os.Remove(filepath.Join(src, "a.txt")) // another program changes the folder meanwhile
	m.refreshAll()
	m.active().Cursor = len(m.active().Entries) - 1
	m.prompts.Input = "renamed.txt"
	m.submitPrompt()
	if b, _ := os.ReadFile(filepath.Join(src, "renamed.txt")); string(b) != "b.txt" {
		t.Fatalf("renamed the wrong item: %q (%s)", b, m.status)
	}
	cursorTo(t, &m, "renamed.txt")
	m.beginMoveCopyPrompt(ops.TaskMove)
	cursorTo(t, &m, "c.txt")
	m.submitPrompt()
	pumpJob(t, &m, nil)
	if got := dirNames(t, dst); !slices.Equal(got, []string{"renamed.txt"}) {
		t.Fatalf("moved %v", got)
	}
}

func TestSelection_DoesNotOutliveItsFolder(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "x.txt"), "x")
	for _, n := range []string{"b.txt", "a.txt"} {
		writeFile(t, filepath.Join(root, n), n)
	}
	m := newTestModel(t, root, root)
	selectAll(&m, "a.txt", "b.txt")
	m.cfg.SortAsc = false
	m.resortPanes()
	if got := m.operablePaths(); len(got) != 2 || filepath.Base(got[0]) != "b.txt" {
		t.Fatalf("items should come in the order shown: %v", got)
	}
	readDirFunc = func(string, bool, fs.SortMode, bool) ([]fs.Entry, error) { return nil, os.ErrPermission }
	t.Cleanup(func() { readDirFunc = fs.ReadDir })
	m.navigateTo(m.active(), filepath.Join(root, "sub"), true)
	if len(m.active().LocalSelection) != 0 || len(m.operablePaths()) != 0 {
		t.Fatalf("an unseen selection is left: %v", m.operablePaths())
	}
	readDirFunc = fs.ReadDir
	m.historyBack()
	if len(m.active().Entries) == 0 || m.active().Error != "" {
		t.Fatalf("history back: %q", m.active().Error)
	}
}

func TestQueue_StartedTwiceRunsOnce(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "a")
	m := newTestModel(t, src, dst)
	m.queue.AddWithPolicy(ops.TaskCopy, []string{filepath.Join(src, "a.txt")}, dst, ops.ConflictRename)
	m.executeQueue()
	m.executeQueue()
	if len(m.jobs)+len(m.jobBacklog) != 1 {
		t.Fatalf("jobs=%d waiting=%d", len(m.jobs), len(m.jobBacklog))
	}
	pumpJob(t, &m, nil)
	if got := dirNames(t, dst); len(got) != 1 {
		t.Fatalf("copied twice: %v", got)
	}
}

func TestMouse_WindowOnTopKeepsClicks(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.width, m.height, m.enableMouse = 120, 30, true
	m.openPrompt(prompt.KindCreate, "Create", "typed")
	for x := 0; x < 120; x += 6 {
		for _, y := range []int{0, 29} {
			next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			if m.prompts.Kind != prompt.KindCreate || m.prompts.Input != "typed" {
				t.Fatalf("a click at %d,%d went behind the dialog: %q", x, y, m.prompts.Kind)
			}
		}
	}
}

func TestLocalListing_ChangeDuringASlowListingIsNotLost(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "one"), "1")
	m := newTestModel(t, root, t.TempDir())
	prev := localListBudget
	localListBudget = time.Millisecond
	gate := make(chan struct{})
	readDirFunc = func(p string, h bool, s fs.SortMode, asc bool) ([]fs.Entry, error) {
		out, err := fs.ReadDir(p, h, s, asc)
		<-gate
		return out, err
	}
	t.Cleanup(func() { localListBudget, readDirFunc = prev, fs.ReadDir })
	m.pendingCmds = nil
	m.loadPane(&m.panes[0])
	cmd := m.pendingCmds[0]
	time.Sleep(50 * time.Millisecond) // the folder has been read by now
	writeFile(t, filepath.Join(root, "two"), "2")
	m.loadPane(&m.panes[0]) // the watcher's refresh, while the first listing is pending
	localListBudget = 10 * time.Second
	close(gate)
	next, _ := m.Update(cmd())
	m = next.(model)
	cursorTo(t, &m, "two")
}

func TestJump_BackspaceRemovesOneCharacter(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "über.txt"), "x")
	m := newTestModel(t, root, root)
	m.handleTypedJump([]rune("üé"))
	m.backspaceTypedJump()
	if m.jumpBuffer != "ü" {
		t.Fatalf("buffer = %q", m.jumpBuffer)
	}
}

func TestCreate_ExistingFolderIsNotOursToUndo(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "box"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, root, root)
	m.openPrompt(prompt.KindCreate, "Create", "")
	m.prompts.Input = "box/"
	m.submitPrompt()
	m.undoLast()
	if _, err := os.Stat(filepath.Join(root, "box")); err != nil || !strings.Contains(m.status, "Nothing to undo") {
		t.Fatalf("undo removed a folder that was there before: %v %q", err, m.status)
	}
}

func TestRecover_FindsStagingItemsInsideMergedFolders(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "photos", "2026")
	writeFile(t, filepath.Join(deep, ".a.jpg.bc-old-1-0"), "old")
	dirs := map[string]bool{}
	stagingDirs(filepath.Join(root, "photos"), dirs, time.Now().Add(time.Minute))
	if !dirs[deep] || len(dirs) != 1 {
		t.Fatalf("dirs = %v", dirs)
	}
}
