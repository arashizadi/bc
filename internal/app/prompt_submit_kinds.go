package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/remote"
)

// Submit handlers for the larger dialogs, split out of submitPrompt and
// submitConfirmPrompt.

// submitPrefsChoice applies a choice made in the Preferences menus. It reports true when the submit is finished (the
// caller must return).
func (m *model) submitPrefsChoice(choice string) bool {
	switch m.prefsMode {
	case "caret":
		sel := m.prompts.Selected
		switch choice {
		case "Block  █  (filled block)":
			m.caretStyle = "block"
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openCaretMenu(sel)
			return true
		case "Bar    |  (vertical bar)":
			m.caretStyle = "bar"
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openCaretMenu(sel)
			return true
		case "Underline  _  (underscore)":
			m.caretStyle = "underline"
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openCaretMenu(sel)
			return true
		case "None   (no caret)":
			m.caretStyle = "none"
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openCaretMenu(sel)
			return true
		default:
			m.openPrefsMenuAt(7)
			return true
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
			return true
		default:
			m.openPrefsMenuAt(6)
			return true
		}
	case "preview_media":
		sel := m.prompts.Selected
		switch choice {
		case m.prefMediaMasterLabel():
			m.previewMediaOn = !m.previewMediaOn
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		case m.prefMediaImageLabel():
			m.previewImageOn = !m.previewImageOn
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		case m.prefMediaVideoLabel():
			m.previewVideoOn = !m.previewVideoOn
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		case m.prefMediaAudioLabel():
			m.previewAudioOn = !m.previewAudioOn
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		case m.prefMediaPDFLabel():
			m.previewPDFOn = !m.previewPDFOn
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		case m.prefMediaBackendLabel():
			if m.previewBackend == mediaBackendFull {
				m.previewBackend = mediaBackendBuiltin
			} else {
				m.previewBackend = mediaBackendFull
			}
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPreviewMediaMenu(sel)
			return true
		default:
			m.openPrefsMenuAt(5)
			return true
		}
	case "keymap":
		sel := m.prompts.Selected
		if sel < 0 {
			m.openKeymapMenu(0)
			return true
		}
		if sel == 0 {
			m.setKeymapPreset(m.nextKeymapPreset())
			m.openKeymapMenu(0)
			return true
		}
		if sel-1 < len(m.keymapOptions) {
			target := m.keymapOptions[sel-1]
			m.keymapCapture = target
			m.prefsMode = "keymap_capture"
			m.openPrompt(prompt.KindPrefs, "Remap "+actionDisplayName(target)+" (current: "+m.keyActionToCombo[target]+")", m.keyActionToCombo[target])
			m.status = uiText("st_type_new_key_combo_and_press_enter", nil, "Type new key combo and press Enter")
			return true
		}
		if sel-1 == len(m.keymapOptions) {
			m.resetKeyBindingsToDefault()
			m.status = uiText("st_reset_keyboard_mappings_to_defaults", nil, "Reset keyboard mappings to defaults")
			m.openKeymapMenu(sel)
			return true
		}
		m.openPrefsMenuAt(8)
		return true
	default:
		sel := m.prompts.Selected
		switch choice {
		case m.prefToggleMouseLabel():
			m.enableMouse = !m.enableMouse
			m.saveUserData()
			m.status = uiText("m_status_mouse_toggle_restart", nil, "Mouse setting updated (restart app to fully apply terminal capture mode)")
			m.openPrefsMenuAt(sel)
			return true
		case m.prefToggleShadowLabel():
			m.renderShadows = !m.renderShadows
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPrefsMenuAt(sel)
			return true
		case m.prefToggleIconsLabel():
			m.renderIcons = !m.renderIcons
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPrefsMenuAt(sel)
			return true
		case m.prefTogglePreviewLabel():
			m.previewOnEnter = !m.previewOnEnter
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPrefsMenuAt(sel)
			return true
		case m.prefToggleRenameSelectLabel():
			m.renameSelectBase = !m.renameSelectBase
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPrefsMenuAt(sel)
			return true
		case m.prefThemeLabel():
			m.cycleTheme()
			m.openPrefsMenuAt(sel)
			return true
		case m.prefReducedMotionLabel():
			m.reducedMotion = !m.reducedMotion
			m.saveUserData()
			m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
			m.openPrefsMenuAt(sel)
			return true
		case uiText("m_opt_media_preview_support", nil, "Media Preview Support"):
			m.openPreviewMediaMenu(0)
			return true
		case uiText("m_opt_file_exist_policy", nil, "File Already Exist Policy"):
			m.openPolicyMenu(0)
			return true
		case uiText("m_opt_caret", nil, "Caret"):
			m.openCaretMenu(0)
			return true
		case uiText("m_opt_keyboard_mapping", nil, "Keyboard Mapping"):
			m.openKeymapMenu(0)
			return true
		case uiText("m_opt_keyboard_diagnostics", nil, "Keyboard diagnostics"):
			m.openPrompt(prompt.KindHelp, "Keyboard Diagnostics", "")
			return true
		default:
			m.status = uiText("st_canceled_preferences", nil, "Canceled Preferences")
		}
	}
	return false
}

// submitConnectionsChoice applies a choice made in the Connections dialogs. It reports true when the submit is finished (the
// caller must return).
func (m *model) submitConnectionsChoice(choice string) bool {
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
			return true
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
					return true
				}
				m.prompts.Close()
				m.status = uiText("m_status_opened_ssh", map[string]any{"Name": name}, "Opened SSH: "+name)
				return true
			}
			m.status = uiText("st_selected_connection", map[string]any{"Value": name}, "Selected connection: "+name)
			m.openConnectionsRoot()
			return true
		}
		if kind == "discovered" {
			m.importDiscoveredConnection(prof)
			m.connLastUsed[connectionKey(prof)] = time.Now()
			if prof.Type == "ssh" || prof.Type == "sftp" {
				if !m.navigateToSSHProfile(prof, true) {
					return true
				}
				m.prompts.Close()
				m.status = uiText("m_status_opened_ssh", map[string]any{"Name": prof.Name}, "Opened SSH: "+prof.Name)
				return true
			}
			m.openConnectionsRoot()
			return true
		}
		switch kind {
		case "add_ssh":
			m.addConnType = "ssh"
			m.beginAddSSHWizard()
			return true
		case "add_sftp":
			m.addConnType = "sftp"
			m.prompts.Open(prompt.KindConnections, uiText("m_title_add_sftp_syntax", nil, "Add SFTP | Syntax: name,user,host,port[,keyPath]"), "")
			return true
		case "add_kube":
			m.addConnType = "kube"
			m.prompts.Open(prompt.KindConnections, "Add Kube | Syntax: name,user,host,port | Example: cluster-admin,ubuntu,10.0.0.8,22", "")
			return true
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
				return true
			}
			m.connDeleteInUse = false
			if m.deleteConnectionSelection() {
				return true
			}
		}
		m.status = uiText("st_delete_canceled", nil, "Delete canceled")
		m.openConnectionsRoot()
		return true
	case "delete_confirm_in_use":
		if choice == "Yes" {
			m.relocatePanesForDeletedConnection()
			if m.deleteConnectionSelection() {
				return true
			}
		}
		m.connDeleteInUse = false
		m.status = uiText("m_status_delete_connection_canceled", nil, "Delete canceled")
		m.openConnectionsRoot()
		return true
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
				return true
			}
			m.status = uiText("m_status_connection_edit_failed", nil, "Connection edit failed: invalid selection")
			m.openConnectionsRoot()
			return true
		}
		m.status = uiText("m_status_connection_edit_canceled", nil, "Connection edit canceled")
		m.openConnectionsRoot()
		return true
	}
	return false
}

// submitConnectionsInput handles text typed into the Connections wizard. It reports true when the submit is finished (the
// caller must return).
func (m *model) submitConnectionsInput(input string, p *pane) bool {
	switch m.connectionMode {
	case "edit_saved":
		if m.connEditIndex < 0 || m.connEditIndex >= len(m.cfg.Connections) {
			m.status = uiText("m_status_connection_edit_failed", nil, "Connection edit failed: invalid selection")
			m.openConnectionsRoot()
			return true
		}
		parts := strings.Split(input, ",")
		if len(parts) < 4 {
			m.status = uiText("m_err_invalid_connection_syntax", nil, "Invalid connection syntax. Required: name,user,host,port[,keyPath]")
			return true
		}
		name := strings.TrimSpace(parts[0])
		user := strings.TrimSpace(parts[1])
		host := strings.TrimSpace(parts[2])
		portRaw := strings.TrimSpace(parts[3])
		if name == "" || user == "" || host == "" || portRaw == "" {
			m.status = uiText("m_err_invalid_connection_fields", nil, "Invalid connection syntax. All fields are required: name,user,host,port")
			return true
		}
		port, err := strconv.Atoi(portRaw)
		if err != nil || port <= 0 || port > 65535 {
			m.status = uiText("m_err_invalid_connection_port", nil, "Invalid connection port. Use a number between 1 and 65535")
			return true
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
			return true
		}
		m.cfg.Connections[m.connEditIndex] = updated
		m.saveConfigKeys("connections")
		m.status = uiText("m_status_connection_edited", map[string]any{"Name": name}, "Connection updated: "+name)
		m.openConnectionsRoot()
		return true
	case "add_ssh_name":
		if input == "" {
			m.status = uiText("m_err_ssh_name_required", nil, "SSH name is required")
			return true
		}
		m.connDraftName = input
		m.connectionMode = "add_ssh_user"
		m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_user", nil, "Add SSH - User"), m.connDraftUser)
		return true
	case "add_ssh_user":
		if input == "" {
			m.status = uiText("m_err_ssh_user_required", nil, "SSH user is required")
			return true
		}
		m.connDraftUser = input
		m.connectionMode = "add_ssh_host"
		m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_host", nil, "Add SSH - Host"), m.connDraftHost)
		return true
	case "add_ssh_host":
		if input == "" {
			m.status = uiText("m_err_ssh_host_required", nil, "SSH host is required")
			return true
		}
		m.connDraftHost = input
		m.connectionMode = "add_ssh_port"
		m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_port", nil, "Add SSH - Port"), strconv.Itoa(max(1, m.connDraftPort)))
		return true
	case "add_ssh_port":
		p, err := strconv.Atoi(strings.TrimSpace(input))
		if err != nil || p <= 0 || p > 65535 {
			m.status = uiText("m_err_invalid_ssh_port", nil, "Invalid SSH port. Use a number between 1 and 65535")
			return true
		}
		m.connDraftPort = p
		m.connectionMode = "add_ssh_key"
		keyHint := uiText("m_title_add_ssh_key", nil, "Add SSH - Key Path (optional, Enter to skip)")
		if keys := knownSSHPrivateKeys(); len(keys) > 0 {
			keyHint += " | " + uiText("m_hint_known_keys", nil, "Known") + ": " + strings.Join(keys, ", ")
		}
		m.openPrompt(prompt.KindConnections, keyHint, m.connDraftKeyPath)
		return true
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
		return true
	}
	parts := strings.Split(input, ",")
	if len(parts) < 4 {
		m.status = uiText("m_err_invalid_connection_syntax", nil, "Invalid connection syntax. Required: name,user,host,port[,keyPath]")
		return true
	}
	name := strings.TrimSpace(parts[0])
	user := strings.TrimSpace(parts[1])
	host := strings.TrimSpace(parts[2])
	portRaw := strings.TrimSpace(parts[3])
	if name == "" || user == "" || host == "" || portRaw == "" {
		m.status = uiText("m_err_invalid_connection_fields", nil, "Invalid connection syntax. All fields are required: name,user,host,port")
		return true
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port <= 0 || port > 65535 {
		m.status = uiText("m_err_invalid_connection_port", nil, "Invalid connection port. Use a number between 1 and 65535")
		return true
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
	return true
}
