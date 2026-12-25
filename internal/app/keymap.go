package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

type KeyAction int

const (
	ActionNone KeyAction = iota
	ActionQuit
	ActionQuitPrompt
	ActionFastExit
	ActionUp
	ActionDown
	ActionPaneLeft
	ActionPaneRight
	ActionHome
	ActionEnd
	ActionPageUp
	ActionPageDown
	ActionEnter
	ActionBack
	ActionHistoryBack
	ActionHistoryForward
	ActionRefresh
	ActionToggleHidden
	ActionSort
	ActionSortReverse
	ActionToggleLocalSelection
	ActionToggleGlobalSelection
	ActionClearLocalSelection
	ActionClearGlobalSelection
	ActionClearAllFilters
	ActionStageMove
	ActionStageCopy
	ActionStageMoveShiftQueue
	ActionStageCopyShiftQueue
	ActionExecuteQueue
	ActionExecuteShiftQueue
	ActionDeletePrompt
	ActionDeleteFilesOnly
	ActionCreatePrompt
	ActionRenamePrompt
	ActionSearchPrompt
	ActionFilterPrompt
	ActionGlobalFilterPrompt
	ActionExtFilterPrompt
	ActionGlobalExtFilterPrompt
	ActionQuickFinderPrompt
	ActionQuickCDPrompt
	ActionHistoryPrompt
	ActionHelpPrompt
	ActionPreferencesPrompt
	ActionTabManagerPrompt
	ActionConnectionsPrompt
	ActionMonitorsPrompt
	ActionToggleMonitorBar
	ActionNextTab
	ActionPrevTab
	ActionNewTab
	ActionCloseTab
	ActionNextUtilityTab
	ActionPrevUtilityTab
	ActionToggleUtility
	ActionTogglePause
	ActionTogglePauseAll
	ActionPrintItem
	ActionPrintGlobal
	ActionToggleBlocking
	ActionCustomFunctionPrompt
	ActionConfirm
	ActionCancel
	ActionDriveSwitchPrompt
	ActionCancelOperation
	ActionJobCenter
	ActionOperationHistory
	ActionToggleTerminal
	ActionAIChat
	ActionWindowManager
	ActionAddPane
	ActionRemovePane
	ActionCycleLayout
	ActionToggleInfoPane
	ActionCopyPath
	ActionCopyName
	ActionToggleBookmark
	ActionJump
	ActionCommandPalette
	ActionFolderSize
	ActionChecksum
	ActionOpenInCode
	ActionTerminalHere
	ActionUndo
	ActionTrashBrowser
	ActionExtract
	ActionCompress
	ActionBulkRename
	ActionBulkRenameEditor
	ActionCompare
	ActionSync
	ActionView
	ActionEdit
	ActionMkdir
	ActionPlugins
	ActionAIAttach
	ActionWorkspaces
)

func mapKey(msg tea.KeyPressMsg) KeyAction {
	s := normalizeKey(msg.String())
	switch s {
	case "ctrl+c":
		return ActionFastExit
	case "f10":
		return ActionQuitPrompt
	case "up":
		return ActionUp
	case "down":
		return ActionDown
	case "home":
		return ActionHome
	case "end":
		return ActionEnd
	case "pgup":
		return ActionPageUp
	case "pgdown":
		return ActionPageDown
	case "enter":
		return ActionEnter
	case "backspace":
		return ActionBack
	case "shift+backspace":
		return ActionHistoryBack
	case "ctrl+shift+backspace":
		return ActionHistoryForward
	case "f5":
		return ActionRefresh
	case ".":
		return ActionToggleHidden
	case "shift+s":
		return ActionSort
	case "space":
		return ActionToggleLocalSelection
	case "shift+space":
		return ActionToggleGlobalSelection
	case "clear", "kp_clear", "keypad_clear", "clearline", "clearall":
		return ActionClearLocalSelection
	case "shift+clear", "shift+kp_clear", "shift+keypad_clear":
		return ActionClearGlobalSelection
	case "ctrl+shift+clear":
		return ActionClearAllFilters
	case "f7":
		return ActionStageMove
	case "f8":
		return ActionStageCopy
	case "shift+f7":
		return ActionStageMoveShiftQueue
	case "shift+f8":
		return ActionStageCopyShiftQueue
	case "f9":
		return ActionExecuteQueue
	case "shift+f9":
		return ActionExecuteShiftQueue
	case "delete":
		return ActionDeletePrompt
	case "shift+delete":
		return ActionDeleteFilesOnly
	case "insert":
		return ActionCreatePrompt
	case "ctrl+n":
		return ActionCreatePrompt
	case "f2":
		return ActionRenamePrompt
	case "f3":
		return ActionSearchPrompt
	case "/":
		return ActionFilterPrompt
	case "shift+/", "?":
		return ActionGlobalFilterPrompt
	case ",":
		return ActionExtFilterPrompt
	case "shift+,", "<":
		return ActionGlobalExtFilterPrompt
	case ":":
		return ActionQuickFinderPrompt
	case "`":
		return ActionQuickCDPrompt
	case "shift+`", "~":
		return ActionHistoryPrompt
	case "f1":
		return ActionHelpPrompt
	case "f12":
		return ActionPreferencesPrompt
	case "f11", "ctrl+g":
		// Ctrl+G is the Pane Manager key that no terminal takes (Windows Terminal uses F11
		// for fullscreen unless "bc setup windows-terminal" unbinds it).
		return ActionWindowManager
	case "f6":
		return ActionConnectionsPrompt
	case "f4":
		return ActionMonitorsPrompt
	case "shift+f4", "f16":
		return ActionToggleMonitorBar
	case "tab":
		return ActionPaneRight
	case "shift+tab":
		return ActionPaneLeft
	case "ctrl+t":
		return ActionNewTab
	case "ctrl+pgdown":
		return ActionNextTab
	case "ctrl+pgup":
		return ActionPrevTab
	case "ctrl+u":
		return ActionToggleUtility
	case "ctrl+right":
		return ActionNextUtilityTab
	case "ctrl+left":
		return ActionPrevUtilityTab
	case "ctrl+w":
		return ActionCloseTab
	case "pause", "ctrl+p":
		return ActionTogglePause
	case "shift+pause":
		return ActionTogglePauseAll
	case "ctrl+x":
		return ActionCancelOperation
	case "alt+o":
		return ActionJobCenter
	case "alt+a":
		return ActionAIAttach
	case "alt+w":
		return ActionWorkspaces
	case "ctrl+r":
		return ActionCustomFunctionPrompt
	case "ctrl+y":
		return ActionOperationHistory
	case "ctrl+o":
		return ActionToggleTerminal
	case "ctrl+k":
		return ActionAIChat
	case "printscreen":
		return ActionPrintItem
	case "shift+printscreen":
		return ActionPrintGlobal
	case "screenlock", "ctrl+b":
		return ActionToggleBlocking
	case "esc":
		return ActionCancel
	case "shift+d":
		return ActionDriveSwitchPrompt
	case "alt+c":
		return ActionCopyPath
	case "alt+shift+c", "alt+C":
		return ActionCopyName
	case "alt+b":
		return ActionToggleBookmark
	case "alt+j":
		return ActionJump
	case "ctrl+e", "alt+x":
		return ActionCommandPalette
	case "alt+shift+s":
		return ActionSortReverse
	case "alt+s":
		return ActionFolderSize
	case "alt+h":
		return ActionChecksum
	case "alt+v":
		return ActionOpenInCode
	case "alt+t":
		return ActionTerminalHere
	case "ctrl+z":
		return ActionUndo
	case "alt+r":
		return ActionTrashBrowser
	case "alt+e":
		return ActionExtract
	case "alt+z":
		return ActionCompress
	case "alt+n":
		return ActionBulkRename
	case "alt+shift+n", "alt+N":
		return ActionBulkRenameEditor
	case "alt+=":
		return ActionCompare
	case "alt+shift+=", "alt++":
		return ActionSync
	}
	if a, ok := fkeyLayerAction(s); ok {
		return a
	}
	return ActionNone
}

func normalizeKey(s string) string {
	if s == " " {
		// Bindings saved before Bubble Tea v2 spelled the space bar as a literal space.
		return "space"
	}
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.ReplaceAll(s, "s-f", "shift+f")
	s = strings.ReplaceAll(s, "c-s-", "ctrl+shift+")
	s = strings.ReplaceAll(s, "s-c-", "ctrl+shift+")
	s = strings.ReplaceAll(s, "shift+ctrl+", "ctrl+shift+")
	s = strings.ReplaceAll(s, "ctrl-shift-", "ctrl+shift+")
	s = strings.ReplaceAll(s, "shift-f", "shift+f")
	s = strings.ReplaceAll(s, "s-enter", "shift+enter")
	s = strings.ReplaceAll(s, "s-return", "shift+return")
	// Many terminals emit Shift+F1..F12 as F13..F24.
	switch s {
	case "f13":
		return "shift+f1"
	case "f14":
		return "shift+f2"
	case "f15":
		return "shift+f3"
	case "f16":
		return "shift+f4"
	case "f17":
		return "shift+f5"
	case "f18":
		return "shift+f6"
	case "f19":
		return "shift+f7"
	case "f20":
		return "shift+f8"
	case "f21":
		return "shift+f9"
	case "f22":
		return "shift+f10"
	case "f23":
		return "shift+f11"
	case "f24":
		return "shift+f12"
	}
	return s
}

// actionSpec describes a remappable action: its stable id (used in config.yaml
// "keybindings" and in saved preferences), its display label, and its default key.
type actionSpec struct {
	action KeyAction
	id     string
	label  string
	key    string
}

var actionSpecs = []actionSpec{
	{ActionFastExit, "fast_exit", "Fast Exit", "ctrl+c"},
	{ActionQuitPrompt, "quit_prompt", "Quit Prompt", "f10"},
	{ActionHelpPrompt, "help", "Help", "f1"},
	{ActionRenamePrompt, "rename", "Rename", "f2"},
	{ActionSearchPrompt, "search", "Search", "f3"},
	{ActionMonitorsPrompt, "monitors", "Monitors", "f4"},
	{ActionToggleMonitorBar, "toggle_monitor_bar", "Toggle Monitor Bar", "shift+f4"},
	{ActionRefresh, "refresh", "Refresh", "f5"},
	{ActionConnectionsPrompt, "connections", "Connections", "f6"},
	{ActionStageMove, "move", "Move", "f7"},
	{ActionStageCopy, "copy", "Copy", "f8"},
	{ActionExecuteQueue, "execute_queue", "Paste/Execute Queue", "f9"},
	{ActionTabManagerPrompt, "tab_manager", "Tab Manager", "shift+f11"},
	{ActionPreferencesPrompt, "preferences", "Preferences", "f12"},
	{ActionFilterPrompt, "local_filter", "Local Filter", "/"},
	{ActionGlobalFilterPrompt, "global_filter", "Global Filter", "?"},
	{ActionExtFilterPrompt, "local_ext_filter", "Local Extension Filter", ","},
	{ActionGlobalExtFilterPrompt, "global_ext_filter", "Global Extension Filter", "<"},
	{ActionToggleLocalSelection, "local_select_toggle", "Local Select Toggle", "space"},
	{ActionToggleGlobalSelection, "global_select_toggle", "Global Select Toggle", "shift+space"},
	{ActionClearLocalSelection, "clear_local_selection", "Clear Local Selection", "clear"},
	{ActionClearGlobalSelection, "clear_global_selection", "Clear Global Selection", "shift+clear"},
	{ActionClearAllFilters, "clear_all_filters", "Clear All Filters", "ctrl+shift+clear"},
	{ActionDriveSwitchPrompt, "drive_switch", "Drive Switch", "shift+d"},
	{ActionCopyPath, "copy_path", "Copy Path to Clipboard", "alt+c"},
	{ActionCopyName, "copy_name", "Copy Name to Clipboard", "alt+shift+c"},
	{ActionToggleBookmark, "toggle_bookmark", "Bookmark This Folder", "alt+b"},
	{ActionJump, "jump", "Jump to Folder (bookmarks, frequent)", "alt+j"},
	{ActionCommandPalette, "command_palette", "Command Palette", "ctrl+e"},
	{ActionFolderSize, "folder_size", "Calculate Folder Size", "alt+s"},
	{ActionChecksum, "checksum", "SHA-256 Checksum", "alt+h"},
	{ActionOpenInCode, "open_in_code", "Open in VS Code", "alt+v"},
	{ActionTerminalHere, "terminal_here", "Open a Terminal Here", "alt+t"},
	{ActionUndo, "undo", "Undo", "ctrl+z"},
	{ActionTrashBrowser, "trash_browser", "Recycle Bin / Trash (restore)", "alt+r"},
	{ActionExtract, "extract", "Extract Archive Here", "alt+e"},
	{ActionCompress, "compress", "Zip Selection", "alt+z"},
	{ActionBulkRename, "bulk_rename", "Bulk Rename (pattern)", "alt+n"},
	{ActionBulkRenameEditor, "bulk_rename_editor", "Bulk Rename in $EDITOR", "alt+shift+n"},
	{ActionCompare, "compare", "Compare Folders (select differences)", "alt+="},
	{ActionSync, "sync", "Sync to Other Pane (missing and newer)", "alt+shift+="},
	{ActionView, "view", "View File (preview)", ""},
	{ActionEdit, "edit", "Edit File", ""},
	{ActionMkdir, "mkdir", "New Folder", ""},
	{ActionPlugins, "plugins", "Plugins (installed)", ""},
	{ActionAIAttach, "ai_attach", "Attach to AI Chat", "alt+a"},
	{ActionWorkspaces, "workspaces", "Workspaces (save, open)", "alt+w"},
	{ActionToggleHidden, "toggle_hidden", "Toggle Hidden Files", "."},
	{ActionCreatePrompt, "create", "Create File/Folder", "insert"},
	{ActionDeletePrompt, "delete", "Delete", "delete"},
	{ActionDeleteFilesOnly, "delete_files_only", "Delete Files Only", "shift+delete"},
	{ActionQuickFinderPrompt, "quick_finder", "Quick Finder", ":"},
	{ActionQuickCDPrompt, "quick_cd", "Quick Change Directory", "`"},
	{ActionTogglePause, "pause", "Pause/Resume Operation", "pause"},
	{ActionTogglePauseAll, "pause_all", "Pause/Resume All Operations", "shift+pause"},
	{ActionCancelOperation, "cancel_operation", "Cancel Operation", "ctrl+x"},
	{ActionJobCenter, "job_center", "Operations (job center)", "alt+o"},
	{ActionToggleBlocking, "toggle_blocking", "Blocking Mode", "screenlock"},
	{ActionNewTab, "new_tab", "New Tab", "ctrl+t"},
	{ActionCloseTab, "close_tab", "Close Tab", "ctrl+w"},
	{ActionNextTab, "next_tab", "Next Tab", "ctrl+pgdown"},
	{ActionPrevTab, "prev_tab", "Previous Tab", "ctrl+pgup"},
	{ActionToggleUtility, "toggle_utility", "Toggle Utility Panel", "ctrl+u"},
	{ActionPrintItem, "export", "Export Item Details", "printscreen"},
	{ActionPrintGlobal, "export_global", "Export Global Selection", "shift+printscreen"},
	{ActionCustomFunctionPrompt, "user_commands", "User Commands Palette", "ctrl+r"},
	{ActionOperationHistory, "operation_history", "Operation History", "ctrl+y"},
	{ActionToggleTerminal, "terminal", "Terminal (shell)", "ctrl+o"},
	{ActionAIChat, "ai_chat", "AI Chat", "ctrl+k"},
	{ActionWindowManager, "window_manager", "Pane Manager", "f11"},
	{ActionAddPane, "add_pane", "Add Pane", "ctrl+f11"},
	{ActionRemovePane, "remove_pane", "Remove Pane", "ctrl+f12"},
	{ActionCycleLayout, "cycle_layout", "Cycle Layout", "ctrl+shift+f11"},
	{ActionToggleInfoPane, "toggle_info_pane", "Toggle Info Pane", "ctrl+shift+f12"},
	{ActionNextUtilityTab, "next_utility_tab", "Next Utility Tab", "ctrl+right"},
	{ActionPrevUtilityTab, "prev_utility_tab", "Previous Utility Tab", "ctrl+left"},
	{ActionSort, "sort", "Cycle Sort", "shift+s"},
	{ActionSortReverse, "sort_reverse", "Reverse Sort Order", "alt+shift+s"},
	{ActionHistoryPrompt, "dir_history", "Directory History", "~"},
}

// actionAliases accepts the friendlier ids used in RFC §10's example config.
var actionAliases = map[string]string{"quit": "quit_prompt", "exit": "fast_exit", "paste": "execute_queue"}

func specFor(a KeyAction) (actionSpec, bool) {
	for _, s := range actionSpecs {
		if s.action == a {
			return s, true
		}
	}
	return actionSpec{}, false
}

func defaultActionBindings() map[KeyAction]string {
	out := make(map[KeyAction]string, len(actionSpecs))
	for _, s := range actionSpecs {
		out[s.action] = s.key
	}
	return out
}

func remappableActions() []KeyAction {
	out := make([]KeyAction, len(actionSpecs))
	for i, s := range actionSpecs {
		out[i] = s.action
	}
	return out
}

func actionDisplayName(a KeyAction) string {
	if s, ok := specFor(a); ok {
		return s.label
	}
	return "Action"
}

func actionName(a KeyAction) string {
	s, _ := specFor(a)
	return s.id
}

func actionFromName(name string) (KeyAction, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if alias, ok := actionAliases[name]; ok {
		name = alias
	}
	for _, s := range actionSpecs {
		if s.id == name {
			return s.action, true
		}
	}
	return ActionNone, false
}
