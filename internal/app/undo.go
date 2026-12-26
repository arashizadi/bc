package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/backup"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/trash"
)

// Undo (Ctrl+Z) reverses the last undoable change of this session: a rename, a create, a
// move or copy into a free place, a move to the trash, or a search & replace. Changes that
// merged into or overwrote existing items are not undoable (their old state is gone or
// mixed), and an undo that would itself replace something is refused.

const maxUndo = 50

type undoKind int

const (
	undoRename undoKind = iota
	undoCreate
	undoMove
	undoCopy
	undoTrash
	undoReplace
)

type undoRec struct {
	kind  undoKind
	pairs [][2]string // rename/move/copy: {original, now}; create/trash: {path, ""}
	when  time.Time
	dir   string // replace: backup set folder
	seq   int    // identifies the record
	stuck bool   // an undo already failed without restoring anything
}

func (m *model) pushUndo(r undoRec) {
	r.when = time.Now()
	m.undoSeq++
	r.seq = m.undoSeq
	m.undo = append(m.undo, r)
	if len(m.undo) > maxUndo {
		m.undo = m.undo[len(m.undo)-maxUndo:]
	}
}

// trashListFn / trashRestoreFn are replaced in tests so they never touch the real trash.
var (
	trashListFn    = trash.FindTrashed
	trashRestoreFn = trash.Restore
)

// undoLast reverses the newest undoable change.
func (m *model) undoLast() tea.Cmd {
	if len(m.undo) == 0 {
		m.status = uiText("m_status_undo_empty", nil, "Nothing to undo")
		return nil
	}
	r := m.undo[len(m.undo)-1]
	if r.kind == undoCopy {
		// Undoing a copy deletes something: ask first, and use the trash.
		m.pendingUndo = &r
		var names []string
		for _, p := range r.pairs {
			names = append(names, "  "+p[1])
		}
		m.openConfirm(prompt.KindUndoCopy, uiText("m_title_undo_copy", map[string]any{"Count": len(r.pairs)}, "Undo the copy?")+"\n"+strings.Join(names, "\n"),
			[]string{uiText("m_opt_no", nil, "No"), uiText("m_opt_undo_copy_trash", nil, "Move the copies to the trash")}, 0)
		return nil
	}
	m.runUndo(r)
	return nil
}

// runUndo reverses r, which leaves the list unless some of its items could not be restored:
// those can be tried again. A record that fails twice in a row without any progress is
// dropped, so it does not block the changes before it.
func (m *model) runUndo(r undoRec) {
	at := slices.IndexFunc(m.undo, func(u undoRec) bool { return u.seq == r.seq })
	if at < 0 {
		return
	}
	n, left, err := m.applyUndo(r)
	switch {
	case err == nil || len(left) == 0 || r.stuck && n == 0:
		m.undo = slices.Delete(m.undo, at, at+1)
	default:
		m.undo[at].pairs, m.undo[at].stuck = left, n == 0
	}
	m.reportUndo(r, n, err)
	m.refreshAll()
}

func (m *model) reportUndo(r undoRec, n int, err error) {
	if err != nil {
		m.status = uiText("m_status_undo_failed", map[string]any{"Error": err.Error(), "Done": n}, "Undo failed: "+err.Error())
		return
	}
	if n == 0 {
		return // a background job reports itself
	}
	m.status = uiText("m_status_undone", map[string]any{"Kind": undoLabel(r.kind), "Count": n}, "Undone")
}

func undoLabel(k undoKind) string {
	switch k {
	case undoRename:
		return uiText("undo_kind_rename", nil, "rename")
	case undoCreate:
		return uiText("undo_kind_create", nil, "create")
	case undoMove:
		return uiText("undo_kind_move", nil, "move")
	case undoCopy:
		return uiText("undo_kind_copy", nil, "copy")
	case undoTrash:
		return uiText("undo_kind_trash", nil, "move to trash")
	}
	return uiText("undo_kind_replace", nil, "replace")
}

// applyUndo performs the reverse change. It returns how many items it restored, the pairs
// that could not be, and the first reason. One failing item does not stop the others.
func (m *model) applyUndo(r undoRec) (done int, left [][2]string, first error) {
	each := func(fn func(pr [2]string) error) {
		for _, pr := range slices.Backward(r.pairs) {
			if err := fn(pr); err != nil {
				left = append(left, pr)
				if first == nil {
					first = err
				}
				continue
			}
			done++
		}
		slices.Reverse(left)
	}
	switch r.kind {
	case undoRename:
		// All names at once, so swapped names can be swapped back.
		var back []renamePair
		moving := map[string]bool{}
		for _, pr := range r.pairs {
			moving[compareKey(pr[1])] = true
			back = append(back, renamePair{from: pr[1], to: pr[0]})
		}
		for _, b := range back {
			if !exists(b.from) {
				return 0, r.pairs, fmt.Errorf("%s is gone", b.from)
			}
			if exists(b.to) && !moving[compareKey(b.to)] {
				return 0, r.pairs, fmt.Errorf("%s exists again; not replacing it", b.to)
			}
		}
		if err := renameAll(back); err != nil {
			return 0, r.pairs, err
		}
		return len(back), nil, nil
	case undoMove:
		var jobs []ops.Task
		each(func(pr [2]string) error {
			orig, now := pr[0], pr[1]
			if exists(orig) {
				return fmt.Errorf("%s exists again; not replacing it", orig)
			}
			if !exists(now) {
				return fmt.Errorf("%s is gone", now)
			}
			if err := os.MkdirAll(filepath.Dir(orig), 0o755); err != nil {
				return err
			}
			err := osRename(now, orig)
			if err != nil && ops.IsCrossDevice(err) && filepath.Base(orig) == filepath.Base(now) {
				// Back to the other drive: a copy and delete, in the background.
				jobs = append(jobs, ops.Task{ID: newTaskID(), Type: ops.TaskMove, Sources: []string{now}, Target: filepath.Dir(orig), ConflictPolicy: ops.ConflictSkip})
				done-- // not restored yet
				return nil
			}
			if err != nil {
				return fmt.Errorf("move %s back: %w", now, err)
			}
			return nil
		})
		if len(jobs) > 0 {
			m.startJob("undo", jobs)
		}
	case undoCreate:
		each(func(pr [2]string) error {
			p := pr[0]
			fi, err := os.Lstat(p)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if fi.IsDir() {
				if entries, err := os.ReadDir(p); err != nil {
					return err
				} else if len(entries) > 0 {
					return fmt.Errorf("%s is no longer empty; not deleting it", p)
				}
			} else if fi.Size() > 0 {
				return fmt.Errorf("%s has content now; not deleting it", p)
			}
			return os.Remove(p)
		})
	case undoTrash:
		each(func(pr [2]string) error {
			it, ok := trashListFn(pr[0], r.when)
			if !ok {
				return fmt.Errorf("%s is no longer in the trash", filepath.Base(pr[0]))
			}
			_, err := trashRestoreFn(it, "")
			return err
		})
	case undoReplace:
		set, err := backup.Open(r.dir)
		if err != nil {
			return 0, nil, err
		}
		paths, changed, err := set.Restore()
		if err == nil && len(changed) > 0 {
			err = errors.New(uiText("m_err_undo_edited", map[string]any{"Count": len(changed), "Name": filepath.Base(changed[0]), "Dir": r.dir},
				fmt.Sprintf("%d file(s) were edited since and were left alone (their old versions are in %s)", len(changed), r.dir)))
		}
		return len(paths), nil, err
	case undoCopy:
		var copies []string
		for _, pr := range r.pairs {
			if exists(pr[1]) {
				copies = append(copies, pr[1])
			}
		}
		if len(copies) == 0 {
			return 0, nil, errors.New("the copies are gone")
		}
		if err := trashMoveAll(copies); err != nil {
			return 0, r.pairs, err
		}
		return len(copies), nil, nil
	}
	return done, left, first
}

// osRename is replaced in tests to stand in for a move between drives.
var osRename = os.Rename

// submitUndoCopy runs a confirmed copy undo.
func (m *model) submitUndoCopy(choice int) {
	r := m.pendingUndo
	m.pendingUndo = nil
	m.prompts.Close()
	if r == nil || choice != 1 {
		m.status = uiText("m_status_canceled", nil, "Canceled")
		return
	}
	m.runUndo(*r) // by its number: a job may have finished meanwhile and added a record
}

// recordPlaced turns a finished move/copy job's placements into undo records.
func (m *model) recordPlaced(tasks []ops.Task, placed [][3]string) {
	moves, copies := undoRec{kind: undoMove}, undoRec{kind: undoCopy}
	for _, p := range placed {
		if strings.HasPrefix(p[1], "ssh://") || strings.HasPrefix(p[2], "ssh://") {
			continue // remote changes are not undoable yet
		}
		if p[0] == string(ops.TaskMove) {
			moves.pairs = append(moves.pairs, [2]string{p[1], p[2]})
		} else {
			copies.pairs = append(copies.pairs, [2]string{p[1], p[2]})
		}
	}
	if len(moves.pairs) > 0 {
		m.pushUndo(moves)
	}
	if len(copies.pairs) > 0 {
		m.pushUndo(copies)
	}
}
