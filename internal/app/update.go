package app

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/prompt"
)

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.handleJobMsg(msg); ok {
		return m, cmd
	}
	if cmd, ok := m.handleTermMsg(msg); ok {
		return m, cmd
	}
	if cmd, ok := m.handleAIMsg(msg); ok {
		return m, cmd
	}
	// Esc (and Backspace in its confirmations) returns from a Pane Manager dialog to it.
	if km, ok := msg.(tea.KeyPressMsg); ok {
		k := kindOf(km)
		switch {
		case (m.prompts.Kind == prompt.KindPaneRemove || m.prompts.Kind == prompt.KindLayoutDelete) && (k == kindEsc || k == kindBackspace):
			m.reopenWindowManager(m.wmSection)
			return m, nil
		case m.prompts.Kind == prompt.KindLayoutName && k == kindEsc:
			m.reopenWindowManager(m.wmSection)
			return m, nil
		}
	}
	// The pane manager handles its own keys.
	if km, ok := msg.(tea.KeyPressMsg); ok && m.prompts.Kind == prompt.KindWindows && modifierBit(km.Code) == 0 {
		return m, m.handleWindowManagerKey(km)
	}
	// The AI chat panel owns Enter (send) and Esc (close/cancel); other keys edit the input.
	if km, ok := msg.(tea.KeyPressMsg); ok && m.prompts.Kind == prompt.KindAIChat {
		switch kindOf(km) {
		case kindEnter:
			return m, m.sendAI()
		case kindEsc:
			m.closeAIChat()
			return m, nil
		}
		if km.String() == "ctrl+f" {
			m.aiShareFolder = !m.aiShareFolder
			return m, nil
		}
		if km.String() == "ctrl+d" && len(m.aiAttach) > 0 {
			m.aiAttach = nil
			m.status = uiText("m_status_ai_detached", nil, "Attachments removed")
			return m, nil
		}
	}
	// While the embedded terminal is shown it owns the keyboard (except the toggle key)
	// and receives pasted text; prompts raised by background work still take precedence.
	if m.termFocus && m.term != nil && !m.prompts.Active() {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			return m, m.handleTerminalKey(msg)
		case tea.PasteMsg:
			m.term.Paste(msg.Content)
			return m, nil
		}
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.term != nil {
			m.term.Resize(m.termSize())
		}
		m.invalidateMonitorCache()
		if m.prompts.Kind == prompt.KindMonitors {
			m.rebuildMonitorCacheIfNeeded()
		}
		return m, m.rerenderPreviewForWidth()
	case tea.BackgroundColorMsg:
		m.termBg = "light"
		if msg.IsDark() {
			m.termBg = "dark"
		}
		m.applyCurrentTheme()
		return m, nil
	case richPreviewMsg:
		return m, m.applyRichPreview(msg)
	case pluginPreviewMsg:
		return m, m.applyPluginPreview(msg)
	case toolDiscoveredMsg:
		m.applyToolDiscovery(msg)
		return m, nil
	case tea.PasteMsg:
		// Pasted text only ever goes into a text input; in the file panes it is ignored so
		// clipboard contents can never be interpreted as key commands.
		if !m.prompts.Active() && !m.helpVisible {
			return m, nil
		}
		text := strings.Join(strings.Fields(msg.Content), " ")
		if text == "" {
			return m, nil
		}
		return m.update(textKey(text))
	case tea.KeyReleaseMsg:
		// A bare Shift release ends the "Shift held" window early.
		if isShiftKey(msg.Code) {
			m.shiftHintUntil = time.Now().Add(300 * time.Millisecond)
		}
		return m, m.trackModifiers(msg.Code, msg.Mod, true)
	case tea.FocusMsg:
		m.focused = true
		return m, nil
	case tea.BlurMsg:
		m.focused = false
		return m, nil
	case checksumMsg:
		m.handleChecksums(msg)
		return m, nil
	case freeSpaceMsg:
		m.applyFreeSpace(msg)
		return m, nil
	case dirSizeMsg:
		m.handleDirSize(msg)
		return m, nil
	case recoveredMsg:
		m.handleRecovered(msg)
		return m, nil
	case infoViewMsg:
		m.applyInfoView(msg)
		return m, nil
	case gitStatusMsg:
		m.applyGitStatus(msg)
		return m, nil
	case bulkEditedMsg:
		m.handleBulkEdited(msg)
		return m, nil
	case archiveListedMsg:
		m.applyArchiveListed(msg)
		return m, nil
	case localListedMsg:
		m.applyLocalListed(msg)
		return m, nil
	case remoteDoneMsg:
		m.handleRemoteDone(msg)
		return m, nil
	case remotePreviewMsg:
		return m, m.showRemotePreview(msg)
	case remoteDownloadedMsg:
		if msg.Err != nil {
			m.status = uiText("st_read_only_open_failed", map[string]any{"Value": msg.Err.Error()}, "Read-only open failed: "+msg.Err.Error())
			return m, nil
		}
		cmd, err := m.openInEditor(msg.Local, true)
		if err != nil {
			m.status = uiText("st_read_only_open_failed", map[string]any{"Value": err.Error()}, "Read-only open failed: "+err.Error())
		}
		return m, cmd
	case wtKeyHintMsg:
		if msg.bound {
			m.status = uiText("m_status_wt_f11", nil, "Windows Terminal uses F11 for fullscreen: open the Pane Manager with Ctrl+G, or run \"bc setup windows-terminal\"")
		}
		return m, nil
	case layerExpiredMsg:
		return m, nil // redraw the footer in its base layer
	case jumpExpiredMsg:
		if !m.jumpUntil.After(msg.until) {
			m.clearTypedJump()
		}
		return m, nil
	case monitorTickMsg:
		return m, m.handleMonitorTick(msg)
	case monitorSampleMsg:
		m.monitorSampling = false
		m.applyMonitorSample(msg)
		if m.prompts.Kind == prompt.KindMonitors {
			m.rebuildMonitorCacheIfNeeded()
		}
		return m, nil
	case authAskMsg:
		return m, m.handleAuthAsk(msg)
	case remoteListedMsg:
		m.applyRemoteListing(msg)
		return m, nil
	case kubeListedMsg:
		m.applyKubeListing(msg)
		return m, nil
	case kubeDescribedMsg:
		m.applyKubeDescribe(msg)
		return m, nil
	case k9sDoneMsg:
		m.handleK9sDone(msg)
		return m, nil
	case dirChangedMsg:
		return m, m.handleDirChanged(msg.Dir)
	case userCommandDoneMsg:
		m.handleUserCommandDone(msg)
		return m, nil
	case userCmdTickMsg:
		return m, m.handleUserCmdTick(msg)
	case editorDoneMsg:
		if msg.Err != nil {
			m.status = uiText("st_editor_exited_with_error", map[string]any{"Value": msg.Err.Error()}, "Editor exited with error: "+msg.Err.Error())
		} else {
			m.status = uiText("st_closed_editor", map[string]any{"Value": msg.Path}, "Closed editor: "+msg.Path)
		}
		m.refreshAll()
		return m, nil
	case searchResultsMsg:
		if msg.Seq != m.searchReqSeq {
			return m, nil
		}
		if msg.Err != nil {
			m.status = uiText("st_search_failed", map[string]any{"Value": msg.Err.Error()}, "Search failed: "+msg.Err.Error())
			return m, nil
		}
		m.searchResults = msg.Results
		m.searchPartial = msg.Partial
		m.replacePlan = nil
		m.searchSelected = 0
		m.updateSearchPreview()
		if msg.Partial {
			m.status = uiText("m_status_search_matched_partial", map[string]any{"Count": len(m.searchResults)}, "Search matched")
		} else {
			m.status = uiText("m_status_search_matched", map[string]any{"Count": len(m.searchResults)}, "Search matched")
		}
		if msg.CloudSkipped > 0 {
			m.status += uiText("m_status_search_cloud_skipped", map[string]any{"Count": msg.CloudSkipped}, " (online-only files skipped)")
		}
		return m, nil
	case previewProbeMsg:
		if msg.Seq != m.previewReqSeq || msg.Path != m.previewPath {
			return m, nil
		}
		base := make([]string, 0, len(m.previewMeta))
		for _, line := range m.previewMeta {
			if strings.HasPrefix(line, "Media metadata:") {
				continue
			}
			base = append(base, line)
		}
		if len(msg.Meta) > 0 {
			for _, l := range msg.Meta {
				base = append(base, safeLine(l))
			}
			m.previewMeta = base
		} else {
			m.previewMeta = append(base, uiText("preview_meta_probe_none", nil, "Media metadata: not applicable"))
		}
		if len(msg.Rendered) > 0 && !m.previewByPlugin {
			m.previewLines = make([]string, len(msg.Rendered))
			for i, l := range msg.Rendered {
				m.previewLines[i] = keepSGR(l)
			}
			m.previewScroll = 0
			m.previewCode, m.previewRendered = nil, nil
			if msg.Picture {
				m.previewMode = previewImage
			}
		}
		return m, nil
	case tea.KeyPressMsg:
		layerCmd := m.trackModifiers(msg.Code, msg.Mod, false)
		if bit := modifierBit(msg.Code); bit == tea.ModCtrl || bit == tea.ModAlt {
			// A bare Ctrl/Alt press only switches the footer layer.
			return m, nil
		}
		if layerCmd != nil {
			m.pendingCmds = append(m.pendingCmds, layerCmd)
		}
		rawKey := normalizeKey(msg.String())
		if isShiftOnlyInput(msg) {
			m.shiftHintUntil = time.Now().Add(2 * time.Second)
			m.shiftOnlyUntil = time.Now().Add(1200 * time.Millisecond)
		} else if strings.HasPrefix(msg.String(), "shift+") || isShiftLikeInput(msg) {
			m.shiftHintUntil = time.Now().Add(800 * time.Millisecond)
		}
		m.recordKeyEvent(msg.String())
		if m.resolveAction(msg) == ActionHelpPrompt {
			if m.helpVisible {
				m.closeHelpOverlay()
				m.status = uiText("help_status_closed", nil, "Closed Help")
			} else {
				m.openHelpOverlay()
				m.status = uiText("help_status_opened", nil, "Opened Help")
			}
			return m, nil
		}
		if m.helpVisible {
			return m, m.handleHelpKey(msg)
		}
		if a := m.resolveAction(msg); m.blockingMode && a != ActionToggleBlocking && a != ActionFastExit && a != ActionCancelOperation && a != ActionTogglePause && a != ActionTogglePauseAll {
			m.status = uiText("st_blocking_mode_enabled_toggle_screenlock", nil, "Blocking mode enabled; toggle ScreenLock to resume normal input")
			return m, nil
		}
		if m.prompts.Active() {
			action := m.resolveAction(msg)
			raw := normalizeKey(msg.String())
			if raw == "ctrl+c" && !m.prompts.ConfirmMode && m.promptCopySelection() {
				m.status = uiText("st_copied_selection", nil, "Copied selection")
				return m, nil
			}
			if raw == "ctrl+c" && !m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindSearch {
				if m.searchFocus == 0 {
					if cpy, ok := textCopy(m.searchQuery, m.searchQueryCur, m.searchQuerySel); ok {
						m.promptClipboard = cpy
						m.status = uiText("st_copied_selection", nil, "Copied selection")
						return m, nil
					}
				}
				if m.searchFocus == 1 {
					if cpy, ok := textCopy(m.searchReplace, m.searchReplaceCur, m.searchReplaceSel); ok {
						m.promptClipboard = cpy
						m.status = uiText("st_copied_selection", nil, "Copied selection")
						return m, nil
					}
				}
			}
			if action == ActionFastExit {
				if m.deletePending || len(m.jobs) > 0 || len(m.queue.Tasks) > 0 || len(m.shiftQueue.Tasks) > 0 {
					m.openConfirm(prompt.KindExit, "Operations are pending. Exit anyway?", []string{"No", "Yes"}, 0)
					m.status = uiText("st_pending_operations_detected_confirm_fast", nil, "Pending operations detected; confirm fast exit")
					return m, nil
				}
				m.saveSession()
				return m, tea.Quit
			}
			if m.prompts.Kind == prompt.KindMonitors {
				if cmd, ok := m.handleMonitorKey(msg); ok {
					return m, cmd
				}
			}
			if raw == "ctrl+x" && m.cancelShownCommand() {
				return m, nil
			}
			if m.prompts.Kind == prompt.KindFilePreview && m.previewIsText() && (kindOf(msg) == kindEnter || strings.HasSuffix(raw, "enter") || strings.HasSuffix(raw, "return")) {
				m.prompts.Close()
				return m, nil
			}
			if m.prompts.Kind == prompt.KindFilePreview {
				if cmd, ok := m.handlePreviewKey(msg, raw); ok {
					return m, cmd
				}
			}
			if m.prompts.Kind == prompt.KindJobs {
				if cmd, ok := m.handleJobCenterKey(msg); ok {
					return m, cmd
				}
			}
			if m.prompts.Kind == prompt.KindAIPlan {
				if cmd, ok := m.handlePlanKey(msg); ok {
					return m, cmd
				}
			}
			if m.prompts.Kind == prompt.KindSearch {
				if cmd, ok := m.handleSearchKey(msg); ok {
					return m, cmd
				}
			}
			if msg.String() == "backspace" && m.backFromSubmenu() {
				return m, nil
			}
			if action == ActionHistoryBack {
				m.promptUndoStep()
				return m, nil
			}
			if action == ActionHistoryForward {
				m.promptRedoStep()
				return m, nil
			}
			if m.prompts.ConfirmMode {
				if cmd, ok := m.handleConfirmKey(msg); ok {
					return m, cmd
				}
			}
			if !m.prompts.ConfirmMode && m.prompts.Kind != prompt.KindSearch && m.prompts.Kind != prompt.KindHelp {
				if cmd, ok := m.handleTextEditKey(msg); ok {
					return m, cmd
				}
			}
			switch kindOf(msg) {
			case kindEnter:
				if m.prompts.Kind == prompt.KindSearch {
					if m.searchMode {
						m.applySearchReplaceSelected()
					} else if len(m.searchResults) > 0 && m.searchSelected >= 0 && m.searchSelected < len(m.searchResults) {
						hit := m.searchResults[m.searchSelected]
						if m.searchByName {
							m.prompts.Close()
							m.revealPath(hit.Path, hit.IsDir)
							m.status = uiText("st_opened", map[string]any{"Value": hit.Path}, "Opened "+hit.Path)
							return m, nil
						}
						path := hit.Path
						cmd := m.openFiles([]string{path})
						m.status = uiText("st_opened", map[string]any{"Value": path}, "Opened "+path)
						if m.openErr != "" {
							m.status = m.openErr
						}
						return m, cmd
					}
				} else if m.prompts.Kind == prompt.KindFilePreview {
					cmd, err := m.openInEditor(m.previewPath, true)
					if err != nil {
						m.status = uiText("st_read_only_open_failed", map[string]any{"Value": err.Error()}, "Read-only open failed: "+err.Error())
					} else {
						m.status = uiText("st_opened_read_only", map[string]any{"Value": m.previewPath}, "Opened read-only: "+m.previewPath)
						m.prompts.Close()
					}
					if cmd != nil {
						return m, cmd
					}
				} else {
					m.submitPrompt()
				}
			case kindTab:
				if normalizeKey(msg.String()) == "shift+tab" {
					m.cyclePromptFocus(false)
					return m, nil
				}
				if m.prompts.Kind == prompt.KindQuickCD {
					m.autocompleteQuickCD()
					return m, nil
				}
				m.cyclePromptFocus(true)
				return m, nil
			case kindSpace:
				if m.prompts.Kind == prompt.KindSearch {
					if m.searchFocus == 0 {
						textInsert(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, []rune{' '})
						q := strings.TrimSpace(m.searchQuery)
						if q == "" {
							m.searchResults = nil
							m.searchSelected = 0
							m.searchPreview = ""
							m.status = uiText("st_type_to_search", nil, "Type to search")
							return m, nil
						}
						m.searchReqSeq++
						seq := m.searchReqSeq
						root := m.active().Path
						return m, searchAsyncCmd(seq, root, q, m.searchOptions())
					}
					if m.searchFocus == 1 {
						textInsert(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, []rune{' '})
					}
				} else if !m.prompts.ConfirmMode {
					m.promptInsertRunes([]rune{' '})
				}
			case kindEsc:
				m.cancelPrompt()
			case kindRunes:
				if m.prompts.Kind == prompt.KindSearch {
					if m.searchFocus == 0 {
						textInsert(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel, keyRunes(msg))
						q := strings.TrimSpace(m.searchQuery)
						if q == "" {
							m.searchResults = nil
							m.searchSelected = 0
							m.searchPreview = ""
							m.status = uiText("st_type_to_search", nil, "Type to search")
							return m, nil
						}
						m.searchReqSeq++
						seq := m.searchReqSeq
						root := m.active().Path
						return m, searchAsyncCmd(seq, root, q, m.searchOptions())
					}
					if m.searchFocus == 1 {
						textInsert(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel, keyRunes(msg))
					}
				} else if m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindConnections {
					m.handleConnectionsTypeAhead(keyRunes(msg))
				} else if m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindCmdHistory {
					m.handleCommandHistoryTypeAhead(keyRunes(msg))
				} else if m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindPick {
					m.pickType(keyRunes(msg))
				} else {
					m.promptInsertRunes(keyRunes(msg))
				}
			default:
				if m.prompts.Kind == prompt.KindSearch && msg.String() == "backspace" {
					if m.searchFocus == 0 {
						textBackspace(&m.searchQuery, &m.searchQueryCur, &m.searchQuerySel)
						q := strings.TrimSpace(m.searchQuery)
						if q == "" {
							m.searchResults = nil
							m.searchSelected = 0
							m.searchPreview = ""
							m.status = uiText("st_type_to_search", nil, "Type to search")
							return m, nil
						}
						m.searchReqSeq++
						seq := m.searchReqSeq
						root := m.active().Path
						return m, searchAsyncCmd(seq, root, q, m.searchOptions())
					}
					if m.searchFocus == 1 {
						textBackspace(&m.searchReplace, &m.searchReplaceCur, &m.searchReplaceSel)
					}
				} else if m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindCmdHistory && msg.String() == "backspace" {
					m.handleCommandHistoryBackspace()
				} else if m.prompts.ConfirmMode && m.prompts.Kind == prompt.KindPick && msg.String() == "backspace" {
					m.pickBackspace()
				} else if msg.String() == "backspace" && len(m.prompts.Input) > 0 {
					m.promptBackspace()
				}
			}
			if m.quitRequested {
				m.saveSession()
				return m, tea.Quit
			}
			return m, nil
		}

		if i, ok := m.userCommandForKey(rawKey); ok {
			return m, m.requestUserCommand(i)
		}
		if cmd, ok := m.handleKeySequence(msg); ok {
			return m, cmd
		}
		action := m.resolveAction(msg)
		if time.Now().Before(m.shiftOnlyUntil) && !strings.HasPrefix(rawKey, "shift+") {
			action = shiftFallbackAction(action, rawKey)
		}
		if rawKey == "shift+enter" || rawKey == "shift+return" || (kindOf(msg) == kindEnter && time.Now().Before(m.shiftOnlyUntil)) {
			return m, m.enter(true)
		}
		if cmd, ok := m.handleAction(msg, action); ok {
			return m, cmd
		}
		if m.quitRequested {
			m.saveSession()
			return m, tea.Quit
		}
	case tea.MouseMsg:
		if !m.enableMouse {
			return m, nil
		}
		if ev, ok := toMouseEvent(msg); ok {
			return m, m.handleMouse(ev)
		}
		return m, nil
	}
	return m, nil
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func isShiftLikeInput(msg tea.KeyPressMsg) bool {
	if kindOf(msg) == kindRunes && len(keyRunes(msg)) > 0 {
		r := keyRunes(msg)[0]
		if r >= 'A' && r <= 'Z' {
			return true
		}
		switch r {
		case ':', '?', '>', '<', ')', '(', '!', '@', '#', '$', '%', '^', '&', '*', '_', '+', '{', '}', '|', '"':
			return true
		}
	}
	return false
}

func isShiftOnlyInput(msg tea.KeyPressMsg) bool {
	return isShiftKey(msg.Code)
}

func shiftFallbackAction(action KeyAction, key string) KeyAction {
	switch action {
	case ActionMonitorsPrompt:
		return ActionToggleMonitorBar
	case ActionStageMove:
		return ActionStageMoveShiftQueue
	case ActionStageCopy:
		return ActionStageCopyShiftQueue
	case ActionExecuteQueue:
		return ActionExecuteShiftQueue
	case ActionDeletePrompt:
		return ActionDeleteFilesOnly
	case ActionFilterPrompt:
		return ActionGlobalFilterPrompt
	case ActionExtFilterPrompt:
		return ActionGlobalExtFilterPrompt
	case ActionToggleLocalSelection:
		return ActionToggleGlobalSelection
	case ActionClearLocalSelection:
		return ActionClearGlobalSelection
	case ActionTogglePause:
		return ActionTogglePauseAll
	case ActionPrintItem:
		return ActionPrintGlobal
	case ActionCancel:
	case ActionPaneRight:
		if key == "tab" {
			return ActionPaneLeft
		}
	}
	return action
}

func (m *model) cyclePromptFocus(next bool) {
	if !m.prompts.Active() {
		return
	}
	if m.prompts.Kind == prompt.KindSearch {
		if next {
			m.searchFocus = (m.searchFocus + 1) % 3
		} else {
			m.searchFocus = (m.searchFocus + 2) % 3
		}
		if m.searchFocus == 0 {
			m.searchReplaceSel = -1
		} else if m.searchFocus == 1 {
			m.searchQuerySel = -1
		}
		return
	}
	if m.prompts.ConfirmMode && len(m.prompts.Options) > 0 {
		if next {
			m.prompts.Selected = (m.prompts.Selected + 1) % len(m.prompts.Options)
		} else {
			m.prompts.Selected = (m.prompts.Selected - 1 + len(m.prompts.Options)) % len(m.prompts.Options)
		}
	}
}

func (m *model) handleMouse(ev mouseEvent) tea.Cmd {
	if ev.Wheel != 0 {
		m.handleWheel(ev)
		return nil
	}
	if ev.Release {
		m.endDrag(ev)
		return nil
	}
	if !ev.Press && !m.prompts.Active() && !m.helpVisible {
		// Motion with a button held: it moves a drag, and nothing else in the panes.
		if m.drag != nil {
			m.updateDrag(ev)
		}
		return nil
	}
	// Some terminals report no button on press; keep those presses usable.
	if ev.Press && ev.Button != tea.MouseLeft && ev.Button != tea.MouseNone {
		return nil
	}
	clickKey := ""
	if ev.Press {
		clickKey = m.mouseClickKey(ev.X, ev.Y)
		if cmd, ok := m.handleFooterClick(ev.X, ev.Y); ok {
			return cmd
		}
		if cmd, ok := m.handleMonitorBarClick(ev.X, ev.Y); ok {
			return cmd
		}
	}
	clickCount := 1
	if ev.Press {
		now := time.Now()
		lastKey := m.mouseClickKey(m.lastMouseX, m.lastMouseY)
		if clickKey != "" && clickKey == lastKey && now.Sub(m.lastMouseAt) <= 450*time.Millisecond {
			clickCount = m.lastMouseCount + 1
		}
		m.lastMouseAt = now
		m.lastMouseX = ev.X
		m.lastMouseY = ev.Y
		m.lastMouseCount = clickCount
	}
	if m.helpVisible {
		m.handleHelpMouse(ev.X, ev.Y, clickCount)
		return nil
	}
	if m.prompts.Active() {
		m.handlePromptMouse(ev.X, ev.Y, clickCount)
		return nil
	}
	return m.handlePaneMouse(ev, clickCount)
}

// handleWheel scrolls whatever is under the pointer: the open menu/preview, or a pane.
func (m *model) handleWheel(ev mouseEvent) {
	const step = 3
	switch {
	case m.prompts.Kind == prompt.KindMonitors:
		m.monitorScrollBy(ev.Wheel * step)
	case m.prompts.Kind == prompt.KindFilePreview:
		m.previewScroll = max(0, m.previewScroll+ev.Wheel*step)
	case m.prompts.Kind == prompt.KindJobs:
		m.jobCenterSel = min(max(0, m.jobCenterSel+ev.Wheel), max(0, len(m.jobCenterRows())-1))
	case m.prompts.Kind == prompt.KindSearch:
		m.searchMoveSelection(ev.Wheel)
	case m.prompts.ConfirmMode && len(m.prompts.Options) > 0:
		n := len(m.prompts.Options)
		m.prompts.Selected = (m.prompts.Selected + ev.Wheel + n) % n
	case m.prompts.Active() || m.helpVisible:
	default:
		if r, ok := m.paneRectAt(ev.X, ev.Y); ok {
			if m.panes[r.idx].isInfo() {
				m.infoScroll = max(0, m.infoScroll+ev.Wheel*step)
				return
			}
			m.focusPane(r.idx)
		}
		m.moveCursor(ev.Wheel * step)
	}
}

func (m *model) mouseClickKey(x, y int) string {
	if n, ok := m.footerKeyAt(x, y); ok {
		return "footer:" + strconv.Itoa(n)
	}
	if _, ok := m.headerTabAt(x, y); ok {
		return "header"
	}
	if m.showMonitorBar && y == max(0, m.height-2) {
		return "monitor"
	}
	side, idx, ok := m.paneHit(x, y)
	if !ok {
		return ""
	}
	return "pane:" + strconv.Itoa(side) + ":" + m.panes[side].Entries[idx].Path
}

// handleFooterClick presses the function-key button under the pointer (in the layer the
// footer currently shows), or switches tabs from the header.
func (m *model) handleFooterClick(x, y int) (tea.Cmd, bool) {
	if i, ok := m.headerTabAt(x, y); ok {
		m.switchToTab(i)
		return nil, true
	}
	n, ok := m.footerKeyAt(x, y)
	if !ok {
		return nil, false
	}
	return m.pressFKey(n), true
}

func (m model) footerKeyAt(x, y int) (int, bool) {
	if y != max(0, m.height-1) {
		return 0, false
	}
	return m.fkeyAt(x)
}

func (m *model) handleMonitorBarClick(x, y int) (tea.Cmd, bool) {
	if !m.showMonitorBar {
		return nil, false
	}
	barY := max(0, m.height-2)
	if y != barY {
		return nil, false
	}
	line := m.monitorBarText()
	if x < 0 || x >= len([]rune(line)) {
		return nil, false
	}
	r := []rune(line)
	if strings.Contains(string(r), "CPU:") || strings.Contains(string(r), "RAM:") {
		return m.openMonitorModal(), true
	}
	return nil, false
}

func (m *model) openMonitorModal() tea.Cmd {
	m.openPrompt(prompt.KindMonitors, renderUI("monitor_modal_title", nil), "")
	m.monitorScroll = 0
	m.invalidateMonitorCache()
	m.status = renderUI("monitor_modal_opened", nil)
	return m.startMonitorLoop()
}

func (m *model) handleHelpMouse(x, y, clickCount int) {
	modalW := max(72, min(m.width-8, 128))
	modalH := max(18, min(m.height-6, 34))
	x0 := max(0, (m.width-modalW)/2)
	y0 := max(0, (m.height-modalH)/2)
	if x < x0 || x >= x0+modalW || y < y0 || y >= y0+modalH {
		return
	}
	inputY := y0 + 2
	if y != inputY {
		return
	}
	prefix := len("Search: ")
	pos := max(0, x-(x0+3+prefix))
	m.helpCursor = min(pos, len([]rune(m.helpQuery)))
	switch clickCount {
	case 2:
		start, end := wordRangeAt(m.helpQuery, m.helpCursor)
		m.helpSelAnchor = start
		m.helpCursor = end
	case 3:
		m.helpSelAnchor = 0
		m.helpCursor = len([]rune(m.helpQuery))
	default:
		m.helpSelAnchor = -1
	}
}

func (m *model) handlePromptMouse(x, y, clickCount int) {
	if m.prompts.Kind == prompt.KindSearch {
		modalW := max(64, min(m.width-8, 118))
		modalH := max(18, min(m.height-6, 32))
		x0 := max(0, (m.width-modalW)/2)
		y0 := max(0, (m.height-modalH)/2)
		if x < x0 || x >= x0+modalW || y < y0 || y >= y0+modalH {
			return
		}
		qY := y0 + 3
		rY := y0 + 4
		if y == qY {
			m.searchFocus = 0
			m.searchReplaceSel = -1
			prefix := len("> Find: ")
			pos := max(0, x-(x0+3+prefix))
			m.searchQueryCur = min(pos, len([]rune(m.searchQuery)))
			switch clickCount {
			case 2:
				start, end := wordRangeAt(m.searchQuery, m.searchQueryCur)
				m.searchQuerySel = start
				m.searchQueryCur = end
			case 3:
				m.searchQuerySel = 0
				m.searchQueryCur = len([]rune(m.searchQuery))
			default:
				m.searchQuerySel = -1
			}
			return
		}
		if y == rY {
			m.searchFocus = 1
			m.searchQuerySel = -1
			prefix := len("  Replace: ")
			pos := max(0, x-(x0+3+prefix))
			m.searchReplaceCur = min(pos, len([]rune(m.searchReplace)))
			switch clickCount {
			case 2:
				start, end := wordRangeAt(m.searchReplace, m.searchReplaceCur)
				m.searchReplaceSel = start
				m.searchReplaceCur = end
			case 3:
				m.searchReplaceSel = 0
				m.searchReplaceCur = len([]rune(m.searchReplace))
			default:
				m.searchReplaceSel = -1
			}
			return
		}
		return
	}
	if m.prompts.Kind == prompt.KindWindows || m.prompts.Kind == prompt.KindFilePreview || m.prompts.Kind == prompt.KindHelp ||
		m.prompts.Kind == prompt.KindMonitors || m.prompts.Kind == prompt.KindAIChat || m.prompts.Kind == prompt.KindJobs ||
		m.prompts.Kind == prompt.KindAIPlan {
		return
	}
	lay := m.layoutDialog()
	ox, oy := m.dialogOrigin(lay.view)
	rx, ry := x-ox, y-oy
	if m.prompts.ConfirmMode {
		for _, h := range lay.hits {
			if ry == h.row && rx >= h.col0 && rx < h.col1 {
				m.prompts.Selected = h.idx
				if clickCount >= 2 {
					m.submitConfirmPrompt()
				}
				return
			}
		}
		return
	}
	if lay.input < 0 || ry != lay.input {
		return
	}
	pos := max(0, rx-lay.inCol)
	m.prompts.Cursor = min(pos, len([]rune(m.prompts.Input)))
	switch clickCount {
	case 2:
		start, end := wordRangeAt(m.prompts.Input, m.prompts.Cursor)
		m.promptSelAnchor = start
		m.prompts.Cursor = end
	case 3:
		m.promptSelAnchor = 0
		m.prompts.Cursor = len([]rune(m.prompts.Input))
	default:
		m.promptSelAnchor = -1
	}
}

func (m *model) handlePaneMouse(ev mouseEvent, clickCount int) tea.Cmd {
	// A click on a breadcrumb segment in the path line jumps to that folder.
	if g := m.gutterAt(ev.X, ev.Y); g != 0 && ev.Press {
		start, count := m.visibleWindow()
		if g < 0 {
			m.focusPane(start - 1)
		} else {
			m.focusPane(start + count)
		}
		return nil
	}
	if r, ok := m.paneRectAt(ev.X, ev.Y); ok && m.panes[r.idx].isInfo() {
		if ev.Press {
			m.focusPane(r.idx)
		}
		return nil
	}
	for _, r := range m.paneRects() {
		if ev.Press && ev.Y == r.y+1 && ev.X >= r.x && ev.X < r.x+r.w {
			p := &m.panes[r.idx]
			if target, ok := m.crumbAt(*p, ev.X-(r.x+2), max(1, r.w-4)); ok && target != p.Path {
				m.focusPane(r.idx)
				m.navigateTo(p, target, true)
			}
			return nil
		}
	}
	if i, mode, ok := m.columnAt(ev.X, ev.Y); ok {
		if ev.Press {
			m.focusPane(i)
			m.sortByColumn(mode)
		}
		return nil
	}
	side, idx, ok := m.paneHit(ev.X, ev.Y)
	if !ok {
		if r, ok := m.paneRectAt(ev.X, ev.Y); ok && ev.Press {
			m.focusPane(r.idx)
		}
		return nil
	}
	m.focusPane(side)
	p := m.active()
	p.Cursor = idx
	entry := p.Entries[idx]
	if ev.Ctrl {
		if !m.isOperableEntry(p, entry) {
			return nil
		}
		if _, ok := p.LocalSelection[entry.Path]; ok {
			delete(p.LocalSelection, entry.Path)
		} else {
			p.LocalSelection[entry.Path] = struct{}{}
		}
		names := make([]string, 0, len(p.LocalSelection))
		for _, e := range p.Entries {
			if _, ok := p.LocalSelection[e.Path]; ok {
				names = append(names, e.Name)
			}
		}
		m.promptClipboard = strings.Join(names, ",")
		return nil
	}
	_, inSelection := p.LocalSelection[entry.Path]
	resetTo := ""
	switch {
	case !m.isOperableEntry(p, entry):
		p.LocalSelection = map[string]struct{}{}
	case inSelection && len(p.LocalSelection) > 1 && clickCount == 1:
		// Keep the selection: this press may drag all of it. A plain click (no drag)
		// selects only this item when the button comes up.
		resetTo = entry.Path
	default:
		p.LocalSelection = map[string]struct{}{entry.Path: {}}
	}
	if clickCount >= 2 {
		m.drag = nil
		return m.enter(false)
	}
	if ev.Press && m.isOperableEntry(p, entry) {
		m.beginDrag(side, ev, resetTo)
	}
	return nil
}

func wordRangeAt(value string, cursor int) (int, int) {
	r := []rune(value)
	if len(r) == 0 {
		return 0, 0
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(r) {
		cursor = len(r)
	}
	if cursor == len(r) {
		cursor--
	}
	if cursor < 0 {
		return 0, 0
	}
	if !isWordRune(r[cursor]) && cursor > 0 && isWordRune(r[cursor-1]) {
		cursor--
	}
	start := cursor
	for start > 0 && isWordRune(r[start-1]) {
		start--
	}
	end := cursor
	for end < len(r) && isWordRune(r[end]) {
		end++
	}
	return start, end
}
