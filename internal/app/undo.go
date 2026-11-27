package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/backup"
	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/trash"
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
}

func (m *model) pushUndo(r undoRec) {
	r.when = time.Now()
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
	m.undo = m.undo[:len(m.undo)-1]
	n, err := m.applyUndo(r)
	m.reportUndo(r, n, err)
	m.refreshAll()
	return nil
}

func (m *model) reportUndo(r undoRec, n int, err error) {
	if err != nil {
		m.status = uiText("m_status_undo_failed", map[string]any{"Error": err.Error(), "Done": n}, "Undo failed: "+err.Error())
		return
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

// applyUndo performs the reverse change and returns how many items it restored.
func (m *model) applyUndo(r undoRec) (int, error) {
	done := 0
	switch r.kind {
	case undoRename, undoMove:
		for _, pr := range r.pairs {
			orig, now := pr[0], pr[1]
			if exists(orig) {
				return done, fmt.Errorf("%s exists again; not replacing it", orig)
			}
			if !exists(now) {
				return done, fmt.Errorf("%s is gone", now)
			}
			if err := os.MkdirAll(filepath.Dir(orig), 0o755); err != nil {
				return done, err
			}
			if err := os.Rename(now, orig); err != nil {
				return done, fmt.Errorf("move %s back: %w", now, err)
			}
			done++
		}
	case undoCreate:
		for _, pr := range r.pairs {
			p := pr[0]
			fi, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if fi.IsDir() {
				if entries, _ := os.ReadDir(p); len(entries) > 0 {
					return done, fmt.Errorf("%s is no longer empty; not deleting it", p)
				}
			} else if fi.Size() > 0 {
				return done, fmt.Errorf("%s has content now; not deleting it", p)
			}
			if err := os.Remove(p); err != nil {
				return done, err
			}
			done++
		}
	case undoTrash:
		for _, pr := range r.pairs {
			it, ok := trashListFn(pr[0], r.when)
			if !ok {
				return done, fmt.Errorf("%s is no longer in the trash", filepath.Base(pr[0]))
			}
			if _, err := trashRestoreFn(it, ""); err != nil {
				return done, err
			}
			done++
		}
	case undoReplace:
		set, err := backup.Open(r.dir)
		if err != nil {
			return 0, err
		}
		paths, err := set.Restore()
		return len(paths), err
	case undoCopy:
		var copies []string
		for _, pr := range r.pairs {
			if exists(pr[1]) {
				copies = append(copies, pr[1])
			}
		}
		if len(copies) == 0 {
			return 0, errors.New("the copies are gone")
		}
		if err := trashMoveAll(copies); err != nil {
			return 0, err
		}
		return len(copies), nil
	}
	return done, nil
}

// submitUndoCopy runs a confirmed copy undo.
func (m *model) submitUndoCopy(choice int) {
	r := m.pendingUndo
	m.pendingUndo = nil
	m.prompts.Close()
	if r == nil || choice != 1 {
		m.status = uiText("m_status_canceled", nil, "Canceled")
		return
	}
	m.undo = m.undo[:len(m.undo)-1]
	n, err := m.applyUndo(*r)
	m.reportUndo(*r, n, err)
	m.refreshAll()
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
