package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/trash"
)

// fakeTrash records MoveAll calls and removes the items, like a real trash would.
func fakeTrash(t *testing.T, unrecyclable ...string) *[][]string {
	t.Helper()
	var calls [][]string
	prevCheck, prevMove := trashCheck, trashMoveAll
	t.Cleanup(func() { trashCheck, trashMoveAll = prevCheck, prevMove })
	trashCheck = func(paths []string) []trash.Problem {
		var out []trash.Problem
		for _, p := range paths {
			if slices.Contains(unrecyclable, filepath.Base(p)) {
				out = append(out, trash.Problem{Path: p, Reason: "network drive (no Recycle Bin)"})
			}
		}
		return out
	}
	trashMoveAll = func(paths []string) error {
		calls = append(calls, append([]string(nil), paths...))
		for _, p := range paths {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
		return nil
	}
	return &calls
}

func selectAll(m *model, names ...string) {
	p := m.active()
	for _, e := range p.Entries {
		if slices.Contains(names, e.Name) {
			p.LocalSelection[e.Path] = struct{}{}
		}
	}
}

func trashDialog(t *testing.T, names []string, unrecyclable []string, choice int) (dir string, calls [][]string, m model) {
	t.Helper()
	dir = t.TempDir()
	for _, n := range names {
		writeFile(t, filepath.Join(dir, n), n)
	}
	c := fakeTrash(t, unrecyclable...)
	m = newTestModel(t, dir, t.TempDir())
	selectAll(&m, names...)
	m.requestDelete(false)
	m.confirmTrash()
	pumpJob(t, &m, nil)
	if len(unrecyclable) > 0 {
		if m.prompts.Kind != prompt.KindTrashFallback {
			t.Fatalf("expected the can't-trash dialog, got %q", m.prompts.Kind)
		}
		if !strings.Contains(m.prompts.Title, "network drive") {
			t.Fatalf("dialog should give the reason: %q", m.prompts.Title)
		}
		m.submitTrashFallback(choice)
		pumpJob(t, &m, nil)
	}
	return dir, *c, m
}

func TestTrash_AllRecyclableGoInOneCall(t *testing.T) {
	dir, calls, m := trashDialog(t, []string{"a.txt", "b.txt", "c.txt"}, nil, 0)
	if len(calls) != 1 || len(calls[0]) != 3 {
		t.Fatalf("want one batched trash call with 3 items, got %v", calls)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("items left: %v (%s)", entries, m.status)
	}
}

func TestTrash_UnrecyclableKeptWhenChosen(t *testing.T) {
	dir, calls, m := trashDialog(t, []string{"a.txt", "net.txt"}, []string{"net.txt"}, 1)
	if len(calls) != 1 || len(calls[0]) != 1 || filepath.Base(calls[0][0]) != "a.txt" {
		t.Fatalf("only the recyclable item should be trashed: %v", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "net.txt")); err != nil {
		t.Fatalf("the unrecyclable item must be kept: %v", err)
	}
	if !strings.Contains(m.status, "kept 1") {
		t.Fatalf("status should mention the kept item: %q", m.status)
	}
}

func TestTrash_UnrecyclableDeletedPermanentlyWhenChosen(t *testing.T) {
	dir, calls, _ := trashDialog(t, []string{"a.txt", "net.txt"}, []string{"net.txt"}, 2)
	if len(calls) != 1 || len(calls[0]) != 1 {
		t.Fatalf("trash calls: %v", calls)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("both items should be gone: %v", entries)
	}
}

func TestTrash_CancelLeavesEverything(t *testing.T) {
	dir, calls, m := trashDialog(t, []string{"a.txt", "net.txt"}, []string{"net.txt"}, 0)
	if len(calls) != 0 {
		t.Fatalf("nothing should be trashed: %v", calls)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("items changed: %v", entries)
	}
	if m.deletePending {
		t.Fatal("delete should be reset after cancel")
	}
}

func TestDelete_FilesOnlyRefusesRemoteFolders(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	prof := remote.Profile{Name: "srv", Type: "ssh", Host: "example.invalid", Port: 22, User: "u"}
	m.cfg.Connections = []remote.Profile{prof}
	dir := buildSSHPanePath(connectionKey(prof), "/data")
	p := m.active()
	p.Path = dir
	p.Entries = []fs.Entry{{Name: "photos", Path: dir + "/photos", IsDir: true}, {Name: "a.txt", Path: dir + "/a.txt"}}
	m.requestDelete(true)
	if m.deletePending || m.prompts.Active() || !strings.Contains(m.status, "Files only") {
		t.Fatalf("\"files only\" on a remote folder would delete all of it: pending=%v status=%q", m.deletePending, m.status)
	}
	p.Cursor = 1
	m.requestDelete(true)
	if !m.deletePending || m.prompts.Kind != prompt.KindDelete {
		t.Fatalf("a remote file can still be deleted: %q", m.status)
	}
}

func TestTrash_RefusalMarksNothingAsDone(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "a")
	fakeTrash(t)
	trashMoveAll = func([]string) error { return errors.New("the trash is not available") }
	m := newTestModel(t, dir, t.TempDir())
	cursorTo(t, &m, "a.txt")
	m.requestDelete(false)
	m.confirmTrash()
	pumpJob(t, &m, nil)
	if !strings.Contains(m.status, "failed") || strings.Contains(m.status, "1 deleted") {
		t.Fatalf("status = %q", m.status)
	}
	if len(m.undo) != 0 {
		t.Fatalf("nothing reached the trash, so there is nothing to undo: %+v", m.undo)
	}
}

func TestDelete_EscForgetsThePendingDelete(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "a")
	m := newTestModel(t, dir, t.TempDir())
	cursorTo(t, &m, "a.txt")
	m.requestDelete(false)
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	if m.deletePending || m.prompts.Active() {
		t.Fatalf("Esc should drop the delete: pending=%v", m.deletePending)
	}
	if strings.Contains(m.status, "\n") {
		t.Fatalf("the status line must stay one line: %q", m.status)
	}
}
