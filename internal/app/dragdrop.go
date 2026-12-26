package app

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
)

// Drag and drop between panes: press on an item (or on one of several selected items),
// drag it onto another pane — or onto a folder in a pane — and release. A menu then asks
// Copy, Move or Cancel (Copy first; Shift held on release puts Move first), and the
// operation runs as a normal background job with the usual conflict rules. Nothing
// happens without that choice, so a slipped drag is harmless.

// dragState is a drag in progress.
type dragState struct {
	from           int      // pane the items come from
	paths          []string // what is dragged
	startX, startY int
	active         bool   // moved far enough to be a drag rather than a click
	resetTo        string // released without dragging: select only this item
	target         int    // pane under the pointer, or -1
	targetDir      string // where a drop would go, or ""
}

// beginDrag records a press on an item that may turn into a drag.
func (m *model) beginDrag(paneIdx int, ev mouseEvent, resetTo string) {
	paths := m.operablePaths()
	if len(paths) == 0 {
		m.drag = nil
		return
	}
	m.drag = &dragState{from: paneIdx, paths: paths, startX: ev.X, startY: ev.Y, resetTo: resetTo, target: -1}
}

// updateDrag follows the pointer while the button is held.
func (m *model) updateDrag(ev mouseEvent) {
	d := m.drag
	if !d.active {
		if abs(ev.X-d.startX) < 2 && ev.Y == d.startY {
			return
		}
		d.active = true
	}
	d.target, d.targetDir = -1, ""
	r, ok := m.paneRectAt(ev.X, ev.Y)
	if !ok || m.panes[r.idx].isInfo() {
		m.status = uiText("m_status_drag_moving", map[string]any{"Count": len(d.paths)}, "Dragging")
		return
	}
	p := m.panes[r.idx]
	dir := p.Path
	// Over a folder in the pane: drop into that folder (unless it is being dragged).
	if _, idx, ok := m.paneHit(ev.X, ev.Y); ok && idx < len(p.Entries) {
		if e := p.Entries[idx]; e.IsDir && e.Name != ".." && !slices.Contains(d.paths, e.Path) && m.isOperableEntry(&p, e) {
			dir = e.Path
		}
	}
	if r.idx == d.from && dir == p.Path {
		m.status = uiText("m_status_drag_moving", map[string]any{"Count": len(d.paths)}, "Dragging")
		return // the items' own folder
	}
	if m.validateOpTarget(dir) != nil {
		m.status = uiText("m_status_drag_no_target", map[string]any{"Path": safeName(displayPath(dir))}, "Cannot drop here")
		return
	}
	d.target, d.targetDir = r.idx, dir
	m.status = uiText("m_status_drag_over", map[string]any{"Count": len(d.paths), "Path": safeName(displayPath(dir))}, "Drop to copy or move")
}

// endDrag finishes a press: a drop opens the Copy/Move menu; a click without dragging
// settles the selection.
func (m *model) endDrag(ev mouseEvent) {
	d := m.drag
	m.drag = nil
	if d == nil {
		return
	}
	if !d.active {
		if d.resetTo != "" {
			p := &m.panes[d.from]
			p.LocalSelection = map[string]struct{}{d.resetTo: {}}
		}
		return
	}
	if d.targetDir == "" {
		m.status = uiText("m_status_drag_canceled", nil, "Drag canceled")
		return
	}
	for _, p := range d.paths {
		if ops.SamePath(filepath.Dir(p), d.targetDir) && !strings.HasPrefix(p, "ssh://") {
			m.status = uiText("m_status_drag_same_folder", nil, "The items are already in that folder")
			return
		}
	}
	m.pendingDrop = &pendingDrop{paths: d.paths, target: d.targetDir}
	options := []string{
		uiText("m_opt_drop_copy", nil, "Copy here"),
		uiText("m_opt_drop_move", nil, "Move here"),
		uiText("m_opt_cancel", nil, "Cancel"),
	}
	sel := 0
	if ev.Shift {
		sel = 1
	}
	title := uiText("m_title_drop", map[string]any{"Count": len(d.paths), "Path": safeName(displayPath(d.targetDir))}, "Drop items")
	m.openConfirm(prompt.KindDrop, title, options, sel)
}

// pendingDrop is a drop waiting for Copy or Move.
type pendingDrop struct {
	paths  []string
	target string
}

// submitDrop runs the chosen operation.
func (m *model) submitDrop(sel int) {
	d := m.pendingDrop
	m.pendingDrop = nil
	if d == nil || sel < 0 || sel > 1 {
		m.status = uiText("m_status_drag_canceled", nil, "Drag canceled")
		return
	}
	kind := ops.TaskCopy
	if sel == 1 {
		kind = ops.TaskMove
		if m.refuseProtectedMove(d.paths) {
			return
		}
	}
	if err := m.validateOpTarget(d.target); err != nil {
		m.status = err.Error()
		return
	}
	m.startJob("drop", []ops.Task{{Type: kind, Sources: d.paths, Target: d.target, ConflictPolicy: m.queuePolicy}})
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
