package app

import (
	"context"
	"errors"
	"fmt"
	stdfs "io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/arashizadi/bc/internal/atomicfile"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/export"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/trash"
)

func (m *model) toggleLocalSelection() {
	e, ok := m.currentEntry()
	if !ok {
		return
	}
	p := m.active()
	if !m.isOperableEntry(p, e) {
		m.status = uiText("m_status_not_selectable", map[string]any{"Name": e.Name}, "Cannot select "+e.Name)
		return
	}
	if _, exists := p.LocalSelection[e.Path]; exists {
		delete(p.LocalSelection, e.Path)
		m.status = uiText("m_status_unselected", map[string]any{"Name": e.Name}, "Unselected "+e.Name)
		return
	}
	p.LocalSelection[e.Path] = struct{}{}
	m.status = uiText("m_status_selected", map[string]any{"Name": e.Name}, "Selected "+e.Name)
}

func (m *model) toggleGlobalSelection() {
	e, ok := m.currentEntry()
	if !ok {
		return
	}
	if !m.isOperableEntry(m.active(), e) {
		m.status = uiText("m_status_not_selectable", map[string]any{"Name": e.Name}, "Cannot select "+e.Name)
		return
	}
	if _, exists := m.globalSelection[e.Path]; exists {
		delete(m.globalSelection, e.Path)
		m.status = uiText("m_status_global_unselect", map[string]any{"Name": e.Name}, "Global unselect "+e.Name)
		return
	}
	m.globalSelection[e.Path] = struct{}{}
	m.status = uiText("m_status_global_select", map[string]any{"Name": e.Name}, "Global select "+e.Name)
}

func (m *model) clearLocalSelection() {
	m.active().LocalSelection = map[string]struct{}{}
	m.status = uiText("m_status_cleared_local_selection", nil, "Cleared local selection")
}

func (m *model) clearGlobalSelection() {
	m.globalSelection = map[string]struct{}{}
	m.status = uiText("m_status_cleared_global_selection", nil, "Cleared global selection")
}

func (m *model) clearAllFilters() {
	for i := range m.panes {
		m.panes[i].Filter = ""
		m.panes[i].ExtFilter = ""
	}
	m.globalFilter = ""
	m.globalExtFilter = ""
	m.refreshAll()
	m.status = uiText("m_status_cleared_all_filters", nil, "Cleared all filters")
}

// isOperableEntry reports whether an entry can be selected or used as a file-operation
// source. Parent links ("..") and virtual entries (drives, connection launchers) never can.
func (m *model) isOperableEntry(p *pane, e fs.Entry) bool {
	if e.Name == ".." || p.Path == myComputerPath {
		return false
	}
	return m.isOperablePath(e.Path)
}

func (m *model) isOperablePath(path string) bool {
	switch {
	case strings.HasPrefix(path, "ssh://"):
		_, rp, ok := m.resolveSSHPanePath(path)
		rp = strings.TrimRight(rp, "/")
		return ok && rp != "" && rp != "~" && rp != "."
	case strings.HasPrefix(path, "remote://"), strings.HasPrefix(path, kubeScheme), path == myComputerPath:
		return false
	case isArcPath(path):
		_, inner, ok := parseArcPath(path)
		return ok && inner != "" // items inside an archive can be copied out
	default:
		return ops.ValidateSource(path) == nil
	}
}

// selectedPaths lists the selected items p shows, in the order it shows them.
func selectedPaths(p *pane) []string {
	out := make([]string, 0, len(p.LocalSelection))
	for _, e := range p.Entries {
		if _, ok := p.LocalSelection[e.Path]; ok {
			out = append(out, e.Path)
		}
	}
	return out
}

// operablePaths returns selected (or cursor) paths that are safe file-operation sources.
func (m *model) operablePaths() []string {
	p := m.active()
	if p.Path == myComputerPath {
		return nil
	}
	out := make([]string, 0, len(p.LocalSelection))
	for _, k := range selectedPaths(p) {
		if m.isOperablePath(k) {
			out = append(out, k)
		}
	}
	if len(out) > 0 {
		return out
	}
	if e, ok := m.currentEntry(); ok && m.isOperableEntry(p, e) {
		return []string{e.Path}
	}
	return nil
}

// beginRename opens the rename prompt for the cursor entry when it is renameable.
func (m *model) beginRename() {
	e, ok := m.currentEntry()
	if !ok {
		return
	}
	if !m.isOperableEntry(m.active(), e) {
		m.status = uiText("m_status_not_renameable", map[string]any{"Name": e.Name}, "Cannot rename "+e.Name)
		return
	}
	if reason := m.protectedReason(e.Path); reason != "" {
		m.status = uiText("m_status_protected_refused", map[string]any{"Action": "rename", "Reason": reason}, "Refusing to rename: "+reason)
		return
	}
	if isArcPath(e.Path) {
		m.status = errArchiveReadOnly.Error()
		return
	}
	m.renaming = e // a refresh may move the cursor while the user types
	m.openPrompt("rename", "Rename", e.Name)
	m.applyRenameSelectionPreset(e.Name)
}

// renameEntry renames e within its own folder without replacing an existing item. A remote
// rename runs in the background: the returned command reports a remoteDoneMsg.
func (m *model) renameEntry(e fs.Entry, newName string) (tea.Cmd, error) {
	remoteItem := strings.HasPrefix(e.Path, "ssh://")
	if err := validateName(newName, !remoteItem && localNamesAreWindows()); err != nil {
		return nil, err
	}
	if remoteItem {
		c, rp, ok := m.resolveSSHPanePath(e.Path)
		if !ok {
			return nil, fmt.Errorf("invalid ssh path: %s", e.Path)
		}
		run := m.remoteCmd(c, func(ctx context.Context, fsys remoteFS) error {
			return fsys.rename(ctx, rp, path.Join(path.Dir(rp), newName))
		})
		return func() tea.Msg { return remoteDoneMsg{Op: "rename", Name: newName, Err: run()} }, nil
	}
	return nil, ops.RenameIn(filepath.Dir(e.Path), filepath.Base(e.Path), newName)
}

func (m *model) selectedOrCursorPaths() []string {
	if out := selectedPaths(m.active()); len(out) > 0 {
		return out
	}
	if e, ok := m.currentEntry(); ok {
		return []string{e.Path}
	}
	return nil
}

func (m *model) stageTask(t ops.TaskType) {
	sources := m.operablePaths()
	if len(sources) == 0 {
		m.status = uiText("m_status_nothing_to_queue", nil, "Nothing to queue")
		return
	}
	if t == ops.TaskMove && m.refuseProtectedMove(sources) {
		return
	}
	target := m.otherPane().Path
	if err := m.validateOpTarget(target); err != nil {
		m.status = err.Error()
		return
	}
	m.queue.AddWithPolicy(t, sources, target, m.queuePolicy)
	m.status = uiText("m_status_queued", map[string]any{"Type": t, "Count": len(sources), "Policy": m.queuePolicy}, "Queued "+string(t))
}

func (m *model) executeQueue() {
	if len(m.queue.Tasks) == 0 {
		m.status = uiText("m_status_queue_empty", nil, "Queue empty")
		return
	}
	m.startQueued("queue", m.queue.Tasks)
}

func (m *model) startQueued(source string, tasks []ops.Task) {
	waiting := m.waitingTasks(tasks)
	if len(waiting) == 0 {
		m.status = uiText("m_status_queue_running", nil, "These operations are already running (Alt+O shows them)")
		return
	}
	m.startJob(source, waiting)
}

func (m *model) executeShiftQueue() {
	if len(m.shiftQueue.Tasks) == 0 {
		m.status = uiText("m_status_shift_queue_empty", nil, "Shift queue empty")
		return
	}
	m.startQueued("shift", m.shiftQueue.Tasks)
}

func (m *model) executeTaskWithControl(t ops.Task, ctl ops.Control) error {
	switch t.Type {
	case ops.TaskRename:
		return executeRenameTask(t, ctl)
	case ops.TaskMkdir:
		return executeMkdirTask(t, ctl)
	}
	if t.Type.IsDelete() {
		return m.executeDeleteTask(t, ctl)
	}
	if t.Type == ops.TaskExtract || t.Type == ops.TaskZip {
		return executeArchiveJob(t, ctl)
	}
	if isArcPath(t.Target) || slices.ContainsFunc(t.Sources, isArcPath) {
		return m.executeArchiveTask(t, ctl)
	}
	isRemote := strings.HasPrefix(t.Target, "ssh://")
	for _, s := range t.Sources {
		if strings.HasPrefix(s, "ssh://") {
			isRemote = true
		}
	}
	if !isRemote {
		return ops.ExecuteTaskWithControl(t, ctl)
	}
	return m.executeSCPTask(t, ctl)
}

// resolveOpTarget turns a typed copy/move destination into an absolute path.
// Relative input is resolved against the active pane, not the process working directory.
func (m *model) resolveOpTarget(input string) string {
	input = strings.TrimSpace(input)
	if input == "" || strings.HasPrefix(input, "ssh://") {
		return input
	}
	input = driveRoot(expandHomePath(input))
	if !filepath.IsAbs(input) {
		base := m.active().Path
		if strings.HasPrefix(base, "ssh://") {
			if c, rp, ok := m.resolveSSHPanePath(base); ok {
				if strings.HasPrefix(input, "/") { // not absolute for Windows, but for the server
					return buildSSHPanePath(connectionKey(c), path.Clean(input))
				}
				return buildSSHPanePath(connectionKey(c), path.Join(rp, filepath.ToSlash(input)))
			}
		}
		input = filepath.Join(base, input)
	}
	return filepath.Clean(input)
}

// validateOpTarget reports why a path cannot receive copied/moved items.
func (m *model) validateOpTarget(target string) error {
	switch {
	case target == "" || target == myComputerPath || strings.HasPrefix(target, "remote://"):
		return errors.New(uiText("m_err_target_not_folder", nil, "Destination is not a folder"))
	case strings.HasPrefix(target, "ssh://"):
		if _, _, ok := m.resolveSSHPanePath(target); !ok {
			return errors.New(uiText("m_err_invalid_ssh_pane_path", nil, "invalid ssh pane path"))
		}
		return nil
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("%s: %w", uiText("m_err_target_not_folder", nil, "Destination is not a folder"), err)
	}
	if !info.IsDir() {
		return errors.New(uiText("m_err_target_not_folder", nil, "Destination is not a folder"))
	}
	return nil
}

func (m *model) requestDelete(filesOnly bool) {
	paths := m.operablePaths()
	if len(paths) == 0 {
		m.status = uiText("m_status_nothing_to_delete", nil, "Nothing to delete")
		return
	}
	if slices.ContainsFunc(paths, isArcPath) {
		m.status = errArchiveReadOnly.Error()
		return
	}
	if filesOnly {
		// A remote folder can only be removed as a whole, which is not what was asked for.
		for _, p := range paths {
			if !strings.HasPrefix(p, "ssh://") {
				continue
			}
			if e, ok := m.entryByPath(p); !ok || e.IsDir {
				m.status = uiText("m_status_files_only_local", nil, "\"Files only\" works in local folders; open the remote folder and select its files instead")
				return
			}
		}
	}
	m.deletePending = true
	m.deleteFilesOnly = filesOnly
	m.deletePaths = paths
	title := uiText("m_title_confirm_delete", map[string]any{"Count": len(paths)}, "Delete these items?")
	if filesOnly {
		title = uiText("m_title_confirm_delete_files_only", map[string]any{"Count": len(paths)}, "Delete direct files only (no recursive)?")
	}
	title += "\n" + m.deleteDryRun(paths, filesOnly) + "\n\n" + deleteSummary(paths, 8)
	opts := []string{uiText("m_opt_no", nil, "No")}
	m.deleteCanTrash = !slices.ContainsFunc(paths, func(p string) bool { return strings.HasPrefix(p, "ssh://") })
	if m.deleteCanTrash {
		opts = append(opts, uiText("m_opt_move_to_trash", nil, "Move to Trash"))
	}
	opts = append(opts, uiText("m_opt_delete_permanently", nil, "Delete permanently"))
	m.openConfirm(prompt.KindDelete, title, opts, 0)
}

// deleteSummary lists up to limit items (folders marked with a trailing separator).
func deleteSummary(paths []string, limit int) string {
	lines := make([]string, 0, limit+1)
	for i, p := range paths {
		if i == limit {
			lines = append(lines, uiText("m_delete_more", map[string]any{"Count": len(paths) - limit}, fmt.Sprintf("... and %d more", len(paths)-limit)))
			break
		}
		name := p
		if !strings.HasPrefix(p, "ssh://") {
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				name += string(os.PathSeparator)
			}
		}
		lines = append(lines, "  "+name)
	}
	return strings.Join(lines, "\n")
}

// confirmTrash checks that every item can go to the trash before trashing anything. Items
// the platform would delete permanently (network drives, removable drives, a disabled or
// too-small Recycle Bin) are listed in a second dialog instead of being destroyed silently.
func (m *model) confirmTrash() {
	if items, _ := m.protectedPaths(m.deletePaths); len(items) > 0 && !m.deleteProtectedOK {
		m.status = uiText("m_status_protected_mismatch", nil, "The name did not match; nothing was deleted")
		m.resetDelete()
		return
	}
	m.deleteToTrash = true
	items, err := m.deleteItems()
	if err != nil {
		m.status = uiText("m_status_delete_failed", map[string]any{"Error": err.Error(), "Count": 0}, "Delete failed: "+err.Error())
		m.resetDelete()
		return
	}
	problems := trashCheck(items)
	if len(problems) == 0 {
		m.confirmDelete()
		return
	}
	m.trashProblems = problems
	lines := make([]string, 0, 9)
	for i, pr := range problems {
		if i == 8 {
			lines = append(lines, uiText("m_delete_more", map[string]any{"Count": len(problems) - 8}, fmt.Sprintf("... and %d more", len(problems)-8)))
			break
		}
		lines = append(lines, "  "+pr.Path+"  ("+pr.Reason+")")
	}
	title := uiText("m_title_trash_unavailable", map[string]any{"Count": len(problems), "Total": len(items)},
		"These items can't be moved to the trash") + "\n\n" + strings.Join(lines, "\n")
	opts := []string{
		uiText("m_opt_cancel", nil, "Cancel"),
		uiText("m_opt_trash_skip_unrecyclable", nil, "Trash the others, keep these"),
		uiText("m_opt_trash_delete_unrecyclable", nil, "Trash the others, delete these permanently"),
	}
	m.openConfirm(prompt.KindTrashFallback, title, opts, 0)
}

// submitTrashFallback applies the choice made for items that cannot be trashed.
func (m *model) submitTrashFallback(choice int) {
	problems := m.trashProblems
	m.trashProblems = nil
	m.prompts.Close()
	if choice != 1 && choice != 2 {
		m.cancelDelete()
		return
	}
	bad := make(map[string]bool, len(problems))
	for _, pr := range problems {
		bad[pr.Path] = true
	}
	if choice == 2 {
		m.deleteForce = bad
	} else {
		m.deleteSkip = bad
	}
	m.confirmDelete()
}

// deleteItems lists what a delete acts on: the chosen paths, or for "files only" the
// files directly inside each chosen folder.
func (m *model) deleteItems() ([]string, error) {
	if !m.deleteFilesOnly {
		return m.deletePaths, nil
	}
	var out []string
	for _, p := range m.deletePaths {
		if strings.HasPrefix(p, "ssh://") {
			out = append(out, p)
			continue
		}
		if err := ops.ValidateSource(p); err != nil {
			return nil, err
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			out = append(out, p)
			continue
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() {
				out = append(out, filepath.Join(p, e.Name()))
			}
		}
	}
	return out, nil
}

// confirmDelete starts the confirmed delete as a background job: progress shows above the
// status bar, Pause pauses it and Ctrl+X cancels it between files.
func (m *model) confirmDelete() {
	if !m.deletePending {
		return
	}
	if items, _ := m.protectedPaths(m.deletePaths); len(items) > 0 && !m.deleteProtectedOK {
		m.status = uiText("m_status_protected_mismatch", nil, "The name did not match; nothing was deleted")
		m.resetDelete()
		return
	}
	items, err := m.deleteItems()
	if err != nil {
		m.status = uiText("m_status_delete_failed", map[string]any{"Error": err.Error(), "Count": 0}, "Delete failed: "+err.Error())
		m.record(journal.Entry{Kind: m.deleteKind(), Status: journal.StatusFailed, Error: err.Error(), Total: len(m.deletePaths), Paths: m.deletePaths})
		m.resetDelete()
		return
	}
	var toTrash, permanent []string
	kept := 0
	for _, p := range items {
		switch {
		case m.deleteSkip[p]:
			kept++
		case m.deleteToTrash && !m.deleteForce[p] && !strings.HasPrefix(p, "ssh://"):
			toTrash = append(toTrash, p)
		default:
			permanent = append(permanent, p)
		}
	}
	var tasks []ops.Task
	if len(toTrash) > 0 {
		tasks = append(tasks, ops.Task{ID: newTaskID(), Type: ops.TaskTrash, Sources: toTrash})
	}
	if len(permanent) > 0 {
		tasks = append(tasks, ops.Task{ID: newTaskID(), Type: ops.TaskDelete, Sources: permanent})
	}
	m.resetDelete()
	if len(tasks) == 0 {
		m.status = uiText("m_status_deleted_count", map[string]any{"Count": 0, "Kept": kept}, "Deleted")
		return
	}
	m.deleteKeptNext = kept
	m.startJob("delete", tasks)
}

// newTaskID returns a unique task ID for work that is not queued (deletes).
func newTaskID() string {
	var q ops.Queue
	q.Add(ops.TaskCopy, nil, "")
	return q.Tasks[0].ID
}

// executeDeleteTask runs a delete or trash task on the worker goroutine.
func (w *model) executeDeleteTask(t ops.Task, ctl ops.Control) error {
	if t.Type == ops.TaskTrash {
		err := trashMoveAll(t.Sources)
		be, partial := errors.AsType[*trash.BatchError](err)
		if err != nil && !partial {
			return err // refused before anything moved: nothing is done
		}
		failed := map[string]bool{}
		if partial {
			for _, f := range be.Failed {
				failed[f] = true
			}
		}
		for _, p := range t.Sources {
			abs, _ := filepath.Abs(p)
			if !failed[p] && !failed[abs] && ctl.Done != nil {
				ctl.Done(p)
			}
		}
		if ctl.Progress != nil {
			ctl.Progress(ops.Progress{DoneItems: len(t.Sources) - len(failed), TotalItems: len(t.Sources)})
		}
		return err
	}
	ctx := ctl.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for i, p := range t.Sources {
		if !strings.HasPrefix(p, "ssh://") {
			if err := ops.DeleteWithControl([]string{p}, ctl); err != nil {
				return err
			}
			continue
		}
		if ctx.Err() != nil {
			return ops.ErrCanceled
		}
		if !w.isOperablePath(p) {
			return fmt.Errorf("refusing to delete %s", p)
		}
		c, rp, ok := w.resolveSSHPanePath(p)
		if !ok {
			return fmt.Errorf("invalid ssh path: %s", p)
		}
		if ctl.Progress != nil {
			ctl.Progress(ops.Progress{Current: p, DoneItems: i, TotalItems: len(t.Sources)})
		}
		fsys, err := openRemoteFS(ctx, w.remotePool, c, w.prompter())
		if err != nil {
			return err
		}
		if err := fsys.removeAll(ctx, rp); err != nil {
			if ctx.Err() != nil {
				return ops.ErrCanceled
			}
			return err
		}
		if ctl.Done != nil {
			ctl.Done(p)
		}
	}
	return nil
}

func (m *model) resetDelete() {
	m.deletePending = false
	m.deleteFilesOnly = false
	m.deleteToTrash = false
	m.deletePaths = nil
	m.deleteForce = nil
	m.deleteSkip = nil
	m.trashProblems = nil
	m.deleteProtectedOK = false
}

func (m *model) deleteKind() string {
	if m.deleteToTrash {
		return "trash"
	}
	return "delete"
}

// deleteDryRun summarizes what a delete would remove (RFC §8.10). Counting stops after a
// short time budget on huge trees and then reports a lower bound.
func (m *model) deleteDryRun(paths []string, filesOnly bool) string {
	var files, dirs int
	var size int64
	deadline := time.Now().Add(400 * time.Millisecond)
	partial := false
	for _, p := range paths {
		if strings.HasPrefix(p, "ssh://") {
			files++
			continue
		}
		_ = filepath.WalkDir(p, func(path string, d stdfs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if time.Now().After(deadline) {
				partial = true
				return filepath.SkipAll
			}
			if d.IsDir() {
				if filesOnly && path != p {
					return filepath.SkipDir
				}
				if !filesOnly {
					dirs++
				}
				return nil
			}
			files++
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
			}
			return nil
		})
	}
	return uiText("m_delete_dry_run", map[string]any{"Files": files, "Dirs": dirs, "Size": humanSize(size), "Partial": partial}, "")
}

func (m *model) cancelDelete() {
	if m.deletePending {
		m.resetDelete()
		m.status = uiText("m_status_delete_canceled", nil, "Delete canceled")
	}
}

func (m *model) beginMoveCopyPrompt(t ops.TaskType) {
	target := m.otherPane().Path
	m.pendingSources = m.operablePaths() // what the user sees now, not at Enter
	m.pendingQueueOnly = false
	if t == ops.TaskMove {
		m.openPrompt(prompt.KindMove, "Move Destination", target)
	} else {
		m.openPrompt(prompt.KindCopy, "Copy Destination", target)
	}
}

func (m *model) beginMoveCopyQueuePrompt(t ops.TaskType) {
	target := m.otherPane().Path
	m.pendingSources = m.operablePaths()
	m.pendingQueueOnly = true
	if t == ops.TaskMove {
		m.openPrompt(prompt.KindMove, "Move Destination (Shift queue)", target)
	} else {
		m.openPrompt(prompt.KindCopy, "Copy Destination (Shift queue)", target)
	}
}

// openExportMenu asks for an export format (RFC K6).
func (m *model) openExportMenu(global bool) {
	m.exportGlobal = global
	opts := make([]string, len(export.Formats))
	sel := 0
	for i, f := range export.Formats {
		opts[i] = uiText("m_opt_export_format", map[string]any{"Name": f.Name, "Ext": f.Ext}, f.Name)
		if f.Name == m.exportFormat {
			sel = i
		}
	}
	m.openConfirm(prompt.KindExport, uiText("m_title_export", map[string]any{"Global": global}, "Export details as"), opts, sel)
}

// exportItem writes details of the selected (or global) items in the chosen format.
func (m *model) exportItem(global bool, format string) {
	describe := func(p string) export.Item {
		it := export.Item{Name: filepath.Base(p), Path: p, Type: "remote"}
		if strings.HasPrefix(p, "ssh://") {
			return it
		}
		info, err := os.Lstat(p)
		if err != nil {
			it.Type = "missing"
			return it
		}
		it.Type = "file"
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			it.Type = "symlink"
		case info.IsDir():
			it.Type = "dir"
		}
		it.Size = info.Size()
		it.Mode = info.Mode().String()
		it.Modified = info.ModTime().Format(time.RFC3339)
		return it
	}
	var paths []string
	if global {
		paths = slices.Sorted(maps.Keys(m.globalSelection))
	} else {
		paths = m.operablePaths()
	}
	if len(paths) == 0 {
		m.status = uiText("m_status_nothing_to_export", nil, "Nothing to export")
		return
	}
	report := export.Report{GeneratedAt: time.Now(), Global: global}
	for _, p := range paths {
		report.Items = append(report.Items, describe(p))
	}
	b, err := export.Render(report, format)
	if err != nil {
		m.status = uiText("m_status_export_failed", map[string]any{"Error": err.Error()}, "Export failed: "+err.Error())
		return
	}
	file := filepath.Join(exportDir(), "export-"+time.Now().Format("20060102-150405")+export.Ext(format))
	if err := atomicfile.WriteFile(file, b, 0o644); err != nil {
		m.status = uiText("m_status_export_failed", map[string]any{"Error": err.Error()}, "Export failed: "+err.Error())
		return
	}
	m.exportFormat = format
	m.status = uiText("m_status_exported", map[string]any{"Path": file, "Count": len(report.Items)}, "Exported details to "+file)
}

// exportDir is where structured exports are written: <config dir>/exports.
func exportDir() string {
	if dir, err := config.Dir(); err == nil {
		return filepath.Join(dir, "exports")
	}
	return filepath.Join(os.TempDir(), "bc-exports")
}

// createInPane creates name (a file, or a folder when dir is true) in the active pane. On a
// remote pane it runs in the background: the returned command reports a remoteDoneMsg.
func (m *model) createInPane(name string, dir bool) (tea.Cmd, error) {
	p := m.active()
	if isArcPath(p.Path) {
		return nil, errArchiveReadOnly
	}
	if err := validateRelPath(name, !strings.HasPrefix(p.Path, "ssh://") && localNamesAreWindows()); err != nil {
		return nil, err
	}
	switch {
	case p.Path == myComputerPath || strings.HasPrefix(p.Path, "remote://"):
		return nil, errors.New(uiText("m_err_create_here", nil, "Cannot create items here"))
	case strings.HasPrefix(p.Path, "ssh://"):
		c, rp, ok := m.resolveSSHPanePath(p.Path)
		if !ok {
			return nil, fmt.Errorf("invalid ssh path: %s", p.Path)
		}
		run := m.remoteCmd(c, func(ctx context.Context, fsys remoteFS) error {
			return fsys.create(ctx, path.Join(fsys.resolve(rp), filepath.ToSlash(name)), dir)
		})
		return func() tea.Msg { return remoteDoneMsg{Op: "create", Name: name, Err: run()} }, nil
	}
	if exists(filepath.Join(p.Path, name)) {
		// An existing folder would count as created, and undo would remove it.
		return nil, fmt.Errorf("%w: %s", ops.ErrExists, name)
	}
	return nil, ops.CreateIn(p.Path, name, dir)
}

// handleRemoteDone reports a finished background rename/create.
func (m *model) handleRemoteDone(msg remoteDoneMsg) {
	switch {
	case msg.Op == "rename" && msg.Err != nil:
		m.status = uiText("st_rename_failed", map[string]any{"Value": msg.Err.Error()}, "Rename failed: "+msg.Err.Error())
	case msg.Op == "rename":
		m.status = uiText("st_renamed_to", map[string]any{"Value": msg.Name}, "Renamed to "+msg.Name)
	case msg.Err != nil:
		m.status = uiText("st_create_failed", map[string]any{"Value": msg.Err.Error()}, "Create failed: "+msg.Err.Error())
	default:
		m.status = uiText("st_created", map[string]any{"Value": msg.Name}, "Created "+msg.Name)
	}
	if msg.Err == nil {
		m.refreshAll()
	}
}

// Trash hooks, replaced in tests so they never touch the real Recycle Bin.
var (
	trashCheck   = trash.Check
	trashMoveAll = trash.MoveAll
)

// refuseProtectedMove reports (and refuses) a move of protected items or of items inside
// an archive; copying them is fine.
func (m *model) refuseProtectedMove(sources []string) bool {
	if slices.ContainsFunc(sources, isArcPath) {
		m.status = errArchiveReadOnly.Error()
		return true
	}
	items, reasons := m.protectedPaths(sources)
	if len(items) == 0 {
		return false
	}
	m.status = uiText("m_status_protected_refused", map[string]any{"Action": "move", "Reason": reasons[0]}, "Refusing to move: "+reasons[0])
	return true
}

// executeRenameTask renames one local item to the full path Target (never over another
// item; a change of case alone is allowed).
func executeRenameTask(t ops.Task, ctl ops.Control) error {
	if len(t.Sources) != 1 || !filepath.IsAbs(t.Sources[0]) || !filepath.IsAbs(t.Target) {
		return errors.New("rename needs one local item and a full new path")
	}
	if ctl.Ctx != nil && ctl.Ctx.Err() != nil {
		return ops.ErrCanceled
	}
	src := t.Sources[0]
	if _, err := os.Lstat(t.Target); err == nil && !ops.SamePath(src, t.Target) {
		return fmt.Errorf("%s already exists", filepath.Base(t.Target))
	}
	if err := os.Rename(src, t.Target); err != nil {
		return err
	}
	if ctl.Done != nil {
		ctl.Done(src)
	}
	return nil
}

// executeMkdirTask creates the local folder Target (and missing parents); one that exists
// is fine.
func executeMkdirTask(t ops.Task, ctl ops.Control) error {
	if !filepath.IsAbs(t.Target) {
		return errors.New("new folder needs a full path")
	}
	if ctl.Ctx != nil && ctl.Ctx.Err() != nil {
		return ops.ErrCanceled
	}
	return os.MkdirAll(t.Target, 0o755)
}
