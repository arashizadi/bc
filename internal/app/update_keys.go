package app

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/prompt"
)

// Key handlers split out of update(): each handles one mode (help overlay, monitor,
// preview, search, choice dialogs, text prompts, main view). Handlers that return a bool
// report whether they handled the key; update() falls through to the next one when not.

// handleHelpKey handles keys while the help overlay is open.
func (m *model) handleHelpKey(msg tea.KeyPressMsg) tea.Cmd {
	page := max(1, m.layoutHelp().rows-1)
	switch normalizeKey(msg.String()) {
	case "pgup":
		m.scrollHelp(-page)
		return nil
	case "pgdown":
		m.scrollHelp(page)
		return nil
	case "shift+up":
		m.scrollHelp(-1)
		return nil
	case "shift+down":
		m.scrollHelp(1)
		return nil
	}
	if cmd, ok := m.handlePromptKeys(msg); ok {
		return cmd
	}
	switch normalizeKey(msg.String()) {
	case "shift+left":
		textMoveCursor(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, -1, true)
		return nil
	case "shift+right":
		textMoveCursor(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, 1, true)
		return nil
	case "ctrl+left":
		textMoveWord(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, false, false)
		return nil
	case "ctrl+right":
		textMoveWord(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, true, false)
		return nil
	case "ctrl+shift+left", "shift+ctrl+left":
		textMoveWord(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, false, true)
		return nil
	case "ctrl+shift+right", "shift+ctrl+right":
		textMoveWord(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, true, true)
		return nil
	case "shift+home":
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, false, true)
		return nil
	case "shift+end":
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, true, true)
		return nil
	case "ctrl+a":
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, false, false)
		m.helpSelectContext()
		return nil
	case "ctrl+e":
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, true, false)
		m.helpSelectContext()
		return nil
	case "delete":
		textDelete(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor)
		m.helpSelectContext()
		return nil
	case "ctrl+c":
		if cpy, ok := textCopy(m.helpQuery, m.helpCursor, m.helpSelAnchor); ok {
			m.promptClipboard = cpy
			m.status = uiText("st_copied_selection", nil, "Copied selection")
			return nil
		}
	case "ctrl+x":
		if cpy, ok := textCopy(m.helpQuery, m.helpCursor, m.helpSelAnchor); ok {
			m.promptClipboard = cpy
			textDelete(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor)
			m.helpSelectContext()
			m.status = uiText("st_cut_selection", nil, "Cut selection")
			return nil
		}
	case "ctrl+v":
		if m.promptClipboard != "" {
			textInsert(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor, []rune(m.promptClipboard))
			m.helpSelectContext()
			m.status = uiText("st_pasted", nil, "Pasted")
			return nil
		}
	}
	return nil
}

// handleMonitorKey scrolls the monitor window.
func (m *model) handleMonitorKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "up":
		m.monitorScrollBy(-1)
		return nil, true
	case "down":
		m.monitorScrollBy(1)
		return nil, true
	case "pgup":
		m.monitorScrollBy(-m.monitorViewportRows())
		return nil, true
	case "pgdown":
		m.monitorScrollBy(m.monitorViewportRows())
		return nil, true
	case "home":
		m.monitorScrollToStart()
		return nil, true
	case "end":
		m.monitorScrollToEnd()
		return nil, true
	}
	return nil, false
}

// handlePreviewKey scrolls and opens the file preview.
func (m *model) handlePreviewKey(msg tea.KeyPressMsg, raw string) (tea.Cmd, bool) {
	switch raw {
	case "tab":
		if m.togglePreviewSource() {
			return nil, true
		}
	case "up":
		if m.previewScroll > 0 {
			m.previewScroll--
		}
		return nil, true
	case "down":
		m.previewScroll++
		return nil, true
	case "pgup":
		m.previewScroll = max(0, m.previewScroll-max(1, m.height/3))
		return nil, true
	case "pgdown":
		m.previewScroll += max(1, m.height/3)
		return nil, true
	case "home":
		m.previewScroll = 0
		return nil, true
	case "end":
		m.previewScroll = len(m.previewLines)
		return nil, true
	case "shift+enter", "shift+return", "ctrl+enter", "ctrl+return", "alt+enter", "alt+return", "ctrl+j":
		cmd, err := m.openInEditor(m.previewPath, false)
		if err != nil {
			m.status = uiText("st_writable_open_failed", map[string]any{"Value": err.Error()}, "Writable open failed: "+err.Error())
		} else {
			m.status = uiText("st_opened_writable", map[string]any{"Value": m.previewPath}, "Opened writable: "+m.previewPath)
			m.prompts.Close()
		}
		return cmd, true
	}
	if kindOf(msg) == kindEnter && time.Now().Before(m.shiftOnlyUntil) {
		cmd, err := m.openInEditor(m.previewPath, false)
		if err != nil {
			m.status = uiText("st_writable_open_failed", map[string]any{"Value": err.Error()}, "Writable open failed: "+err.Error())
		} else {
			m.status = uiText("st_opened_writable", map[string]any{"Value": m.previewPath}, "Opened writable: "+m.previewPath)
			m.prompts.Close()
		}
		return cmd, true
	}
	return nil, false
}

// handleSearchKey handles keys in the search & replace window.
func (m *model) handleSearchKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	editedSearch := false
	searchWasQuery := m.searchFocus == 0
	switch normalizeKey(msg.String()) {
	case "left":
		if m.searchFocus == 0 {
			textMoveCursor(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, -1, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveCursor(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, -1, false)
			return nil, true
		}
	case "right":
		if m.searchFocus == 0 {
			textMoveCursor(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, 1, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveCursor(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, 1, false)
			return nil, true
		}
	case "shift+left":
		if m.searchFocus == 0 {
			textMoveCursor(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, -1, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveCursor(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, -1, true)
			return nil, true
		}
	case "shift+right":
		if m.searchFocus == 0 {
			textMoveCursor(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, 1, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveCursor(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, 1, true)
			return nil, true
		}
	case "home": // Ctrl+A replaces all here
		if m.searchFocus == 0 {
			textMoveBoundary(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, false, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveBoundary(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, false, false)
			return nil, true
		}
	case "end": // Ctrl+E switches match case here
		if m.searchFocus == 0 {
			textMoveBoundary(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, true, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveBoundary(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, true, false)
			return nil, true
		}
	case "ctrl+left":
		if m.searchFocus == 0 {
			textMoveWord(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, false, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveWord(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, false, false)
			return nil, true
		}
	case "ctrl+right":
		if m.searchFocus == 0 {
			textMoveWord(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, true, false)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveWord(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, true, false)
			return nil, true
		}
	case "ctrl+shift+left", "shift+ctrl+left":
		if m.searchFocus == 0 {
			textMoveWord(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, false, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveWord(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, false, true)
			return nil, true
		}
	case "ctrl+shift+right", "shift+ctrl+right":
		if m.searchFocus == 0 {
			textMoveWord(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, true, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveWord(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, true, true)
			return nil, true
		}
	case "shift+home":
		if m.searchFocus == 0 {
			textMoveBoundary(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, false, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveBoundary(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, false, true)
			return nil, true
		}
	case "shift+end":
		if m.searchFocus == 0 {
			textMoveBoundary(m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, true, true)
			return nil, true
		}
		if m.searchFocus == 1 {
			textMoveBoundary(m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, true, true)
			return nil, true
		}
	case "ctrl+c":
		if m.searchFocus == 0 {
			if cpy, ok := textCopy(m.searchQuery, m.searchQueryCur, m.searchQuerySel); ok {
				m.promptClipboard = cpy
				m.status = uiText("st_copied_selection", nil, "Copied selection")
				return nil, true
			}
		} else if m.searchFocus == 1 {
			if cpy, ok := textCopy(m.searchReplace, m.searchReplaceCur, m.searchReplaceSel); ok {
				m.promptClipboard = cpy
				m.status = uiText("st_copied_selection", nil, "Copied selection")
				return nil, true
			}
		}
	case "ctrl+x":
		if m.searchFocus == 0 {
			if cpy, ok := textCopy(m.searchQuery, m.searchQueryCur, m.searchQuerySel); ok {
				m.promptClipboard = cpy
				textDelete(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel)
				editedSearch = true
				searchWasQuery = true
			}
		} else if m.searchFocus == 1 {
			if cpy, ok := textCopy(m.searchReplace, m.searchReplaceCur, m.searchReplaceSel); ok {
				m.promptClipboard = cpy
				textDelete(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel)
			}
		}
	case "ctrl+v":
		if m.promptClipboard != "" {
			if m.searchFocus == 0 {
				textInsert(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, []rune(m.promptClipboard))
				editedSearch = true
				searchWasQuery = true
			} else if m.searchFocus == 1 {
				textInsert(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, []rune(m.promptClipboard))
			}
		}
	case "delete":
		if m.searchFocus == 0 {
			textDelete(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel)
			editedSearch = true
			searchWasQuery = true
		} else if m.searchFocus == 1 {
			textDelete(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel)
		}
	}
	if editedSearch && searchWasQuery {
		return m.searchQueryChanged(), true
	}
	if msg.String() != "ctrl+a" {
		m.replacePlan = nil // any other key cancels a pending replace-all
	}
	switch msg.String() {
	case "left":
		if m.searchFocus > 0 {
			m.searchFocus--
		}
		return nil, true
	case "right":
		if m.searchFocus < 2 {
			m.searchFocus++
		}
		return nil, true
	case "up":
		m.searchMoveSelection(-1)
		return nil, true
	case "down":
		m.searchMoveSelection(1)
		return nil, true
	case "home":
		m.searchJumpToFirst()
		return nil, true
	case "end":
		m.searchJumpToLast()
		return nil, true
	case "pgup":
		m.searchMoveSelection(-max(1, m.height/4))
		return nil, true
	case "pgdown":
		m.searchMoveSelection(max(1, m.height/4))
		return nil, true
	case "ctrl+n":
		m.searchByName = !m.searchByName
		return m.rerunSearch(), true
	case "ctrl+g":
		m.searchRegex = !m.searchRegex
		return m.rerunSearch(), true
	case "ctrl+e":
		m.searchCase = !m.searchCase
		return m.rerunSearch(), true
	case "ctrl+r":
		m.searchMode = !m.searchMode
		m.status = uiText("st_replace_mode", map[string]any{"Value": boolText(m.searchMode)}, "Replace mode="+boolText(m.searchMode))
		return nil, true
	case "ctrl+a":
		m.applySearchReplaceAll()
		return nil, true
	}
	return nil, false
}

// typeAheadList reports whether the open choice dialog filters its options as the user types.
func (m *model) typeAheadList() bool {
	if !m.prompts.ConfirmMode {
		return false
	}
	switch m.prompts.Kind {
	case prompt.KindPick, prompt.KindCmdHistory:
		return true
	case prompt.KindConnections:
		return m.connectionMode == "existing"
	}
	return false
}

// pasteText puts pasted text into the text field that has the focus. It is never handled
// as keys: pasting the word "delete" or "enter" must not press that key.
func (m *model) pasteText(text string) tea.Cmd {
	if m.prompts.Kind == prompt.KindAuth && !m.prompts.ConfirmMode {
		// Secrets are kept exactly as they are, but for the line end copied along.
		m.promptInsertRunes([]rune(strings.TrimRight(text, "\r\n")))
		return nil
	}
	text = strings.TrimSpace(lineBreaks.ReplaceAllString(text, " "))
	if text == "" {
		return nil
	}
	rs := []rune(text)
	switch {
	case m.helpVisible:
		textInsert(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor, rs)
		m.helpSelectContext()
	case m.prompts.Kind == prompt.KindSearch && m.searchFocus == 0:
		m.replacePlan = nil
		textInsert(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, rs)
		return m.searchQueryChanged()
	case m.prompts.Kind == prompt.KindSearch && m.searchFocus == 1:
		m.replacePlan = nil
		textInsert(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, rs)
	case m.typeAheadList():
		switch m.prompts.Kind {
		case prompt.KindConnections:
			m.handleConnectionsTypeAhead(rs)
		case prompt.KindCmdHistory:
			m.handleCommandHistoryTypeAhead(rs)
		case prompt.KindPick:
			m.pickType(rs)
		}
	case m.textPrompt():
		m.promptInsertRunes(rs)
	}
	return nil
}

var lineBreaks = regexp.MustCompile(`[\r\n\t]+`)

// textPrompt reports whether the open prompt has a text field.
func (m *model) textPrompt() bool {
	if !m.prompts.Active() || m.prompts.ConfirmMode {
		return false
	}
	switch m.prompts.Kind {
	case prompt.KindSearch, prompt.KindFilePreview, prompt.KindMonitors, prompt.KindJobs, prompt.KindAIPlan, prompt.KindWindows, prompt.KindHelp:
		return false
	}
	return true
}

// handleConfirmKey moves through and picks options of a choice dialog.
func (m *model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch normalizeKey(msg.String()) {
	case "y":
		if m.typeAheadList() {
			return nil, false // it is typed into the filter
		}
		if i := slices.Index(m.prompts.Options, uiText("m_opt_yes", nil, "Yes")); i >= 0 {
			m.prompts.Selected = i
		} else if i := slices.Index(m.prompts.Options, "Yes"); i >= 0 {
			m.prompts.Selected = i
		}
		m.submitPrompt()
		if m.quitRequested {
			m.saveSession()
			return tea.Quit, true
		}
		return nil, true
	}
	switch msg.String() {
	case "left":
		if m.prompts.Selected > 0 {
			m.prompts.Selected--
		}
	case "right":
		if m.prompts.Selected < len(m.prompts.Options)-1 {
			m.prompts.Selected++
		}
	case "up":
		if m.prompts.Selected > 0 {
			m.prompts.Selected--
		}
	case "down":
		if m.prompts.Selected < len(m.prompts.Options)-1 {
			m.prompts.Selected++
		}
	case "home":
		if len(m.prompts.Options) > 0 {
			m.prompts.Selected = 0
		}
	case "end":
		if len(m.prompts.Options) > 0 {
			m.prompts.Selected = len(m.prompts.Options) - 1
		}
	case "pgup":
		if len(m.prompts.Options) > 0 {
			step := max(1, min(10, len(m.prompts.Options)/3))
			m.prompts.Selected -= step
			if m.prompts.Selected < 0 {
				m.prompts.Selected = 0
			}
		}
	case "pgdown":
		if len(m.prompts.Options) > 0 {
			step := max(1, min(10, len(m.prompts.Options)/3))
			m.prompts.Selected += step
			if m.prompts.Selected >= len(m.prompts.Options) {
				m.prompts.Selected = len(m.prompts.Options) - 1
			}
		}
	case "delete":
		if m.prompts.Kind == prompt.KindConnections && m.connectionMode == "existing" {
			idx := m.prompts.Selected
			if idx >= 0 && idx < len(m.connOptionIndex) && idx < len(m.connOptionKind) && idx < len(m.connOptionProf) {
				kind := m.connOptionKind[idx]
				m.connDeleteKind = kind
				m.connDeleteProf = m.connOptionProf[idx]
				if kind == "discovered" {
					name := m.connDeleteProf.Name
					if name == "" {
						name = m.connDeleteProf.User + "@" + m.connDeleteProf.Host
					}
					m.connectionMode = "delete_confirm"
					m.openConfirm(prompt.KindConnections, "Delete discovered source connection '"+name+"'?", []string{"No", "Yes"}, 0)
					return nil, true
				}
				if kind != "saved" {
					m.status = uiText("st_only_managed_discovered_connections_can", nil, "Only managed/discovered connections can be deleted here")
					return nil, true
				}
				connIdx := m.connOptionIndex[idx]
				if connIdx >= 0 && connIdx < len(m.cfg.Connections) {
					name := m.cfg.Connections[connIdx].Name
					if name == "" {
						name = m.cfg.Connections[connIdx].User + "@" + m.cfg.Connections[connIdx].Host
					}
					m.connDeleteIndex = connIdx
					m.connectionMode = "delete_confirm"
					m.openConfirm(prompt.KindConnections, "Delete connection '"+name+"'?", []string{"No", "Yes"}, 0)
					return nil, true
				}
			}
		}
	case "e":
		if m.prompts.Kind == prompt.KindConnections && m.connectionMode == "existing" {
			idx := m.prompts.Selected
			if idx >= 0 && idx < len(m.connOptionIndex) && idx < len(m.connOptionKind) {
				if m.connOptionKind[idx] != "saved" {
					m.status = uiText("m_status_edit_known_saved_only", nil, "Editing is available only for saved connections")
					return nil, true
				}
				connIdx := m.connOptionIndex[idx]
				if connIdx >= 0 && connIdx < len(m.cfg.Connections) {
					c := m.cfg.Connections[connIdx]
					m.connEditIndex = connIdx
					m.connectionMode = "edit_saved"
					initial := fmt.Sprintf("%s,%s,%s,%d", c.Name, c.User, c.Host, c.Port)
					if strings.TrimSpace(c.KeyPath) != "" {
						initial += "," + c.KeyPath
					}
					m.openPrompt(prompt.KindConnections, uiText("m_title_edit_connection_syntax", nil, "Edit Connection | Syntax: name,user,host,port[,keyPath]"), initial)
					return nil, true
				}
			}
		}
	}
	return nil, false
}

// handleTextEditKey edits the text of an input prompt.
func (m *model) handleTextEditKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch normalizeKey(msg.String()) {
	case "left":
		m.promptMoveCursor(-1)
		return nil, true
	case "right":
		m.promptMoveCursor(1)
		return nil, true
	case "shift+left":
		m.promptMoveCursorSelecting(-1)
		return nil, true
	case "shift+right":
		m.promptMoveCursorSelecting(1)
		return nil, true
	case "ctrl+left":
		m.promptMoveWordLeft()
		return nil, true
	case "ctrl+right":
		m.promptMoveWordRight()
		return nil, true
	case "ctrl+shift+left", "shift+ctrl+left":
		m.promptMoveWordLeftSelecting()
		return nil, true
	case "ctrl+shift+right", "shift+ctrl+right":
		m.promptMoveWordRightSelecting()
		return nil, true
	case "home", "ctrl+a":
		m.promptMoveHome()
		return nil, true
	case "end", "ctrl+e":
		m.promptMoveEnd()
		return nil, true
	case "shift+home":
		m.promptMoveHomeSelecting()
		return nil, true
	case "shift+end":
		m.promptMoveEndSelecting()
		return nil, true
	case "ctrl+c":
		if m.promptCopySelection() {
			m.status = uiText("st_copied_selection", nil, "Copied selection")
			return nil, true
		}
	case "ctrl+x":
		if m.promptCutSelection() {
			m.status = uiText("st_cut_selection", nil, "Cut selection")
			return nil, true
		}
	case "ctrl+v":
		if m.promptPasteClipboard() {
			m.status = uiText("st_pasted", nil, "Pasted")
			return nil, true
		}
	case "delete":
		m.promptDelete()
		return nil, true
	}
	return nil, false
}

// handlePromptKeys handles Enter, Esc and navigation in an open prompt.
func (m *model) handlePromptKeys(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch kindOf(msg) {
	case kindEsc:
		m.closeHelpOverlay()
		m.status = uiText("help_status_closed", nil, "Closed Help")
		return nil, true
	case kindLeft:
		textMoveCursor(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, -1, false)
		return nil, true
	case kindRight:
		textMoveCursor(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, 1, false)
		return nil, true
	case kindSpace:
		textInsert(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor, []rune{' '})
		m.helpSelectContext()
		return nil, true
	case kindUp:
		m.helpSelected--
		m.clampHelpSelection()
		return nil, true
	case kindDown:
		m.helpSelected++
		m.clampHelpSelection()
		return nil, true
	case kindHome:
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, false, false)
		m.helpSelectContext()
		return nil, true
	case kindEnd:
		textMoveBoundary(m.helpQuery, &m.helpCursor, &m.helpSelAnchor, true, false)
		m.helpSelectContext()
		return nil, true
	case kindPgUp:
		m.helpSelected -= 5
		m.clampHelpSelection()
		return nil, true
	case kindPgDown:
		m.helpSelected += 5
		m.clampHelpSelection()
		return nil, true
	case kindBackspace:
		textBackspace(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor)
		m.helpSelectContext()
		return nil, true
	case kindRunes:
		if len(keyRunes(msg)) > 0 {
			textInsert(&m.helpQuery, &m.helpCursor, &m.helpSelAnchor, keyRunes(msg))
			m.helpSelectContext()
		}
		return nil, true
	}
	return nil, false
}

// handleAction runs a key bound to an action in the main view.
func (m *model) handleAction(msg tea.KeyPressMsg, action KeyAction) (tea.Cmd, bool) {
	switch action {
	case ActionQuit:
		m.saveSession()
		return tea.Quit, true
	case ActionQuitPrompt:
		m.openConfirm(prompt.KindExit, "Are you sure you want to exit?", []string{"No", "Yes"}, 0)
	case ActionFastExit:
		if m.deletePending || len(m.jobs) > 0 || len(m.queue.Tasks) > 0 || len(m.shiftQueue.Tasks) > 0 {
			m.openConfirm(prompt.KindExit, "Operations are pending. Exit anyway?", []string{"No", "Yes"}, 0)
			m.status = uiText("st_pending_operations_detected_confirm_fast", nil, "Pending operations detected; confirm fast exit")
			return nil, true
		}
		m.saveSession()
		return tea.Quit, true
	case ActionUp:
		m.moveCursor(-1)
	case ActionDown:
		m.moveCursor(1)
	case ActionPaneLeft:
		m.cycleFocus(-1)
	case ActionPaneRight:
		m.cycleFocus(1)
	case ActionHome:
		m.jumpToFirst()
	case ActionEnd:
		m.jumpToLast()
	case ActionPageUp:
		m.page(-1)
	case ActionPageDown:
		m.page(1)
	case ActionEnter:
		return m.enter(false), true
	case ActionBack:
		if !m.backspaceTypedJump() {
			m.back()
		}
	case ActionHistoryBack:
		m.historyBack()
	case ActionHistoryForward:
		m.historyForward()
	case ActionRefresh:
		m.refresh()
	case ActionToggleHidden:
		m.cfg.ShowHidden = !m.cfg.ShowHidden
		m.refreshAll()
	case ActionSort:
		m.toggleSort()
	case ActionSortReverse:
		m.setSort(m.sortModes[m.sortIndex], !m.cfg.SortAsc)
	case ActionToggleLocalSelection:
		m.toggleLocalSelection()
	case ActionToggleGlobalSelection:
		m.toggleGlobalSelection()
	case ActionClearLocalSelection:
		m.clearLocalSelection()
	case ActionClearGlobalSelection:
		m.clearGlobalSelection()
	case ActionClearAllFilters:
		m.clearAllFilters()
	case ActionStageMove:
		m.beginMoveCopyPrompt("move")
	case ActionStageCopy:
		m.beginMoveCopyPrompt("copy")
	case ActionStageMoveShiftQueue:
		m.beginMoveCopyQueuePrompt("move")
	case ActionStageCopyShiftQueue:
		m.beginMoveCopyQueuePrompt("copy")
	case ActionExecuteQueue:
		if len(m.shiftQueue.Tasks) > 0 {
			m.status = uiText("st_f9_blocked_pending_shift_queue_operation", nil, "F9 blocked: pending Shift queue operations must be processed first")
			return nil, true
		}
		if len(m.queue.Tasks) == 0 {
			m.status = uiText("st_no_queued_operations_for_f9", nil, "No queued operations for F9")
		} else {
			m.openConfirm(prompt.KindPaste, "Process queued operations now?", []string{"No", "Yes"}, 0)
		}
	case ActionExecuteShiftQueue:
		m.executeShiftQueue()
	case ActionDeletePrompt:
		m.requestDelete(false)
	case ActionDeleteFilesOnly:
		m.requestDelete(true)
	case ActionCreatePrompt:
		m.createDir = false
		m.openPrompt("create", "Create (file or folder; suffix / for dir)", "")
	case ActionMkdir:
		m.createDir = true
		m.openPrompt("create", uiText("m_title_mkdir", nil, "New folder"), "")
	case ActionView:
		return m.enter(true), true
	case ActionEdit:
		return m.editCursorFile(), true
	case ActionPlugins:
		m.showPlugins()
	case ActionAIAttach:
		m.attachToAI()
	case ActionWorkspaces:
		m.openWorkspaceMenu()
	case ActionRenamePrompt:
		m.beginRename()
	case ActionSearchPrompt:
		m.openSearchPrompt()
	case ActionFilterPrompt:
		m.openPrompt("filter", "Local Filter (text or regex)", m.active().Filter)
	case ActionGlobalFilterPrompt:
		m.openPrompt("filter", "Global Pattern Filter", m.globalFilter)
	case ActionExtFilterPrompt:
		m.openPrompt("ext_filter", "Local Extension Filter", m.active().ExtFilter)
	case ActionGlobalExtFilterPrompt:
		m.openPrompt("ext_filter", "Global Extension Filter", m.globalExtFilter)
	case ActionQuickFinderPrompt:
		m.openPrompt("quick_finder", "Quick Finder", "")
	case ActionQuickCDPrompt:
		initial := m.active().Path
		sep := string(filepath.Separator)
		if !strings.HasSuffix(initial, sep) {
			initial += sep
		}
		m.openPrompt(prompt.KindQuickCD, "Change Directory", initial)
		m.status = uiText("st_open_change_directory", nil, "Open Change Directory")
	case ActionHistoryPrompt:
		m.openCommandHistory()
	case ActionHelpPrompt:
		m.openPrompt("help", "Help/Manual/About", "")
	case ActionPreferencesPrompt:
		m.openPrefsMenuAt(0)
		m.status = uiText("st_open_preferences", nil, "Open Preferences")
	case ActionTabManagerPrompt:
		m.openTabManager()
	case ActionConnectionsPrompt:
		m.openConnectionsRoot()
	case ActionMonitorsPrompt:
		if time.Now().Before(m.shiftOnlyUntil) {
			m.showMonitorBar = !m.showMonitorBar
			m.saveUserData()
			m.status = renderUI("monitor_bar_toggled", map[string]any{"On": boolText(m.showMonitorBar)})
			m.shiftOnlyUntil = time.Time{}
			if m.showMonitorBar {
				return m.startMonitorLoop(), true
			}
			return nil, true
		}
		m.openPrompt(prompt.KindMonitors, renderUI("monitor_modal_title", nil), "")
		m.monitorScroll = 0
		m.invalidateMonitorCache()
		m.status = renderUI("monitor_modal_opened", nil)
		return m.startMonitorLoop(), true
	case ActionToggleMonitorBar:
		m.showMonitorBar = !m.showMonitorBar
		m.saveUserData()
		m.status = renderUI("monitor_bar_toggled", map[string]any{"On": boolText(m.showMonitorBar)})
		if m.showMonitorBar {
			return m.startMonitorLoop(), true
		}
	case ActionNextTab:
		m.syncCurrentPathsToTab()
		m.navTabs.Next()
		m.switchToTab(m.navTabs.Active)
	case ActionPrevTab:
		m.syncCurrentPathsToTab()
		m.navTabs.Prev()
		m.switchToTab(m.navTabs.Active)
	case ActionNewTab:
		m.syncCurrentPathsToTab()
		m.navTabs.AddPaths(m.panePaths())
		m.switchToTab(m.navTabs.Active)
	case ActionCloseTab:
		m.navTabs.CloseActive()
		m.switchToTab(m.navTabs.Active)
	case ActionNextUtilityTab:
		m.cycleUtility(true)
	case ActionPrevUtilityTab:
		m.cycleUtility(false)
	case ActionToggleUtility:
		m.utilityVisible = !m.utilityVisible
	case ActionTogglePause:
		m.togglePause(false)
	case ActionTogglePauseAll:
		m.togglePause(true)
	case ActionCancelOperation:
		m.cancelJob()
	case ActionJobCenter:
		m.openJobCenter()
	case ActionOperationHistory:
		m.openHistory()
	case ActionToggleTerminal:
		return m.toggleTerminal(), true
	case ActionAIChat:
		m.openAIChat()
	case ActionWindowManager:
		m.openWindowManager()
	case ActionAddPane:
		m.addPane(m.activePane)
	case ActionRemovePane:
		m.removePane(m.activePane)
	case ActionCycleLayout:
		m.cycleLayout()
	case ActionToggleInfoPane:
		m.toggleQuickInfo()
	case ActionCopyPath:
		return m.copyPaths(false), true
	case ActionCopyName:
		return m.copyPaths(true), true
	case ActionToggleBookmark:
		m.toggleBookmark()
		return nil, true
	case ActionJump:
		m.openJumpList()
		return nil, true
	case ActionCommandPalette:
		m.openCommandPalette()
		return nil, true
	case ActionFolderSize:
		return m.calcFolderSizes(), true
	case ActionChecksum:
		return m.checksumCmd(), true
	case ActionOpenInCode:
		m.openInCode()
		return nil, true
	case ActionTerminalHere:
		m.openTerminalHere()
		return nil, true
	case ActionUndo:
		return m.undoLast(), true
	case ActionTrashBrowser:
		m.openTrashBrowser()
		return nil, true
	case ActionExtract:
		m.extractHere()
		return nil, true
	case ActionCompress:
		m.compressSelection()
		return nil, true
	case ActionBulkRename:
		m.openBulkRename()
		return nil, true
	case ActionBulkRenameEditor:
		return m.bulkRenameInEditor(), true
	case ActionCompare:
		m.compareFolders()
		return nil, true
	case ActionSync:
		m.requestSync()
		return nil, true
	case ActionPrintItem:
		m.openExportMenu(false)
	case ActionPrintGlobal:
		m.openExportMenu(true)
	case ActionToggleBlocking:
		m.blockingMode = !m.blockingMode
		m.status = uiText("st_blocking_mode", map[string]any{"Value": boolText(m.blockingMode)}, "Blocking mode="+boolText(m.blockingMode))
	case ActionCustomFunctionPrompt:
		m.openUserCommandPalette()
	case ActionDriveSwitchPrompt:
		m.openDriveSwitchMenu()
	case ActionConfirm:
		if m.deletePending {
			m.confirmDelete()
		}
	case ActionCancel:
		if m.jumpBuffer != "" {
			m.clearTypedJump() // Esc drops the typed filter immediately
		}
		m.cancelDelete()
	default:
		if kindOf(msg) == kindRunes {
			m.handleTypedJump(keyRunes(msg))
		}
	}
	return nil, false
}
