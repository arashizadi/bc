package app

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/arash/bc/internal/export"
	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/remote"
	"github.com/arash/bc/internal/search"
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
	case prompt.KindSearch:
		m.status = uiText("st_search_closed", nil, "Search closed")
	case prompt.KindCreate:
		if input == "" {
			m.status = uiText("st_create_canceled", nil, "Create canceled")
			break
		}
		dir := strings.HasSuffix(input, "/") || strings.HasSuffix(input, "\\")
		name := strings.TrimRight(input, "/\\")
		switch cmd, err := m.createInPane(name, dir); {
		case err != nil:
			m.status = uiText("st_create_failed", map[string]any{"Value": err.Error()}, "Create failed: "+err.Error())
		case cmd != nil:
			m.status = uiText("st_creating", map[string]any{"Value": name}, "Creating "+name+"...")
			m.pendingCmds = append(m.pendingCmds, cmd)
		default:
			m.status = uiText("st_created", map[string]any{"Value": name}, "Created "+name)
			m.refreshAll()
		}
	case prompt.KindRename:
		e, ok := m.currentEntry()
		if !ok || input == "" || !m.isOperableEntry(p, e) {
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
			m.refreshAll()
		}
	case prompt.KindMove, prompt.KindCopy:
		if input == "" {
			input = m.otherPane().Path
		}
		m.pendingSources = m.operablePaths()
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
			Type:           m.pendingOpType,
			Sources:        append([]string(nil), m.pendingSources...),
			Target:         m.pendingTarget,
			ConflictPolicy: m.queuePolicy,
		}})
		m.pendingSources = nil
		m.pendingTarget = ""
		m.pendingQueueOnly = false
		break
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
			m.openPrompt(prompt.KindHelp, "Keyboard Diagnostics", "")
			m.status = uiText("st_keyboard_diagnostics_opened", nil, "Keyboard diagnostics opened")
			return
		}
		applyPreference(m, input)
	case prompt.KindConnections:
		switch m.connectionMode {
		case "edit_saved":
			if m.connEditIndex < 0 || m.connEditIndex >= len(m.cfg.Connections) {
				m.status = uiText("m_status_connection_edit_failed", nil, "Connection edit failed: invalid selection")
				m.openConnectionsRoot()
				return
			}
			parts := strings.Split(input, ",")
			if len(parts) < 4 {
				m.status = uiText("m_err_invalid_connection_syntax", nil, "Invalid connection syntax. Required: name,user,host,port[,keyPath]")
				return
			}
			name := strings.TrimSpace(parts[0])
			user := strings.TrimSpace(parts[1])
			host := strings.TrimSpace(parts[2])
			portRaw := strings.TrimSpace(parts[3])
			if name == "" || user == "" || host == "" || portRaw == "" {
				m.status = uiText("m_err_invalid_connection_fields", nil, "Invalid connection syntax. All fields are required: name,user,host,port")
				return
			}
			port, err := strconv.Atoi(portRaw)
			if err != nil || port <= 0 || port > 65535 {
				m.status = uiText("m_err_invalid_connection_port", nil, "Invalid connection port. Use a number between 1 and 65535")
				return
			}
			keyPath := ""
			if len(parts) >= 5 {
				keyPath = expandHomePath(strings.TrimSpace(parts[4]))
			}
			existing := m.cfg.Connections[m.connEditIndex]
			updated := remote.Profile{
				Name:    name,
				User:    user,
				Host:    host,
				Port:    port,
				Type:    existing.Type,
				KeyPath: keyPath,
			}
			if m.connectionProfileInUse(existing) {
				m.connEditPending = updated
				m.connectionMode = "edit_confirm_in_use"
				m.openConfirm(prompt.KindConnections, uiText("m_title_edit_connection_in_use", nil, "Connection is active, edit anyway?"), []string{"No", "Yes"}, 0)
				return
			}
			m.cfg.Connections[m.connEditIndex] = updated
			m.saveConfigKeys("connections")
			m.status = uiText("m_status_connection_edited", map[string]any{"Name": name}, "Connection updated: "+name)
			m.openConnectionsRoot()
			return
		case "add_ssh_name":
			if input == "" {
				m.status = uiText("m_err_ssh_name_required", nil, "SSH name is required")
				return
			}
			m.connDraftName = input
			m.connectionMode = "add_ssh_user"
			m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_user", nil, "Add SSH - User"), m.connDraftUser)
			return
		case "add_ssh_user":
			if input == "" {
				m.status = uiText("m_err_ssh_user_required", nil, "SSH user is required")
				return
			}
			m.connDraftUser = input
			m.connectionMode = "add_ssh_host"
			m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_host", nil, "Add SSH - Host"), m.connDraftHost)
			return
		case "add_ssh_host":
			if input == "" {
				m.status = uiText("m_err_ssh_host_required", nil, "SSH host is required")
				return
			}
			m.connDraftHost = input
			m.connectionMode = "add_ssh_port"
			m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_port", nil, "Add SSH - Port"), strconv.Itoa(max(1, m.connDraftPort)))
			return
		case "add_ssh_port":
			p, err := strconv.Atoi(strings.TrimSpace(input))
			if err != nil || p <= 0 || p > 65535 {
				m.status = uiText("m_err_invalid_ssh_port", nil, "Invalid SSH port. Use a number between 1 and 65535")
				return
			}
			m.connDraftPort = p
			m.connectionMode = "add_ssh_key"
			keyHint := uiText("m_title_add_ssh_key", nil, "Add SSH - Key Path (optional, Enter to skip)")
			if keys := knownSSHPrivateKeys(); len(keys) > 0 {
				keyHint += " | " + uiText("m_hint_known_keys", nil, "Known") + ": " + strings.Join(keys, ", ")
			}
			m.openPrompt(prompt.KindConnections, keyHint, m.connDraftKeyPath)
			return
		case "add_ssh_key":
			m.connDraftKeyPath = expandHomePath(strings.TrimSpace(input))
			m.cfg.Connections = append(m.cfg.Connections, remote.Profile{
				Name:    m.connDraftName,
				User:    m.connDraftUser,
				Host:    m.connDraftHost,
				Port:    m.connDraftPort,
				Type:    "ssh",
				KeyPath: m.connDraftKeyPath,
			})
			m.saveConfigKeys("connections")
			m.status = uiText("m_status_connection_added_typed", map[string]any{"Name": m.connDraftName, "Type": "ssh"}, "Connection added: "+m.connDraftName+" (ssh)")
			m.openConnectionsRoot()
			return
		}
		parts := strings.Split(input, ",")
		if len(parts) < 4 {
			m.status = uiText("m_err_invalid_connection_syntax", nil, "Invalid connection syntax. Required: name,user,host,port[,keyPath]")
			return
		}
		name := strings.TrimSpace(parts[0])
		user := strings.TrimSpace(parts[1])
		host := strings.TrimSpace(parts[2])
		portRaw := strings.TrimSpace(parts[3])
		if name == "" || user == "" || host == "" || portRaw == "" {
			m.status = uiText("m_err_invalid_connection_fields", nil, "Invalid connection syntax. All fields are required: name,user,host,port")
			return
		}
		port, err := strconv.Atoi(portRaw)
		if err != nil || port <= 0 || port > 65535 {
			m.status = uiText("m_err_invalid_connection_port", nil, "Invalid connection port. Use a number between 1 and 65535")
			return
		}
		keyPath := ""
		if len(parts) >= 5 {
			keyPath = expandHomePath(strings.TrimSpace(parts[4]))
		}
		m.cfg.Connections = append(m.cfg.Connections, remote.Profile{
			Name:    name,
			User:    user,
			Host:    host,
			Port:    port,
			Type:    m.addConnType,
			KeyPath: keyPath,
		})
		m.saveConfigKeys("connections")
		m.status = uiText("m_status_connection_added_typed", map[string]any{"Name": name, "Type": m.addConnType}, "Connection added: "+name+" ("+m.addConnType+")")
		m.openConnectionsRoot()
		return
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
	case prompt.KindExit:
		if choice == "Yes" && m.job != nil {
			// Cancel first so the worker removes partial files; quit once it reports back.
			m.quitAfterJob = true
			m.cancelJob()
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
		switch m.prefsMode {
		case "caret":
			sel := m.prompts.Selected
			switch choice {
			case "Block  █  (filled block)":
				m.caretStyle = "block"
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openCaretMenu(sel)
				return
			case "Bar    |  (vertical bar)":
				m.caretStyle = "bar"
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openCaretMenu(sel)
				return
			case "Underline  _  (underscore)":
				m.caretStyle = "underline"
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openCaretMenu(sel)
				return
			case "None   (no caret)":
				m.caretStyle = "none"
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openCaretMenu(sel)
				return
			default:
				m.openPrefsMenuAt(7)
				return
			}
		case "policy":
			sel := m.prompts.Selected
			policies := []ops.ConflictPolicy{ops.ConflictSkip, ops.ConflictOverwrite, ops.ConflictRename, ops.ConflictAsk, ops.ConflictNewer}
			switch {
			case sel >= 0 && sel < len(policies):
				m.queuePolicy = policies[sel]
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPolicyMenu(sel)
				return
			default:
				m.openPrefsMenuAt(6)
				return
			}
		case "preview_media":
			sel := m.prompts.Selected
			switch choice {
			case m.prefMediaMasterLabel():
				m.previewMediaOn = !m.previewMediaOn
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			case m.prefMediaImageLabel():
				m.previewImageOn = !m.previewImageOn
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			case m.prefMediaVideoLabel():
				m.previewVideoOn = !m.previewVideoOn
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			case m.prefMediaAudioLabel():
				m.previewAudioOn = !m.previewAudioOn
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			case m.prefMediaPDFLabel():
				m.previewPDFOn = !m.previewPDFOn
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			case m.prefMediaBackendLabel():
				if m.previewBackend == mediaBackendFull {
					m.previewBackend = mediaBackendBuiltin
				} else {
					m.previewBackend = mediaBackendFull
				}
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPreviewMediaMenu(sel)
				return
			default:
				m.openPrefsMenuAt(5)
				return
			}
		case "keymap":
			sel := m.prompts.Selected
			if sel < 0 {
				m.openKeymapMenu(0)
				return
			}
			if sel < len(m.keymapOptions) {
				target := m.keymapOptions[sel]
				m.keymapCapture = target
				m.prefsMode = "keymap_capture"
				m.openPrompt(prompt.KindPrefs, "Remap "+actionDisplayName(target)+" (current: "+m.keyActionToCombo[target]+")", m.keyActionToCombo[target])
				m.status = uiText("st_type_new_key_combo_and_press_enter", nil, "Type new key combo and press Enter")
				return
			}
			if sel == len(m.keymapOptions) {
				m.resetKeyBindingsToDefault()
				m.status = uiText("st_reset_keyboard_mappings_to_defaults", nil, "Reset keyboard mappings to defaults")
				m.openKeymapMenu(sel)
				return
			}
			m.openPrefsMenuAt(8)
			return
		default:
			sel := m.prompts.Selected
			switch choice {
			case m.prefToggleMouseLabel():
				m.enableMouse = !m.enableMouse
				m.saveUserData()
				m.status = uiText("m_status_mouse_toggle_restart", nil, "Mouse setting updated (restart app to fully apply terminal capture mode)")
				m.openPrefsMenuAt(sel)
				return
			case m.prefToggleShadowLabel():
				m.renderShadows = !m.renderShadows
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPrefsMenuAt(sel)
				return
			case m.prefToggleIconsLabel():
				m.renderIcons = !m.renderIcons
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPrefsMenuAt(sel)
				return
			case m.prefTogglePreviewLabel():
				m.previewOnEnter = !m.previewOnEnter
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPrefsMenuAt(sel)
				return
			case m.prefToggleRenameSelectLabel():
				m.renameSelectBase = !m.renameSelectBase
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPrefsMenuAt(sel)
				return
			case m.prefThemeLabel():
				m.cycleTheme()
				m.openPrefsMenuAt(sel)
				return
			case m.prefReducedMotionLabel():
				m.reducedMotion = !m.reducedMotion
				m.saveUserData()
				m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
				m.openPrefsMenuAt(sel)
				return
			case uiText("m_opt_media_preview_support", nil, "Media Preview Support"):
				m.openPreviewMediaMenu(0)
				return
			case uiText("m_opt_file_exist_policy", nil, "File Already Exist Policy"):
				m.openPolicyMenu(0)
				return
			case uiText("m_opt_caret", nil, "Caret"):
				m.openCaretMenu(0)
				return
			case uiText("m_opt_keyboard_mapping", nil, "Keyboard Mapping"):
				m.openKeymapMenu(0)
				return
			case uiText("m_opt_keyboard_diagnostics", nil, "Keyboard diagnostics"):
				m.openPrompt(prompt.KindHelp, "Keyboard Diagnostics", "")
				return
			default:
				m.status = uiText("st_canceled_preferences", nil, "Canceled Preferences")
			}
		}
	case prompt.KindConnections:
		switch m.connectionMode {
		case "existing":
			idx := m.prompts.Selected
			if idx < 0 || idx >= len(m.connOptionIndex) || idx >= len(m.connOptionKind) || idx >= len(m.connOptionProf) {
				break
			}
			kind := m.connOptionKind[idx]
			connIdx := m.connOptionIndex[idx]
			prof := m.connOptionProf[idx]
			if (kind == "saved" || kind == "discovered") && prof.Type == "kube" {
				m.connLastUsed[connectionKey(prof)] = time.Now()
				m.prompts.Close()
				if cmd := m.openKubeContext(prof, false); cmd != nil {
					m.pendingCmds = append(m.pendingCmds, cmd)
				}
				return
			}
			if kind == "saved" && connIdx >= 0 && connIdx < len(m.cfg.Connections) {
				c := m.cfg.Connections[connIdx]
				m.connLastUsed[connectionKey(c)] = time.Now()
				name := c.Name
				if name == "" {
					name = c.User + "@" + c.Host
				}
				if c.Type == "ssh" || c.Type == "sftp" {
					if !m.navigateToSSHProfile(c, true) {
						return
					}
					m.prompts.Close()
					m.status = uiText("m_status_opened_ssh", map[string]any{"Name": name}, "Opened SSH: "+name)
					return
				}
				m.status = uiText("st_selected_connection", map[string]any{"Value": name}, "Selected connection: "+name)
				m.openConnectionsRoot()
				return
			}
			if kind == "discovered" {
				m.importDiscoveredConnection(prof)
				m.connLastUsed[connectionKey(prof)] = time.Now()
				if prof.Type == "ssh" || prof.Type == "sftp" {
					if !m.navigateToSSHProfile(prof, true) {
						return
					}
					m.prompts.Close()
					m.status = uiText("m_status_opened_ssh", map[string]any{"Name": prof.Name}, "Opened SSH: "+prof.Name)
					return
				}
				m.openConnectionsRoot()
				return
			}
			switch kind {
			case "add_ssh":
				m.addConnType = "ssh"
				m.beginAddSSHWizard()
				return
			case "add_sftp":
				m.addConnType = "sftp"
				m.prompts.Open(prompt.KindConnections, uiText("m_title_add_sftp_syntax", nil, "Add SFTP | Syntax: name,user,host,port[,keyPath]"), "")
				return
			case "add_kube":
				m.addConnType = "kube"
				m.prompts.Open(prompt.KindConnections, "Add Kube | Syntax: name,user,host,port | Example: cluster-admin,ubuntu,10.0.0.8,22", "")
				return
			default:
				m.status = uiText("st_connections_closed", nil, "Connections closed")
			}
		case "delete_confirm":
			if choice == "Yes" {
				if m.connectionDeleteTargetInUse() {
					m.connDeleteInUse = true
					m.connectionMode = "delete_confirm_in_use"
					m.openConfirm(
						prompt.KindConnections,
						uiText("m_title_delete_connection_in_use", nil, "Connection is active in a pane. Delete anyway?"),
						[]string{"No", "Yes"},
						0,
					)
					return
				}
				m.connDeleteInUse = false
				if m.deleteConnectionSelection() {
					return
				}
			}
			m.status = uiText("st_delete_canceled", nil, "Delete canceled")
			m.openConnectionsRoot()
			return
		case "delete_confirm_in_use":
			if choice == "Yes" {
				m.relocatePanesForDeletedConnection()
				if m.deleteConnectionSelection() {
					return
				}
			}
			m.connDeleteInUse = false
			m.status = uiText("m_status_delete_connection_canceled", nil, "Delete canceled")
			m.openConnectionsRoot()
			return
		case "edit_confirm_in_use":
			if choice == "Yes" {
				if m.connEditIndex >= 0 && m.connEditIndex < len(m.cfg.Connections) {
					m.cfg.Connections[m.connEditIndex] = m.connEditPending
					m.saveConfigKeys("connections")
					name := m.connEditPending.Name
					if name == "" {
						name = m.connEditPending.User + "@" + m.connEditPending.Host
					}
					m.status = uiText("m_status_connection_edited", map[string]any{"Name": name}, "Connection updated: "+name)
					m.openConnectionsRoot()
					return
				}
				m.status = uiText("m_status_connection_edit_failed", nil, "Connection edit failed: invalid selection")
				m.openConnectionsRoot()
				return
			}
			m.status = uiText("m_status_connection_edit_canceled", nil, "Connection edit canceled")
			m.openConnectionsRoot()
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
