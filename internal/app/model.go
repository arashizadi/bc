package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"github.com/arashizadi/bc/internal/aichat"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/plugin"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/session"
	"github.com/arashizadi/bc/internal/tabs"
	"github.com/arashizadi/bc/internal/termpane"
	"github.com/arashizadi/bc/internal/trash"
	"github.com/arashizadi/bc/internal/userdata"
)

const myComputerPath = "__bc_my_computer__"

// legacyMyComputerPath is the pseudo path persisted in sessions before the bm -> bc rename.
const legacyMyComputerPath = "__bm_my_computer__"

const mediaBackendFull = "ffprobe+ffmpeg+builtin-fallback"

const mediaBackendBuiltin = "builtin-fallback"

type pane struct {
	Path           string
	Entries        []fs.Entry
	Cursor         int
	Error          string
	LocalSelection map[string]struct{}
	Filter         string
	ExtFilter      string
	HistoryBack    []string
	HistoryForward []string
	Loading        bool   // a (remote or slow local) listing is in flight
	Mode           string // paneModeNav (default) or paneModeInfo
	Top            int    // first visible row (see scrollStart)
	SelectPath     string // entry to put the cursor on when a pending listing arrives
}

// Pane modes: a navigator lists a folder; an info pane peeks at the item under the cursor
// of the most recently focused navigator.
const (
	paneModeNav  = ""
	paneModeInfo = "info"
)

func (p *pane) isInfo() bool { return p.Mode == paneModeInfo }

type model struct {
	cfg             config.Config
	panes           []pane
	activePane      int
	prevPane        int                  // previously focused navigator: the copy/move target
	paneStart       int                  // first visible pane in the accordion layout
	panesPerScreen  int                  // accordion: minimum panes shown side by side
	freeSpaces      map[string]freeSpace // by volume (see freespace.go)
	freePending     map[string]bool
	infoCache       infoView
	infoRenders     map[infoRenderKey][]string // recent reader output for the info pane
	infoScroll      int
	kubeItems       map[string]kubeItem // details of listed kube objects, by pane path
	wmSel           int                 // pane selected in the pane manager
	wmSection       int                 // focused pane manager section (wmSec*)
	wmTplSel        int                 // grid template selected in the pane manager
	wmCol           int                 // grid column selected in the editor
	wmPending       int                 // pane or template awaiting a confirmation
	grid            config.GridLayout   // the grid used by the grid layout
	rc              *renderCache        // shared render caches (see fastui.go)
	listMemo        map[string]listing  // directory reads shared within one refreshAll
	pendingLocal    map[string]bool     // slow local listings still in flight
	reuseFrame      bool                // the last message changed nothing visible
	width           int
	height          int
	sortModes       []fs.SortMode
	sortIndex       int
	status          string
	globalSelection map[string]struct{}
	queue           ops.Queue
	shiftQueue      ops.Queue
	opHistory       []string
	deletePending   bool
	deleteFilesOnly bool
	deletePaths     []string
	exportGlobal    bool
	exportFormat    string
	deleteToTrash   bool
	deleteCanTrash  bool
	// deleteForce lists items the user chose to delete permanently because they cannot
	// go to the trash; deleteSkip lists those left in place instead.
	deleteForce   map[string]bool
	deleteSkip    map[string]bool
	trashProblems []trash.Problem
	// deleteKeptNext counts items the next delete job leaves in place (for its status).
	deleteKeptNext int
	// Typed confirmation for protected items: the word to type, what runs after it, and
	// whether it was given for the pending delete.
	protectedWord     string
	protectedNext     string
	deleteProtectedOK bool
	prompts           prompt.Manager
	navTabs           tabs.Manager
	utilityVisible    bool
	utilityTabs       []string
	utilityIndex      int
	quickMatches      []int
	queuePolicy       ops.ConflictPolicy
	opsPaused         bool
	jobs              []*opJob // running operations
	jobSeq            int
	jobBacklog        []pendingJob
	backlogHeld       bool       // a failure holds the queued operations until resumed
	pendingAsks       []opAskMsg // conflict questions waiting for the one on screen
	askingJob         int        // the job whose conflict question is on screen
	jobCenterSel      int        // selected row in the job center
	reopenJobCenter   bool       // a conflict question interrupted the job center
	pendingCmds       []tea.Cmd
	lastJobErr        string
	allOpsPaused      bool
	blockingMode      bool
	jumpBuffer        string
	jumpUntil         time.Time
	observedKeys      map[string]int
	lastKeys          []string
	pendingOpType     ops.TaskType
	pendingSources    []string
	renaming          fs.Entry // the item the rename prompt was opened for
	pendingTarget     string
	pendingQueueOnly  bool
	quitRequested     bool
	quitAfterJob      bool
	reducedMotion     bool
	openErr           string
	watcher           *fs.Watcher
	ai                aichat.Provider
	aiEvents          chan tea.Msg
	aiLog             []aiLine
	aiBack            int // lines the conversation is scrolled back from its end
	aiBusy            bool
	// aiShareFolder: send the active folder path with AI messages (shown in the chat header).
	aiShareFolder      bool
	aiCancel           context.CancelFunc
	aiAttach           []aiAttachment // items sent with the next AI message
	aiBase             string         // folder plan paths are relative to (the active one when asked)
	aiPlan             *aichat.Plan   // plan under review
	aiPlanItems        []planItem
	aiPlanSel          int
	aiPlanRun          planRun      // an applied plan whose job has not finished
	workspace          string       // the workspace last opened or saved (shown in the header)
	pendingWorkspace   string       // the workspace a delete confirmation is about
	drag               *dragState   // a mouse drag in progress
	pendingDrop        *pendingDrop // a drop waiting for Copy or Move
	term               *termpane.Terminal
	termFocus          bool
	monitorGPU         []monitor.GPUStat
	remotePool         *remote.Pool
	authEvents         chan tea.Msg
	authQueue          []authAskMsg
	authShown          bool // the first question of authQueue is on screen
	promptSecret       bool
	layout             string
	journal            *journal.Journal
	historyEntries     []journal.Entry
	watchedPaths       string
	pendingUserCommand int
	cmdRuns            []*userCmdRun             // recent background user commands
	bookmarks          []string                  // pinned folders (Alt+B)
	visits             map[string]userdata.Visit // folder visits for the jump list (Alt+J)
	pick               *pickList                 // the open type-to-filter list
	reportedCwd        string                    // last folder reported to the terminal (OSC 7)
	dirSizes           map[string]dirSize        // folder sizes computed on demand (Alt+S)
	focused            bool                      // the terminal has focus (focus reports; assumed until told otherwise)
	undo               []undoRec                 // reversible changes of this session (Ctrl+Z)
	undoSeq            int
	pendingUndo        *undoRec           // a copy undo waiting for confirmation
	trashItems         []trash.Item       // the trash browser's items
	bulkItems          []string           // items of the open bulk rename
	bulkLast           string             // the pattern the preview was built for
	syncPlan           *ops.Task          // the sync waiting for confirmation
	gitRepos           map[string]gitRepo // git status per work tree root
	gitPending         map[string]bool    // status runs in flight
	gitStale           bool               // panes changed: refresh git status
	gitDue             bool               // a gitDueMsg is on its way
	cmdSeq             int
	paletteRuns        []int          // run IDs at the top of the Ctrl+R palette
	savedUser          userdata.State // user data as last read or written
	savedConns         []remote.Profile
	savedLayouts       []config.GridLayout
	configErr          error  // why the last change to config.yaml was not saved
	themeOverride      string // preset chosen in Preferences; "" follows config
	renderShadows      bool
	renderIcons        bool
	previewOnEnter     bool
	previewMediaOn     bool
	previewImageOn     bool
	previewVideoOn     bool
	previewAudioOn     bool
	previewPDFOn       bool
	previewBackend     string
	renameSelectBase   bool
	enableMouse        bool
	connectionMode     string
	prefsMode          string
	addConnType        string
	connOptionIndex    []int
	connOptionKind     []string
	connOptionProf     []remote.Profile
	driveOptionPaths   []string
	connDeleteIndex    int
	connDeleteKind     string
	connDeleteProf     remote.Profile
	connDeleteInUse    bool
	connEditIndex      int
	connEditPending    remote.Profile
	connDraftName      string
	connDraftUser      string
	connDraftHost      string
	connDraftPort      int
	connDraftKeyPath   string
	connJumpBuffer     string
	connJumpUntil      time.Time
	connLastUsed       map[string]time.Time
	shiftHintUntil     time.Time
	heldMods           tea.KeyMod // Ctrl/Shift currently held (selects the F-key layer)
	modKeysSeen        bool       // the terminal reports bare modifier keys
	layerUntil         time.Time  // transient layer hint for terminals that do not
	shiftOnlyUntil     time.Time
	promptUndo         []string
	promptRedo         []string
	promptSelAnchor    int
	promptClipboard    string
	caretStyle         string
	cmdHistory         []string
	cmdHistAll         []string
	cmdHistFilter      string
	cmdHistPaths       []string
	quickCDMatches     []string
	quickCDIndex       int
	quickCDSeed        string
	keyActionToCombo   map[KeyAction]string
	baseKeyBindings    map[KeyAction]string
	keyOverrideByKey   map[string]KeyAction
	keymapOverride     string               // preset chosen in Preferences ("" = config)
	presetKeys         map[string]KeyAction // preset keys beyond each action's main key
	keySeqs            map[string]KeyAction // two-key sequences ("g g")
	keySeqPrefixes     map[string]bool      // first keys of sequences
	keySeqPending      string               // first key typed, waiting for the second
	keySeqAt           time.Time            // when keySeqPending was typed
	createDir          bool                 // the create prompt makes a folder (New Folder)
	plugins            []plugin.Manifest    // installed plugins
	pluginErrs         []error              // plugins that failed to load
	previewBusy        bool                 // a render of the open preview is running
	previewByPlugin    bool                 // a plugin previewer owns the open preview
	keymapOptions      []KeyAction
	keymapCapture      KeyAction
	searchMode         bool
	searchFocus        int
	searchQuery        string
	searchQueryCur     int
	searchQuerySel     int
	searchReplace      string
	searchReplaceCur   int
	searchReplaceSel   int
	searchResults      []searchHit
	replacePlan        *replacePlan
	searchByName       bool
	searchRegex        bool
	searchCase         bool
	searchPartial      bool
	searchSelected     int
	searchReqSeq       int
	globalFilter       string
	globalExtFilter    string
	showMonitorBar     bool
	monitorCPU         []float64
	monitorMem         []float64
	monitorMemTotalMB  uint64
	monitorMemPct      float64
	monitorAllocMB     uint64
	monitorGoroutine   int
	monitorNumCPU      int
	monitorNetRxKB     []float64
	monitorNetTxKB     []float64
	monitorNetRxPkt    []float64
	monitorNetTxPkt    []float64
	monitorNetIface    map[string][]float64
	monitorNetStats    []monitor.NetStat
	monitorConnStats   []connectionProbe
	monitorDiskRKB     []float64
	monitorDiskWKB     []float64
	monitorDisks       []monitor.DiskStat
	monitorPrevRxB     uint64
	monitorPrevTxB     uint64
	monitorPrevRxPkt   uint64
	monitorPrevTxPkt   uint64
	monitorPrevIface   map[string]uint64
	monitorPrevDRB     uint64
	monitorPrevDWB     uint64
	monitorPrevTick    time.Time
	monitorScroll      int
	monitorBodyCache   []string
	monitorCacheW      int
	monitorCacheH      int
	monitorDirty       bool
	monitorVersion     int // bumped whenever monitorBodyCache is rebuilt
	monitorGen         int // identifies the live tick chain; older chains stop
	monitorSampling    bool
	gpuStream          *monitor.GPUStream // nvidia-smi in loop mode while the monitor window is open
	lastConnProbe      time.Time
	bindGen            int // bumped whenever key bindings change
	helpVisible        bool
	helpQuery          string
	helpCursor         int
	helpSelAnchor      int
	helpSelected       int
	helpScroll         int    // first visible line of the topic
	helpShown          string // topic and search the scroll position belongs to
	helpContext        string
	previewPath        string
	previewLines       []string
	previewMeta        []string
	previewScroll      int
	previewReqSeq      int
	previewName        string      // file name that picks the language (inside archives too)
	previewMode        previewMode // plain, rendered Markdown, or a picture
	previewSource      []string    // plain lines, for Tab and re-rendering
	previewCode        []string    // highlighted source, or nil
	previewRendered    []string    // rendered Markdown, or nil
	termBg             string      // "dark"/"light" once the terminal reported its background
	lastMouseAt        time.Time
	lastMouseKey       string // what the last press was on
	lastMouseCount     int
}

func uiText(key string, data any, fallback string) string {
	s := renderUI(key, data)
	if s == "" {
		return fallback
	}
	return s
}

func runTea(cfg config.Config) error {
	m, err := newModel(cfg)
	if err != nil {
		return err
	}
	if w, err := fs.NewWatcher(250 * time.Millisecond); err == nil {
		m.watcher = w
		defer w.Close()
	} else {
		log.Warn("directory watcher unavailable; refresh with F5", "error", err)
	}
	defer m.remotePool.Close()
	final, err := tea.NewProgram(m).Run()
	if fm, ok := final.(model); ok {
		if fm.term != nil {
			fm.term.Close()
		}
		fm.gpuStream.Stop()
	}
	return err
}

func newModel(cfg config.Config) (model, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return model{}, err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return model{}, err
	}
	wd, err := os.Getwd()
	if err != nil {
		wd = home // the folder bc was started in is gone
	}
	wd = startFolder(wd, home)

	m := model{
		cfg:              cfg,
		sortModes:        []fs.SortMode{fs.SortName, fs.SortSize, fs.SortTime, fs.SortType},
		panes:            []pane{newPane(wd), newPane(home)},
		prevPane:         1,
		panesPerScreen:   3,
		grid:             defaultGrid(),
		rc:               &renderCache{},
		status:           uiText("m_status_ready", nil, "Ready"),
		globalSelection:  map[string]struct{}{},
		queuePolicy:      ops.ConflictSkip,
		renderShadows:    true,
		renderIcons:      true,
		aiShareFolder:    cfg.AI.SharesFolder(),
		focused:          true,
		previewOnEnter:   true,
		previewMediaOn:   true,
		previewImageOn:   true,
		previewVideoOn:   true,
		previewAudioOn:   true,
		previewPDFOn:     true,
		previewBackend:   mediaBackendFull,
		renameSelectBase: true,
		enableMouse:      true,
		reducedMotion:    cfg.ReducedMotion,
		utilityTabs:      []string{"monitors", "terminal", "ai-chat", "connections"},
		observedKeys:     map[string]int{},
		connLastUsed:     map[string]time.Time{},
		caretStyle:       "bar",
		keyActionToCombo: defaultActionBindings(),
		keyOverrideByKey: map[string]KeyAction{},
	}
	m.applyConfigKeybindings()
	for i, mode := range m.sortModes {
		if string(mode) == cfg.SortBy {
			m.sortIndex = i
			break
		}
	}
	m.layout = cfg.Layout
	var restoredTabs []tabs.NavTab
	restoredActive := 0
	if state, ok, _ := session.Load(cfg.SessionPath); ok {
		m.restorePanes(state)
		if validLayout(state.Layout) {
			m.layout = state.Layout
		}
		for _, t := range state.Tabs {
			paths := make([]string, 0, 2)
			for _, raw := range t.AllPaths() {
				if p, ok := restorablePath(raw); ok {
					paths = append(paths, p)
				}
			}
			if len(paths) >= 2 {
				restoredTabs = append(restoredTabs, tabs.NewTab(t.Name, paths))
			}
		}
		restoredActive = state.ActiveTab
		if cfg.PersistentGlobalSelection {
			for _, p := range state.GlobalSelection {
				if _, err := os.Lstat(p); err == nil {
					m.globalSelection[p] = struct{}{}
				}
			}
		}
		m.activePane = min(max(state.ActivePane, 0), len(m.panes)-1)
		m.cfg.ShowHidden = state.ShowHidden
		m.status = uiText("m_status_session_restored", nil, "Session restored")
	}
	udDefaults := userdata.State{
		RenderShadows:       m.renderShadows,
		RenderIcons:         m.renderIcons,
		PreviewOnEnter:      m.previewOnEnter,
		PreviewMediaOn:      m.previewMediaOn,
		PreviewImageOn:      m.previewImageOn,
		PreviewVideoOn:      m.previewVideoOn,
		PreviewAudioOn:      m.previewAudioOn,
		PreviewPDFOn:        m.previewPDFOn,
		PreviewMediaBackend: m.previewBackend,
		PreviewFlagsVersion: 1,
		ShowMonitorBar:      m.showMonitorBar,
		CaretStyle:          m.caretStyle,
		QueuePolicy:         string(m.queuePolicy),
	}
	if ud, err := userdata.Ensure(cfg.UserDataPath, udDefaults); err == nil {
		m.applyUserData(ud)
	} else {
		log.Warn("user data", "error", err)
		m.status = uiText("st_state_unreadable", map[string]any{"Error": err.Error()}, "Preferences could not be read: "+err.Error())
	}
	m.savedUser = m.userState()
	m.rememberConfig()
	toolOverrides = cfg.Tools
	m.remotePool = remote.NewPool()
	m.authEvents = make(chan tea.Msg, 8)
	if cfg.UserDataPath != "" {
		m.journal = journal.Open(journalPathFor(cfg.UserDataPath))
	}
	m.applyCurrentTheme()
	m.loadPlugins()

	m.prompts.Close()
	for i, p := range cfg.StartPaths {
		if i < len(m.panes) {
			m.panes[i].Path = p
			m.panes[i].Mode = paneModeNav
		}
	}
	if len(cfg.StartPaths) > 0 {
		m.activePane = 0
	}
	m.navTabs = tabs.NewManager(m.panePaths())
	if len(restoredTabs) > 0 {
		m.navTabs.Items = restoredTabs
		m.navTabs.Active = min(max(restoredActive, 0), len(restoredTabs)-1)
		// The active tab mirrors the restored panes so both views agree.
		m.navTabs.Current().SetPaths(m.panePaths())
	}
	if m.panes[m.activePane].isInfo() {
		m.activePane = m.firstNavPane()
	}
	m.refreshAll()
	if cfg.StartWorkspace != "" {
		m.openWorkspace(cfg.StartWorkspace)
	}
	return m, nil
}

func (m model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.showMonitorBar {
		cmds = append(cmds, monitorTickAfter(m.monitorGen, 50*time.Millisecond))
	}
	if m.watcher != nil {
		cmds = append(cmds, waitDirChange(m.watcher))
	}
	if m.authEvents != nil {
		cmds = append(cmds, waitAuthEvent(m.authEvents))
	}
	cmds = append(cmds, wtKeyHintCmd(), m.recoverCmd(), tea.RequestBackgroundColor)
	return tea.Batch(cmds...)
}

func newPane(path string) pane {
	return pane{Path: path, LocalSelection: map[string]struct{}{}}
}

// active is the pane commands act on. When an info pane has focus, navigation and file
// commands act on the navigator it is showing, so active resolves to that navigator.
func (m *model) active() *pane {
	return &m.panes[m.activeNavIndex()]
}

// otherPane is the copy/move target: the previously focused navigator, or the next
// navigator after the active one. With a single navigator it is the active pane itself.
func (m *model) otherPane() *pane {
	src := m.activeNavIndex()
	if m.prevPane != src && m.prevPane >= 0 && m.prevPane < len(m.panes) && !m.panes[m.prevPane].isInfo() {
		return &m.panes[m.prevPane]
	}
	for d := 1; d < len(m.panes); d++ {
		i := (src + d) % len(m.panes)
		if !m.panes[i].isInfo() {
			return &m.panes[i]
		}
	}
	return &m.panes[src]
}

// activeNavIndex is the index of the navigator that commands act on.
func (m *model) activeNavIndex() int {
	if m.activePane < 0 || m.activePane >= len(m.panes) {
		m.activePane = 0
	}
	if m.panes[m.activePane].isInfo() {
		return m.infoSourceIndex()
	}
	return m.activePane
}

// infoSourceIndex is the navigator an info pane mirrors: the last focused navigator.
func (m model) infoSourceIndex() int {
	if m.activePane >= 0 && m.activePane < len(m.panes) && !m.panes[m.activePane].isInfo() {
		return m.activePane
	}
	if m.prevPane >= 0 && m.prevPane < len(m.panes) && !m.panes[m.prevPane].isInfo() {
		return m.prevPane
	}
	return m.firstNavPane()
}

func (m model) firstNavPane() int {
	for i := range m.panes {
		if !m.panes[i].isInfo() {
			return i
		}
	}
	return 0
}

func (m model) navPaneCount() int {
	n := 0
	for i := range m.panes {
		if !m.panes[i].isInfo() {
			n++
		}
	}
	return n
}

// focusPane moves focus to pane i, remembering the previous navigator as the target.
func (m *model) focusPane(i int) {
	if i < 0 || i >= len(m.panes) || i == m.activePane {
		return
	}
	if cur := m.activePane; cur >= 0 && cur < len(m.panes) && !m.panes[cur].isInfo() {
		m.prevPane = cur
	}
	m.clearTypedJump() // the typed filter belonged to the pane we are leaving
	m.activePane = i
	m.ensurePaneVisible()
}

// cycleFocus moves focus to the next (delta 1) or previous (delta -1) pane.
func (m *model) cycleFocus(delta int) {
	n := len(m.panes)
	m.focusPane(((m.activePane+delta)%n + n) % n)
}

// panePaths lists every pane's folder (info panes keep a folder too, for when they
// switch back to navigation).
func (m model) panePaths() []string {
	out := make([]string, len(m.panes))
	for i, p := range m.panes {
		out[i] = p.Path
	}
	return out
}

// restorePanes applies the saved pane set: paths, modes, and the accordion setting.
func (m *model) restorePanes(state session.State) {
	paths := state.Panes
	if len(paths) < 2 {
		paths = []string{state.LeftPath, state.RightPath}
	}
	panes := make([]pane, 0, len(paths))
	for i, raw := range paths {
		p, ok := restorablePath(raw)
		if !ok {
			p = m.panes[min(i, len(m.panes)-1)].Path
		}
		np := newPane(p)
		if i < len(state.PaneModes) && state.PaneModes[i] == paneModeInfo {
			np.Mode = paneModeInfo
		}
		panes = append(panes, np)
	}
	m.panes = panes
	if m.navPaneCount() == 0 {
		m.panes[0].Mode = paneModeNav
	}
	if state.PanesPerScreen > 0 {
		m.panesPerScreen = state.PanesPerScreen
	}
	if len(state.Grid) > 0 {
		m.grid = gridFromSpec(state.Grid)
	}
	m.prevPane = min(max(state.PrevPane, 0), len(m.panes)-1)
}

func (m *model) currentEntry() (fs.Entry, bool) {
	p := m.active()
	if p.Cursor < 0 || p.Cursor >= len(p.Entries) || len(p.Entries) == 0 {
		return fs.Entry{}, false
	}
	return p.Entries[p.Cursor], true
}

func (m *model) refreshAll() {
	m.gitStale = true
	m.watchedPaths = "" // a folder that was replaced has to be watched again
	forgetGitRoots()
	// Panes showing the same folder share one directory read.
	m.listMemo = map[string]listing{}
	for i := range m.panes {
		m.loadPane(&m.panes[i])
	}
	m.listMemo = nil
}

// listing is one directory read, shared by panes during refreshAll.
type listing struct {
	entries []fs.Entry
	err     error
}

// restorablePath maps a persisted pane path to one that is safe to open at startup.
// Remote panes come back as My Computer so startup never blocks on a network connection,
// and folders that no longer exist are skipped.
func restorablePath(p string) (string, bool) {
	switch {
	case p == "":
		return "", false
	case p == myComputerPath || p == legacyMyComputerPath || strings.HasPrefix(p, "ssh://") || strings.HasPrefix(p, "remote://"):
		return myComputerPath, true
	}
	if info, err := os.Stat(p); err != nil || !info.IsDir() {
		return "", false
	}
	return p, true
}

// dirChangedMsg reports that a watched folder's contents changed on disk.
type dirChangedMsg struct{ Dir string }

func waitDirChange(w *fs.Watcher) tea.Cmd {
	return func() tea.Msg { return dirChangedMsg{Dir: <-w.Changes} }
}

// syncWatches points the watcher at the folders currently shown in the panes.
func (m *model) syncWatches() {
	if m.watcher == nil {
		return
	}
	paths := m.panePaths()
	key := strings.Join(paths, "\x00")
	if m.watchedPaths == key {
		return
	}
	m.watchedPaths = key
	m.watcher.WatchLater(paths...)
}

// handleDirChanged reloads panes showing dir, keeping the cursor on the same item.
func (m *model) handleDirChanged(dir string) tea.Cmd {
	for d := range m.dirSizes {
		if ops.IsWithin(d, dir) {
			delete(m.dirSizes, d) // something in it changed since it was measured
		}
	}
	m.gitStale = true
	m.watchedPaths = ""
	for i := range m.panes {
		p := &m.panes[i]
		if !strings.HasPrefix(p.Path, "ssh://") && p.Path != myComputerPath && ops.SamePath(p.Path, dir) {
			m.reloadKeepingCursor(p)
		}
	}
	if m.watcher == nil {
		return nil
	}
	return waitDirChange(m.watcher)
}

func (m *model) reloadKeepingCursor(p *pane) {
	name := ""
	if p.Cursor >= 0 && p.Cursor < len(p.Entries) {
		name = p.Entries[p.Cursor].Name
	}
	m.loadPane(p)
	for i, e := range p.Entries {
		if e.Name == name {
			p.Cursor = i
			return
		}
	}
}
