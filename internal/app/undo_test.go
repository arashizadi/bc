package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/trash"
)

// ctrlZ undoes through the key binding (the footer-layer timer it starts is not waited for).
func ctrlZ(t *testing.T, m model) model {
	t.Helper()
	if a := mapKey(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}); a != ActionUndo {
		t.Fatalf("Ctrl+Z maps to %v", a)
	}
	m.undoLast()
	return m
}

func TestUndo_RenameAndCreate(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "a.txt")
	m.beginRename()
	m.prompts.Input = "b.txt"
	m.submitPrompt()
	m = ctrlZ(t, m)
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil || !strings.Contains(m.status, "rename") {
		t.Fatalf("rename not undone: %v %q", err, m.status)
	}
	m.openPrompt(prompt.KindCreate, "Create", "")
	m.prompts.Input = "new.txt"
	m.submitPrompt()
	m = ctrlZ(t, m)
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("create not undone")
	}
	m.openPrompt(prompt.KindCreate, "Create", "")
	m.prompts.Input = "box/"
	m.submitPrompt()
	writeFile(t, filepath.Join(root, "box", "kept.txt"), "k")
	m = ctrlZ(t, m)
	if _, err := os.Stat(filepath.Join(root, "box", "kept.txt")); err != nil || !strings.Contains(m.status, "no longer empty") {
		t.Fatalf("a folder that gained content must not be deleted: %v %q", err, m.status)
	}
}

func TestUndo_MoveAndCopyIntoFreePlaces(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "m.txt"), "m")
	writeFile(t, filepath.Join(src, "c.txt"), "c")
	m := newTestModel(t, src, dst)
	m.queue.AddWithPolicy(ops.TaskMove, []string{filepath.Join(src, "m.txt")}, dst, ops.ConflictSkip)
	m.executeQueue()
	pumpJob(t, &m, nil)
	m = ctrlZ(t, m)
	if _, err := os.Stat(filepath.Join(src, "m.txt")); err != nil {
		t.Fatalf("move not undone: %q", m.status)
	}
	m.queue.AddWithPolicy(ops.TaskCopy, []string{filepath.Join(src, "c.txt")}, dst, ops.ConflictSkip)
	m.executeQueue()
	pumpJob(t, &m, nil)
	m = ctrlZ(t, m)
	if m.prompts.Kind != prompt.KindUndoCopy {
		t.Fatal("undoing a copy deletes something, so it asks first")
	}
	m.submitUndoCopy(1)
	if _, err := os.Stat(filepath.Join(dst, "c.txt")); !os.IsNotExist(err) {
		t.Fatal("the copy should go to the trash")
	}
	if _, err := os.Stat(filepath.Join(src, "c.txt")); err != nil {
		t.Fatal("the original must stay")
	}
}

func TestUndo_MergeIsNotUndoable(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "d", "new.txt"), "n")
	writeFile(t, filepath.Join(dst, "d", "old.txt"), "o")
	m := newTestModel(t, src, dst)
	m.queue.AddWithPolicy(ops.TaskMove, []string{filepath.Join(src, "d")}, dst, ops.ConflictSkip)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if len(m.undo) != 0 {
		t.Fatalf("a merge mixes old and new items: not undoable, got %+v", m.undo)
	}
}

func TestUndo_TrashAndReplace(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	f := filepath.Join(root, "gone.txt")
	writeFile(t, f, "precious")
	prevMove, prevFind, prevRestore := trashMoveAll, trashListFn, trashRestoreFn
	t.Cleanup(func() { trashMoveAll, trashListFn, trashRestoreFn = prevMove, prevFind, prevRestore })
	trashMoveAll = func(paths []string) error {
		for _, p := range paths {
			if err := os.Rename(p, filepath.Join(bin, filepath.Base(p))); err != nil {
				return err
			}
		}
		return nil
	}
	trashListFn = func(p string, since time.Time) (trash.Item, bool) {
		return trash.Item{ID: filepath.Join(bin, filepath.Base(p)), OriginalPath: p}, true
	}
	trashRestoreFn = func(it trash.Item, to string) (string, error) {
		return it.OriginalPath, os.Rename(it.ID, it.OriginalPath)
	}
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "gone.txt")
	m.requestDelete(false)
	m.prompts.Selected = 1 // Move to Trash
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	m = ctrlZ(t, m)
	if b, err := os.ReadFile(f); err != nil || string(b) != "precious" {
		t.Fatalf("trash not undone: %v %q", err, m.status)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m.searchQuery, m.searchReplace, m.searchMode = "precious", "changed", true
	m.refreshSearchResults()
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	if b, _ := os.ReadFile(f); string(b) != "changed" {
		t.Fatalf("replace did not run: %q", b)
	}
	m = ctrlZ(t, m)
	if b, _ := os.ReadFile(f); string(b) != "precious" {
		t.Fatalf("replace not undone: %q (%s)", b, m.status)
	}
	m = ctrlZ(t, m)
	if !strings.Contains(m.status, "Nothing to undo") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestTrashBrowser_RestoresWhereItCameFrom(t *testing.T) {
	root := t.TempDir()
	var restored []string
	prevItems, prevRestore := trashItemsFn, trashRestoreFn
	t.Cleanup(func() { trashItemsFn, trashRestoreFn = prevItems, prevRestore })
	trashItemsFn = func() ([]trash.Item, error) {
		return []trash.Item{
			{Name: "report.docx", OriginalPath: `C:\docs\report.docx`, Deleted: time.Now(), Size: 2048},
			{Name: "photo.jpg", Deleted: time.Now().Add(-time.Hour)}, // macOS: unknown origin
		}, nil
	}
	trashRestoreFn = func(it trash.Item, to string) (string, error) {
		restored = append(restored, it.Name+"->"+to)
		return filepath.Join(to, it.Name), nil
	}
	m := newTestModel(t, root, root)
	m.openTrashBrowser()
	if m.prompts.Kind != prompt.KindPick || !strings.Contains(m.prompts.Options[0], "report.docx") {
		t.Fatalf("options = %v", m.prompts.Options)
	}
	m.submitConfirmPrompt()
	m.openTrashBrowser()
	m.prompts.Selected = 1
	m.submitConfirmPrompt()
	if len(restored) != 2 || restored[0] != "report.docx->" || restored[1] != "photo.jpg->"+root {
		t.Fatalf("restored = %v", restored)
	}
}

func TestUndo_CaseOnlyRename(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "readme"), "r")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "readme")
	m.beginRename()
	m.prompts.Input = "README"
	m.submitPrompt()
	m.undoLast()
	if got := dirNames(t, root); len(got) != 1 || got[0] != "readme" {
		t.Fatalf("names = %v (%s)", got, m.status)
	}
}

func TestUndo_KeepsWhatCouldNotBeRestored(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, n := range []string{"a", "b"} {
		writeFile(t, filepath.Join(dst, n), n)
	}
	writeFile(t, filepath.Join(src, "a"), "in the way")
	m := newTestModel(t, src, dst)
	m.pushUndo(undoRec{kind: undoCreate, pairs: [][2]string{{filepath.Join(src, "nothing")}}})
	m.pushUndo(undoRec{kind: undoMove, pairs: [][2]string{{filepath.Join(src, "a"), filepath.Join(dst, "a")}, {filepath.Join(src, "b"), filepath.Join(dst, "b")}}})
	m.undoLast()
	if b, _ := os.ReadFile(filepath.Join(src, "b")); string(b) != "b" {
		t.Fatalf("the other item should still come back: %q (%s)", b, m.status)
	}
	if len(m.undo) != 2 || len(m.undo[1].pairs) != 1 {
		t.Fatalf("the failed item should stay undoable: %+v", m.undo)
	}
	os.Remove(filepath.Join(src, "a"))
	m.undoLast()
	if b, _ := os.ReadFile(filepath.Join(src, "a")); string(b) != "a" || len(m.undo) != 1 {
		t.Fatalf("second try: %q %+v (%s)", b, m.undo, m.status)
	}
	// A record that never works does not block the ones before it.
	m.pushUndo(undoRec{kind: undoMove, pairs: [][2]string{{filepath.Join(src, "x"), filepath.Join(dst, "gone")}}})
	m.undoLast()
	m.undoLast()
	if len(m.undo) != 1 {
		t.Fatalf("stuck record: %+v", m.undo)
	}
}

func TestUndo_MoveBetweenDrivesRunsAsAJob(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(dst, "a.txt"), "a")
	osRename = func(string, string) error {
		return errors.New("The system cannot move the file to a different disk drive.")
	}
	t.Cleanup(func() { osRename = os.Rename })
	m := newTestModel(t, src, dst)
	m.pushUndo(undoRec{kind: undoMove, pairs: [][2]string{{filepath.Join(src, "a.txt"), filepath.Join(dst, "a.txt")}}})
	m.undoLast()
	pumpJob(t, &m, nil)
	if b, err := os.ReadFile(filepath.Join(src, "a.txt")); err != nil || string(b) != "a" {
		t.Fatalf("not moved back: %q %v (%s)", b, err, m.status)
	}
	if len(m.undo) != 0 {
		t.Fatalf("undoing must not be undoable itself: %+v", m.undo)
	}
}

func TestUndo_ReplaceLeavesLaterEditsAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	one, two := filepath.Join(root, "1.txt"), filepath.Join(root, "2.txt")
	writeFile(t, one, "old text")
	writeFile(t, two, "old text")
	m := newTestModel(t, root, root)
	m.searchQuery, m.searchReplace, m.searchMode = "old", "new", true
	m.refreshSearchResults()
	m.applySearchReplaceAll()
	m.applySearchReplaceAll()
	writeFile(t, two, "new text, and my work since")
	m.undoLast()
	a, _ := os.ReadFile(one)
	b, _ := os.ReadFile(two)
	if string(a) != "old text" || string(b) != "new text, and my work since" {
		t.Fatalf("one=%q two=%q (%s)", a, b, m.status)
	}
	if !strings.Contains(m.status, "edited") {
		t.Fatalf("the user should learn about it: %q", m.status)
	}
}
