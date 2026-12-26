package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/arashizadi/bc/internal/export"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/search"
)

func (m *model) submitPrompt() {
	if m.prompts.ConfirmMode {
		m.submitConfirmPrompt()
		return
	}
	if m.prompts.Kind == prompt.KindLayoutName {
		m.submitPaneManagerPrompt(prompt.KindLayoutName, m.prompts.Input)
		return
	}
	if m.prompts.Kind == prompt.KindAuth {
		// Secrets go straight to the waiting connection; they are never trimmed or recorded.
		answer := m.prompts.Input
		m.prompts.Input = ""
		m.promptUndo, m.promptRedo = nil, nil
		m.answerAuth(answer, nil)
		return
	}
	input := strings.TrimSpace(m.prompts.Input)
	p := m.active()
	switch m.prompts.Kind {
	case prompt.KindProtected:
		m.prompts.Close()
		m.submitProtected(input)
		return
	case prompt.KindBulkRename:
		pattern := m.prompts.Input
		m.prompts.Close()
		m.submitBulkRename(pattern)
		return
	case prompt.KindSearch:
		m.status = uiText("st_search_closed", nil, "Search closed")
	case prompt.KindWorkspaceName:
		m.saveWorkspaceAs(input)
	case prompt.KindCreate:
		if input == "" {
			m.status = uiText("st_create_canceled", nil, "Create canceled")
			break
		}
		dir := m.createDir || strings.HasSuffix(input, "/") || strings.HasSuffix(input, "\\")
		m.createDir = false
		name := strings.TrimRight(input, "/\\")
		switch cmd, err := m.createInPane(name, dir); {
		case err != nil:
			m.status = uiText("st_create_failed", map[string]any{"Value": err.Error()}, "Create failed: "+err.Error())
		case cmd != nil:
			m.status = uiText("st_creating", map[string]any{"Value": name}, "Creating "+name+"...")
			m.pendingCmds = append(m.pendingCmds, cmd)
		default:
			m.status = uiText("st_created", map[string]any{"Value": name}, "Created "+name)
			m.pushUndo(undoRec{kind: undoCreate, pairs: [][2]string{{filepath.Join(p.Path, name), ""}}})
			m.refreshAll()
		}
	case prompt.KindRename:
		e := m.renaming
		if input == "" || !m.isOperableEntry(p, e) {
			m.status = uiText("st_rename_canceled", nil, "Rename canceled")
			break
		}
		switch cmd, err := m.renameEntry(e, input); {
		case err != nil:
			m.status = uiText("st_rename_failed", map[string]any{"Value": err.Error()}, "Rename failed: "+err.Error())
		case cmd != nil:
			m.status = uiText("st_renaming", map[string]any{"Value": input}, "Renaming to "+input+"...")
			m.pendingCmds = append(m.pendingCmds, cmd)
		default:
			m.status = uiText("st_renamed_to", map[string]any{"Value": input}, "Renamed to "+input)
			m.pushUndo(undoRec{kind: undoRename, pairs: [][2]string{{e.Path, filepath.Join(filepath.Dir(e.Path), input)}}})
			m.refreshAll()
		}
	case prompt.KindMove, prompt.KindCopy:
		if input == "" {
			input = m.otherPane().Path
		}
		m.pendingTarget = m.resolveOpTarget(input)
		if m.prompts.Kind == prompt.KindMove && m.refuseProtectedMove(m.pendingSources) {
			m.pendingSources = nil
			break
		}
		if len(m.pendingSources) == 0 {
			m.status = uiText("st_nothing_selected", nil, "Nothing selected")
			break
		}
		if err := m.validateOpTarget(m.pendingTarget); err != nil {
			m.status = err.Error()
			m.pendingSources = nil
			m.pendingTarget = ""
			m.pendingQueueOnly = false
			break
		}
		m.pendingOpType = ops.TaskCopy
		if m.prompts.Kind == prompt.KindMove {
			m.pendingOpType = ops.TaskMove
		}
		if m.pendingQueueOnly {
			m.shiftQueue.AddWithPolicy(m.pendingOpType, m.pendingSources, m.pendingTarget, m.queuePolicy)
			m.status = uiText("st_queued_shift_for_later_processing", nil, "Queued (Shift) for later processing")
			m.pendingSources = nil
			m.pendingTarget = ""
			m.pendingQueueOnly = false
			break
		}
		m.startJob("direct", []ops.Task{{
			ID:             newTaskID(),
			Type:           m.pendingOpType,
			Sources:        append([]string(nil), m.pendingSources...),
			Target:         m.pendingTarget,
			ConflictPolicy: m.queuePolicy,
		}})
		m.pendingSources = nil
		m.pendingTarget = ""
		m.pendingQueueOnly = false
	case prompt.KindFilter:
		if strings.Contains(strings.ToLower(m.prompts.Title), "global pattern filter") {
			m.globalFilter = input
			m.refreshAll()
			m.status = uiText("st_global_filter_updated", nil, "Global filter updated")
		} else {
			p.Filter = input
			m.loadPane(p)
			m.status = uiText("st_filter_updated", nil, "Filter updated")
		}
	case prompt.KindExtFilter:
		input = strings.TrimSpace(input)
		if strings.Contains(strings.ToLower(m.prompts.Title), "global extension filter") {
			m.globalExtFilter = input
			m.refreshAll()
			m.status = uiText("st_global_extension_filter_updated", nil, "Global extension filter updated")
		} else {
			p.ExtFilter = input
			m.loadPane(p)
			m.status = uiText("st_extension_filter_updated", nil, "Extension filter updated")
		}
	case prompt.KindQuickFinder:
		names := make([]string, len(p.Entries))
		for i, e := range p.Entries {
			names[i] = e.Name
		}
		matches := search.FuzzyFilter(names, input)
		m.quickMatches = matches
		if len(matches) > 0 {
			p.Cursor = matches[0]
			m.status = uiText("m_status_quick_finder_matched", map[string]any{"Count": len(matches)}, "Quick finder matched")
		} else {
			m.status = uiText("st_quick_finder_no_matches", nil, "Quick finder no matches")
		}
	case prompt.KindQuickCD:
		if input == "" {
			m.status = uiText("st_canceled_change_directory", nil, "Canceled Change Directory")
			break
		}
		target, err := m.resolvePathInput(input)
		if err != nil {
			m.status = uiText("st_invalid_path", map[string]any{"Value": err.Error()}, "Invalid path: "+err.Error())
			break
		}
		info, err := os.Stat(target)
		if err != nil {
			m.status = uiText("st_path_not_found", map[string]any{"Value": target}, "Path not found: "+target)
			break
		}
		if !info.IsDir() {
			m.status = uiText("st_not_a_directory", map[string]any{"Value": target}, "Not a directory: "+target)
			break
		}
		m.navigateTo(m.active(), target, true)
		m.pushCmdHistory(target)
		m.status = uiText("st_changed_directory", map[string]any{"Value": target}, "Changed directory: "+target)
	case prompt.KindHelp:
		m.status = uiText("st_help_shown", nil, "Help shown")
	case prompt.KindPrefs:
		if m.prefsMode == "keymap_capture" {
			combo := normalizeKey(input)
			if combo == "" {
				m.status = uiText("st_key_remap_canceled", nil, "Key remap canceled")
				m.openKeymapMenu(0)
				return
			}
			m.keyActionToCombo[m.keymapCapture] = combo
			m.rebuildKeyOverrideIndex()
			m.saveUserData()
			m.status = uiText("st_applied_new_keyboard_mapping_config", nil, "Applied new Keyboard Mapping config")
			m.openKeymapMenu(0)
			return
		}
		if after, ok := strings.CutPrefix(strings.ToLower(input), "policy="); ok {
			v := strings.TrimSpace(after)
			switch v {
			case "skip":
				m.queuePolicy = ops.ConflictSkip
			case "overwrite":
				m.queuePolicy = ops.ConflictOverwrite
			case "rename":
				m.queuePolicy = ops.ConflictRename
			}
			m.status = uiText("st_queue_policy_set_to", map[string]any{"Value": string(m.queuePolicy)}, "Queue policy set to "+string(m.queuePolicy))
			break
		}
		if strings.EqualFold(input, "keyboard") || strings.EqualFold(input, "keys") {
			m.openPrompt(prompt.KindHelp, uiText("m_title_keyboard_diagnostics", nil, "Keyboard diagnostics"), "")
			m.status = uiText("st_keyboard_diagnostics_opened", nil, "Keyboard diagnostics opened")
			return
		}
		applyPreference(m, input)
	case prompt.KindConnections:
		if m.submitConnectionsInput(input, p) {
			return
		}
	}
	m.prompts.Close()
}

func (m *model) submitConfirmPrompt() {
	choice := ""
	if m.prompts.Selected >= 0 && m.prompts.Selected < len(m.prompts.Options) {
		choice = m.prompts.Options[m.prompts.Selected]
	}
	if m.submitPaneManagerPrompt(m.prompts.Kind, choice) {
		return
	}
	switch m.prompts.Kind {
	case prompt.KindPick:
		m.pendingCmds = append(m.pendingCmds, m.submitPick())
		return
	case prompt.KindUndoCopy:
		m.submitUndoCopy(m.prompts.Selected)
		return
	case prompt.KindSync:
		m.submitSync(m.prompts.Selected)
		return
	case prompt.KindConflict:
		m.submitConflictPrompt()
		return
	case prompt.KindUserCommand:
		m.prompts.Close()
		if choice == uiText("m_opt_yes", nil, "Yes") {
			m.pendingCmds = append(m.pendingCmds, m.runUserCommand(m.cfg.Commands[m.pendingUserCommand]))
		} else {
			m.status = uiText("m_status_canceled", nil, "Canceled")
		}
		return
	case prompt.KindTabs:
		m.submitTabManager(m.prompts.Selected)
		return
	case prompt.KindExport:
		sel := m.prompts.Selected
		m.prompts.Close()
		if sel >= 0 && sel < len(export.Formats) {
			m.exportItem(m.exportGlobal, export.Formats[sel].Name)
		}
		return
	case prompt.KindAuth:
		if choice == uiText("m_opt_yes", nil, "Yes") {
			m.answerAuth("yes", nil)
		} else {
			m.answerAuth("", remote.ErrCanceled)
		}
		return
	case prompt.KindHistory:
		sel := m.prompts.Selected
		m.prompts.Close()
		m.retryHistoryEntry(sel)
		return
	case prompt.KindUserCommandPalette:
		sel := m.prompts.Selected
		m.prompts.Close()
		m.pendingCmds = append(m.pendingCmds, m.submitUserCommandPalette(sel))
		return
	case prompt.KindPaste:
		if len(m.pendingSources) > 0 {
			switch choice {
			case "Process now":
				m.startJob("direct", []ops.Task{{
					Type:           m.pendingOpType,
					Sources:        append([]string(nil), m.pendingSources...),
					Target:         m.pendingTarget,
					ConflictPolicy: m.queuePolicy,
				}})
			case "Queue for F9":
				m.queue.AddWithPolicy(m.pendingOpType, m.pendingSources, m.pendingTarget, m.queuePolicy)
				m.status = uiText("st_queued_for_f9", nil, "Queued for F9")
			default:
				m.status = uiText("st_canceled_2", nil, "Canceled")
			}
			m.pendingSources = nil
			m.pendingTarget = ""
		} else {
			if choice == "Yes" {
				m.executeQueue()
			} else {
				m.status = uiText("st_paste_canceled", nil, "Paste canceled")
			}
		}
	case prompt.KindDelete:
		switch choice {
		case uiText("m_opt_move_to_trash", nil, "Move to Trash"):
			if items, reasons := m.protectedPaths(m.deletePaths); len(items) > 0 {
				m.askProtectedDelete(items, reasons, "trash")
				return
			}
			m.confirmTrash()
		case uiText("m_opt_delete_permanently", nil, "Delete permanently"):
			if items, reasons := m.protectedPaths(m.deletePaths); len(items) > 0 {
				m.askProtectedDelete(items, reasons, "delete")
				return
			}
			m.confirmDelete()
		default:
			m.cancelDelete()
		}
	case prompt.KindTrashFallback:
		m.submitTrashFallback(m.prompts.Selected)
	case prompt.KindDrop:
		m.submitDrop(m.prompts.Selected)
	case prompt.KindWorkspaceDelete:
		if m.prompts.Selected == 1 {
			m.deleteWorkspace(m.pendingWorkspace)
		}
		m.pendingWorkspace = ""
	case prompt.KindExit:
		if choice == "Yes" && len(m.jobs) > 0 {
			// Cancel first so the workers remove partial files; quit once they report back.
			m.quitAfterJob = true
			m.cancelAllJobs()
		} else if choice == "Yes" {
			m.quitRequested = true
			m.status = uiText("st_exiting", nil, "Exiting...")
		} else {
			m.status = uiText("st_exit_canceled", nil, "Exit canceled")
		}
	case prompt.KindDrive:
		idx := m.prompts.Selected
		if idx >= 0 && idx < len(m.driveOptionPaths) {
			m.navigateTo(m.active(), m.driveOptionPaths[idx], true)
			m.status = uiText("st_switched_to_drive", map[string]any{"Value": m.driveOptionPaths[idx]}, "Switched to drive "+m.driveOptionPaths[idx])
		} else {
			m.status = uiText("st_drive_switch_canceled", nil, "Drive switch canceled")
		}
	case prompt.KindPrefs:
		if m.submitPrefsChoice() {
			return
		}
	case prompt.KindConnections:
		if m.submitConnectionsChoice(choice) {
			return
		}
	case prompt.KindCmdHistory:
		if m.prompts.Selected >= 0 && m.prompts.Selected < len(m.cmdHistPaths) {
			target := m.cmdHistPaths[m.prompts.Selected]
			if target != "" {
				m.navigateTo(m.active(), target, true)
				m.pushCmdHistory(target)
				m.status = uiText("st_history_directory", map[string]any{"Value": target}, "History directory: "+target)
			}
		} else {
			m.status = uiText("st_canceled_command_history", nil, "Canceled Command History")
		}
	}
	m.prompts.Close()
}
