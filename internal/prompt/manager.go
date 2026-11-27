package prompt

type Kind string

const (
	KindNone        Kind = "none"
	KindCreate      Kind = "create"
	KindRename      Kind = "rename"
	KindFilter      Kind = "filter"
	KindSearch      Kind = "search"
	KindExtFilter   Kind = "ext_filter"
	KindQuickFinder Kind = "quick_finder"
	KindQuickCD     Kind = "quick_cd"
	KindCmdHistory  Kind = "cmd_history"
	KindHelp        Kind = "help"
	KindMonitors    Kind = "monitors"
	KindPrefs       Kind = "prefs"
	KindTabs        Kind = "tabs"
	KindConnections Kind = "connections"
	KindMove        Kind = "move"
	KindCopy        Kind = "copy"
	KindPaste       Kind = "paste"
	KindDelete      Kind = "delete"
	KindExit        Kind = "exit"
	KindDrive       Kind = "drive"
	KindFilePreview Kind = "file_preview"
	KindConflict    Kind = "conflict"

	KindUserCommand        Kind = "user_command"
	KindUserCommandPalette Kind = "user_command_palette"
	KindHistory            Kind = "history"
	KindAuth               Kind = "auth"
	KindAIChat             Kind = "ai_chat"
	KindExport             Kind = "export"
	KindWindows            Kind = "windows"
	KindKube               Kind = "kube"
	KindPaneRemove         Kind = "pane_remove"
	KindLayoutName         Kind = "layout_name"
	KindLayoutDelete       Kind = "layout_delete"
	KindTrashFallback      Kind = "trash_fallback"
	KindProtected          Kind = "protected"
	KindPick               Kind = "pick"
	KindUndoCopy           Kind = "undo_copy"
	KindBulkRename         Kind = "bulk_rename"
	KindSync               Kind = "sync"
	KindJobs               Kind = "jobs"
	KindAIPlan             Kind = "ai_plan"
	KindWorkspaceName      Kind = "workspace_name"
	KindWorkspaceDelete    Kind = "workspace_delete"
	KindDrop               Kind = "drop"
)

type Manager struct {
	Kind        Kind
	Title       string
	Input       string
	Cursor      int
	Options     []string
	Selected    int
	ConfirmMode bool
}

// Open activates a text-input prompt with initial input value.
func (m *Manager) Open(kind Kind, title string, initial string) {
	m.Kind = kind
	m.Title = title
	m.Input = initial
	m.Cursor = len([]rune(initial))
	m.Options = nil
	m.Selected = 0
	m.ConfirmMode = false
}

// OpenConfirm activates an option-based confirmation prompt.
func (m *Manager) OpenConfirm(kind Kind, title string, options []string, selected int) {
	m.Kind = kind
	m.Title = title
	m.Input = ""
	m.Cursor = 0
	m.Options = append([]string(nil), options...)
	if selected < 0 || selected >= len(m.Options) {
		selected = 0
	}
	m.Selected = selected
	m.ConfirmMode = true
}

// Close resets prompt state to inactive.
func (m *Manager) Close() {
	m.Kind = KindNone
	m.Title = ""
	m.Input = ""
	m.Cursor = 0
	m.Options = nil
	m.Selected = 0
	m.ConfirmMode = false
}

// Active reports whether any prompt is currently active.
func (m Manager) Active() bool {
	return m.Kind != KindNone
}
