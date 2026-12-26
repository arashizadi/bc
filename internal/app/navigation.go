package app

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/archive"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

func (m *model) loadPane(p *pane) {
	if strings.HasPrefix(p.Path, "ssh:/") && !strings.HasPrefix(p.Path, "ssh://") {
		p.Path = strings.Replace(p.Path, "ssh:/", "ssh://", 1)
	}
	if p.Path == myComputerPath {
		p.Error = ""
		p.Entries = m.myComputerEntries()
		if p.Cursor >= len(p.Entries) {
			p.Cursor = max(0, len(p.Entries)-1)
		}
		return
	}
	if strings.HasPrefix(p.Path, "ssh://") {
		m.loadRemotePane(p)
		return
	}
	if strings.HasPrefix(p.Path, kubeScheme) {
		m.loadKubePane(p)
		return
	}
	if isArcPath(p.Path) {
		m.loadArchivePane(p)
		return
	}
	l, ok := m.listMemo[p.Path]
	if !ok {
		var done bool
		l, done = m.readLocalDir(p.Path)
		if !done {
			// A slow folder (network share, sleeping USB drive): keep what the pane shows,
			// mark it loading, and finish when the listing arrives.
			p.Loading = true
			return
		}
		if m.listMemo != nil {
			m.listMemo[p.Path] = l
		}
	}
	m.applyLocalListing(p, l)
}

// localListBudget is how long the UI waits for a local folder listing before it continues
// and lets the listing finish in the background. Tests raise it to stay deterministic.
var localListBudget = 40 * time.Millisecond

// localListedMsg delivers a local listing that took longer than localListBudget.
type localListedMsg struct {
	Path string
	L    listing
}

// readLocalDir lists dir, waiting at most localListBudget. When the listing is slower,
// done is false and a command delivering localListedMsg is queued instead.
func (m *model) readLocalDir(dir string) (l listing, done bool) {
	if _, pending := m.pendingLocal[dir]; pending {
		// The listing under way may miss what changed since: read once more after it.
		m.pendingLocal[dir] = true
		return listing{}, false
	}
	showHidden, mode, asc := m.cfg.ShowHidden, m.sortModes[m.sortIndex], m.cfg.SortAsc
	ch := make(chan listing, 1)
	go func() {
		var r listing
		r.entries, r.err = readDirFunc(dir, showHidden, mode, asc)
		ch <- r
	}()
	timer := time.NewTimer(localListBudget)
	defer timer.Stop()
	select {
	case l = <-ch:
		return l, true
	case <-timer.C:
	}
	if m.pendingLocal == nil {
		m.pendingLocal = map[string]bool{}
	}
	m.pendingLocal[dir] = false
	m.pendingCmds = append(m.pendingCmds, func() tea.Msg { return localListedMsg{Path: dir, L: <-ch} })
	return listing{}, false
}

// applyLocalListed installs a slow listing into every pane that still shows its folder.
func (m *model) applyLocalListed(msg localListedMsg) {
	again := m.pendingLocal[msg.Path]
	delete(m.pendingLocal, msg.Path)
	shown := false
	for i := range m.panes {
		if p := &m.panes[i]; p.Path == msg.Path && p.Mode != paneModeInfo {
			m.applyLocalListing(p, msg.L)
			shown = true
		}
	}
	if !again || !shown {
		return
	}
	if l, done := m.readLocalDir(msg.Path); done {
		m.applyLocalListed(localListedMsg{Path: msg.Path, L: l})
		return
	}
	for i := range m.panes {
		if p := &m.panes[i]; p.Path == msg.Path && p.Mode != paneModeInfo {
			p.Loading = true
		}
	}
}

// applyLocalListing filters and installs a local folder listing into p.
func (m *model) applyLocalListing(p *pane, l listing) {
	p.Loading = false
	entries, err := l.entries, l.err
	if err != nil {
		p.Error = err.Error()
		p.Entries = nil
		p.Cursor = 0
		m.pruneSelections(p)
		return
	}
	p.Error = ""
	filtered := make([]fs.Entry, 0, len(entries))
	for _, e := range entries {
		if !matchFilterExpr(e.Name, p.Filter) || !matchFilterExpr(e.Name, m.globalFilter) {
			continue
		}
		if !matchExtFilter(e.Name, e.IsDir, p.ExtFilter) {
			continue
		}
		if !matchExtFilter(e.Name, e.IsDir, m.globalExtFilter) {
			continue
		}
		filtered = append(filtered, e)
	}
	if !isRootPath(p.Path) {
		parent := filepath.Dir(p.Path)
		filtered = append([]fs.Entry{{
			Name:  "..",
			Path:  parent,
			IsDir: true,
		}}, filtered...)
	}
	if m.sortModes[m.sortIndex] == fs.SortSize && len(m.dirSizes) > 0 {
		m.sortListing(filtered)
	}
	// After a refresh the cursor stays on its item, wherever that is now.
	at := ""
	if p.Cursor >= 0 && p.Cursor < len(p.Entries) && p.Entries[p.Cursor].Name != ".." {
		at = p.Entries[p.Cursor].Path
	}
	p.Entries = filtered
	if i := slices.IndexFunc(p.Entries, func(e fs.Entry) bool { return e.Path == at }); at != "" && i >= 0 {
		p.Cursor = i
	}
	if p.Cursor >= len(p.Entries) {
		p.Cursor = max(0, len(p.Entries)-1)
	}
	m.pruneSelections(p)
}

// loadRemotePane starts a background listing; the pane shows a loading state until the
// remoteListedMsg arrives, so slow hosts (or credential prompts) never freeze the UI.
func (m *model) loadRemotePane(p *pane) {
	if _, _, ok := m.resolveSSHPanePath(p.Path); !ok {
		p.Error = uiText("m_err_invalid_ssh_pane_path", nil, "invalid ssh pane path")
		p.Entries = nil
		p.Cursor = 0
		return
	}
	p.Loading = true
	p.Error = ""
	if cmd := m.remoteListCmd(p.Path); cmd != nil {
		m.pendingCmds = append(m.pendingCmds, cmd)
	}
}

func isRegex(s string) bool {
	return strings.ContainsAny(s, "[](){}*+?|\\^$")
}

// isGlob reports whether s looks like a shell glob ("*.go", "img_??.png") rather than a regex.
func isGlob(s string) bool {
	return strings.ContainsAny(s, "*?") && !strings.ContainsAny(s, "()+|\\^${}")
}

var filterRegexCache = map[string]*regexp.Regexp{}

// matchFilterExpr matches name case-insensitively against a glob, a regex, or plain text.
// An invalid regex falls back to a literal substring match instead of matching everything.
func matchFilterExpr(name, expr string) bool {
	if expr == "" {
		return true
	}
	lname := strings.ToLower(name)
	if isGlob(expr) {
		ok, err := path.Match(strings.ToLower(expr), lname)
		if err == nil {
			return ok
		}
	}
	if isRegex(expr) {
		re, cached := filterRegexCache[expr]
		if !cached {
			re, _ = regexp.Compile("(?i)" + expr)
			filterRegexCache[expr] = re
		}
		if re != nil && re.MatchString(name) {
			return true
		}
	}
	return strings.Contains(lname, strings.ToLower(expr))
}

func matchExtFilter(name string, isDir bool, spec string) bool {
	if isDir || strings.TrimSpace(spec) == "" {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if ext == "" {
		ext = strings.ToLower(name)
	}
	parts := strings.Split(spec, ",")
	includes := make([]string, 0, len(parts))
	excludes := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.ToLower(strings.TrimSpace(p))
		if t == "" {
			continue
		}
		neg := strings.HasPrefix(t, "!")
		if neg {
			t = strings.TrimSpace(strings.TrimPrefix(t, "!"))
		}
		t = strings.TrimPrefix(t, "*.")
		t = strings.TrimPrefix(t, ".")
		if t == "" {
			continue
		}
		if neg {
			excludes = append(excludes, t)
		} else {
			includes = append(includes, t)
		}
	}
	for _, x := range excludes {
		if ext == x || strings.HasSuffix(strings.ToLower(name), "."+x) {
			return false
		}
	}
	if len(includes) == 0 {
		return true
	}
	for _, in := range includes {
		if ext == in || strings.HasSuffix(strings.ToLower(name), "."+in) {
			return true
		}
	}
	return false
}

func (m *model) pruneSelections(p *pane) {
	valid := map[string]struct{}{}
	for _, e := range p.Entries {
		valid[e.Path] = struct{}{}
	}
	for k := range p.LocalSelection {
		if _, ok := valid[k]; !ok {
			delete(p.LocalSelection, k)
		}
	}
}

func (m *model) moveCursor(delta int) {
	p := m.active()
	if len(p.Entries) == 0 {
		return
	}
	p.Cursor += delta
	if p.Cursor < 0 {
		p.Cursor = 0
	}
	if p.Cursor >= len(p.Entries) {
		p.Cursor = len(p.Entries) - 1
	}
}

func (m *model) jumpToFirst() {
	if len(m.active().Entries) > 0 {
		m.active().Cursor = 0
	}
}

func (m *model) jumpToLast() {
	p := m.active()
	if len(p.Entries) > 0 {
		p.Cursor = len(p.Entries) - 1
	}
}

func (m *model) page(delta int) {
	rows := m.paneRows()
	for _, r := range m.paneRects() {
		if r.idx == m.activePane {
			rows = r.rows
		}
	}
	m.moveCursor(delta * max(1, rows-1)) // one row stays visible for context
}

func (m *model) handleTypedJump(runes []rune) {
	if len(runes) == 0 {
		return
	}
	clean := make([]rune, 0, len(runes))
	for _, r := range runes {
		if unicode.IsPrint(r) && !unicode.IsControl(r) {
			clean = append(clean, r)
		}
	}
	if len(clean) == 0 {
		return
	}
	now := time.Now()
	if now.After(m.jumpUntil) {
		m.jumpBuffer = ""
	}
	m.jumpBuffer += strings.ToLower(string(clean))
	m.jumpUntil = now.Add(3 * time.Second)
	m.pendingCmds = append(m.pendingCmds, jumpExpiryCmd(m.jumpUntil))
	p := m.active()
	if len(p.Entries) == 0 {
		return
	}
	start := p.Cursor + 1
	for range 2 {
		for i := start; i < len(p.Entries); i++ {
			if strings.HasPrefix(strings.ToLower(p.Entries[i].Name), m.jumpBuffer) {
				p.Cursor = i
				m.status = uiText("m_status_jump", map[string]any{"Jump": m.jumpBuffer}, "Jump: "+m.jumpBuffer)
				return
			}
		}
		start = 0
	}
	m.jumpUntil = time.Now().Add(1 * time.Second)
	m.pendingCmds = append(m.pendingCmds, jumpExpiryCmd(m.jumpUntil))
	m.status = uiText("m_status_no_match", map[string]any{"Jump": m.jumpBuffer}, "No match for: "+m.jumpBuffer)
}

func (m *model) backspaceTypedJump() bool {
	if m.jumpBuffer == "" {
		return false
	}
	if time.Now().After(m.jumpUntil) {
		m.jumpBuffer = ""
		return false
	}
	_, last := utf8.DecodeLastRuneInString(m.jumpBuffer)
	m.jumpBuffer = m.jumpBuffer[:len(m.jumpBuffer)-last]
	if m.jumpBuffer == "" {
		m.status = uiText("st_jump_cleared", nil, "Jump cleared")
		return true
	}
	m.jumpUntil = time.Now().Add(3 * time.Second)
	m.pendingCmds = append(m.pendingCmds, jumpExpiryCmd(m.jumpUntil))
	p := m.active()
	for i := 0; i < len(p.Entries); i++ {
		if strings.HasPrefix(strings.ToLower(p.Entries[i].Name), m.jumpBuffer) {
			p.Cursor = i
			m.status = uiText("m_status_jump", map[string]any{"Jump": m.jumpBuffer}, "Jump: "+m.jumpBuffer)
			return true
		}
	}
	m.jumpUntil = time.Now().Add(1 * time.Second)
	m.pendingCmds = append(m.pendingCmds, jumpExpiryCmd(m.jumpUntil))
	m.status = uiText("m_status_no_match", map[string]any{"Jump": m.jumpBuffer}, "No match for: "+m.jumpBuffer)
	return true
}

func (m *model) clearLocalTransientFilters() {
	p := m.active()
	p.Filter = ""
	p.ExtFilter = ""
	m.clearTypedJump()
}

// clearTypedJump drops the type-to-filter text. It belongs to the folder it was typed in,
// so entering or leaving a folder (or switching pane/tab) clears it at once.
func (m *model) clearTypedJump() {
	m.jumpBuffer = ""
	m.jumpUntil = time.Time{}
}

// jumpExpiredMsg redraws the pane once the type-to-filter text times out, so the full
// listing comes back without waiting for another key.
type jumpExpiredMsg struct{ until time.Time }

func jumpExpiryCmd(until time.Time) tea.Cmd {
	return tea.Tick(time.Until(until)+20*time.Millisecond, func(time.Time) tea.Msg { return jumpExpiredMsg{until: until} })
}

func (m *model) navigateTo(p *pane, path string, addHistory bool) {
	next := path
	if strings.HasPrefix(path, "ssh://") || strings.HasPrefix(path, "remote://") || strings.HasPrefix(path, kubeScheme) || isArcPath(path) || path == myComputerPath {
		// Keep virtual/scheme paths intact; filepath.Clean breaks URI-like prefixes (e.g. ssh:// -> ssh:/).
		next = path
	} else {
		next = filepath.Clean(path)
	}
	if p.Path == next {
		return
	}
	if addHistory {
		p.HistoryBack = append(p.HistoryBack, p.Path)
		p.HistoryForward = nil
	}
	m.showFolder(p, next)
}

// showFolder points p at another folder and loads it.
func (m *model) showFolder(p *pane, next string) {
	m.leaveFolder(p, next)
	m.recordVisit(next)
	m.gitStale = true
	m.clearLocalTransientFilters()
	m.loadPane(p)
}

// leaveFolder sets p's path without loading it. The old folder's entries must not show
// under the new path while a slow (remote or background local) listing is still loading,
// and its selection must not be left for the next operation to act on unseen.
func (m *model) leaveFolder(p *pane, next string) {
	p.Path = next
	p.Cursor = 0
	p.Entries = nil
	p.Error = ""
	p.SelectPath = ""
	p.LocalSelection = map[string]struct{}{}
}

func (m *model) enter(forcePreview bool) tea.Cmd {
	paths := m.selectedOrCursorPaths()
	if len(paths) == 0 {
		return nil
	}
	dirs := make([]string, 0)
	files := make([]string, 0)
	for _, p := range paths {
		if strings.HasPrefix(p, kubeScheme) {
			if e, ok := m.entryByPath(p); ok && e.IsDir {
				dirs = append(dirs, p)
			} else if len(paths) == 1 {
				if forcePreview {
					return m.describeKubePod(p)
				}
				return m.openPodFiles(p)
			}
			continue
		}
		if strings.HasPrefix(p, "ssh://") {
			if e, ok := m.entryByPath(p); ok && e.IsDir {
				dirs = append(dirs, p)
			} else {
				files = append(files, p)
			}
			continue
		}
		if strings.HasPrefix(p, "remote://") {
			continue
		}
		if isArcPath(p) {
			if e, ok := m.entryByPath(p); ok && e.IsDir {
				dirs = append(dirs, p)
			} else if len(paths) == 1 {
				return m.openArchivePreview(p)
			}
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.IsDir() {
			dirs = append(dirs, p)
		} else if len(paths) == 1 && !forcePreview && archive.Supported(p) {
			dirs = append(dirs, arcPath(p, "")) // archives open like folders
		} else {
			files = append(files, p)
		}
	}
	if len(files) > 0 && (forcePreview || (m.previewOnEnter && len(paths) == 1 && len(files) == 1 && len(dirs) == 0)) {
		return m.openFilePreview(files[0])
	}

	local := make([]string, 0, len(files))
	for _, f := range files {
		if !strings.HasPrefix(f, "ssh://") {
			local = append(local, f)
		}
	}
	openCmd := m.openFiles(local)
	for _, p := range paths {
		if kind, ok := strings.CutPrefix(p, "remote://tools|"); ok {
			return m.openToolPicker(kind)
		}
		if strings.HasPrefix(p, "remote://") {
			if c, kind, ok := m.resolveRemotePathProfile(p); ok {
				if c.Type == "kube" {
					m.connLastUsed[connectionKey(c)] = time.Now()
					return m.openKubeContext(c, forcePreview)
				}
				if kind == "discovered" {
					m.importDiscoveredConnection(c)
					m.connLastUsed[connectionKey(c)] = time.Now()
					if c.Type == "ssh" || c.Type == "sftp" {
						if !m.navigateToSSHProfile(c, true) {
							return nil
						}
						return nil
					}
					m.openConnectionsRoot()
					return nil
				}
				if c.Type == "ssh" || c.Type == "sftp" {
					m.connLastUsed[connectionKey(c)] = time.Now()
					if !m.navigateToSSHProfile(c, true) {
						return nil
					}
					return nil
				}
				m.connLastUsed[connectionKey(c)] = time.Now()
				m.openConnectionsRoot()
				name := c.Name
				if name == "" {
					name = c.User + "@" + c.Host
				}
				m.status = uiText("st_selected_connection", map[string]any{"Value": name}, "Selected connection: "+name)
				return nil
			}
			m.status = uiText("m_status_remote_placeholder", map[string]any{"Name": strings.TrimPrefix(p, "remote://")}, "Remote browser placeholder: "+strings.TrimPrefix(p, "remote://"))
			return nil
		}
	}
	if len(dirs) == 1 {
		m.navigateTo(m.active(), dirs[0], true)
	} else if len(dirs) > 1 {
		cur := m.navTabs.Current()
		for i, d := range dirs {
			if i == 0 {
				m.navigateTo(m.active(), d, true)
				continue
			}
			if cur != nil {
				paths := cur.AllPaths()
				if i := m.activeNavIndex(); i < len(paths) {
					paths[i] = d
				}
				m.navTabs.AddPaths(paths)
			}
		}
	}
	m.status = uiText("m_status_opened_counts", map[string]any{"Files": len(files), "Dirs": len(dirs)}, fmt.Sprintf("Opened files:%d dirs:%d", len(files), len(dirs)))
	if m.openErr != "" {
		m.status = m.openErr
	}
	return openCmd
}

func (m *model) entryByPath(p string) (fs.Entry, bool) {
	for _, e := range m.active().Entries {
		if e.Path == p {
			return e, true
		}
	}
	return fs.Entry{}, false
}

func (m *model) back() {
	p := m.active()
	if loc, ok := parseKubePath(p.Path); ok {
		child := p.Path
		m.navigateTo(p, loc.parent(), true)
		if strings.HasPrefix(p.Path, kubeScheme) {
			p.SelectPath = child // the listing arrives later
		}
		m.status = uiText("m_status_moved_to", map[string]any{"Path": displayPath(p.Path)}, "Moved to "+displayPath(p.Path))
		return
	}
	if strings.HasPrefix(p.Path, "ssh://") {
		prof, remotePath, ok := m.resolveSSHPanePath(p.Path)
		if !ok {
			return
		}
		if remotePath == "/" || remotePath == "~" {
			m.navigateTo(p, myComputerPath, true)
			m.status = uiText("m_status_my_computer", nil, "My Computer")
			return
		}
		parent := path.Dir(remotePath)
		if parent == "." {
			parent = "/"
		}
		child := p.Path
		m.navigateTo(p, buildSSHPanePath(connectionKey(prof), parent), true)
		p.SelectPath = child // the listing arrives later
		m.status = uiText("m_status_moved_to", map[string]any{"Path": p.Path}, "Moved to "+p.Path)
		return
	}
	if p.Path == myComputerPath {
		return
	}
	if isRootPath(p.Path) {
		m.navigateTo(p, myComputerPath, true)
		m.status = uiText("m_status_my_computer", nil, "My Computer")
		return
	}
	childName := filepath.Base(p.Path)
	parent := filepath.Dir(p.Path)
	if parent == p.Path {
		return
	}
	m.navigateTo(p, parent, true)
	// Keep cursor on the directory we just came from.
	for i, e := range p.Entries {
		if e.Name == childName {
			p.Cursor = i
			break
		}
	}
	m.status = uiText("m_status_moved_to", map[string]any{"Path": p.Path}, "Moved to "+p.Path)
}

func (m *model) historyBack() {
	p := m.active()
	if len(p.HistoryBack) == 0 {
		m.status = uiText("m_status_no_history_back", nil, "No history back")
		return
	}
	last := p.HistoryBack[len(p.HistoryBack)-1]
	p.HistoryBack = p.HistoryBack[:len(p.HistoryBack)-1]
	p.HistoryForward = append(p.HistoryForward, p.Path)
	m.showFolder(p, last)
	m.status = uiText("m_status_history_back", map[string]any{"Path": p.Path}, "History back: "+p.Path)
}

func (m *model) historyForward() {
	p := m.active()
	if len(p.HistoryForward) == 0 {
		m.status = uiText("m_status_no_history_forward", nil, "No history forward")
		return
	}
	next := p.HistoryForward[len(p.HistoryForward)-1]
	p.HistoryForward = p.HistoryForward[:len(p.HistoryForward)-1]
	p.HistoryBack = append(p.HistoryBack, p.Path)
	m.showFolder(p, next)
	m.status = uiText("m_status_history_forward", map[string]any{"Path": p.Path}, "History forward: "+p.Path)
}

func isRootPath(path string) bool {
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(clean)
		if vol == "" {
			return false
		}
		root := vol + string(os.PathSeparator)
		return strings.EqualFold(clean, root)
	}
	return clean == string(os.PathSeparator)
}

func (m *model) myComputerEntries() []fs.Entry {
	out := make([]fs.Entry, 0)
	seenRemote := map[string]struct{}{}
	for _, d := range fs.Drives() {
		name := d.Root
		switch d.Kind {
		case "network":
			name += "  " + uiText("drive_kind_network", nil, "network")
		case "removable":
			name += "  " + uiText("drive_kind_removable", nil, "removable")
		case "cdrom":
			name += "  " + uiText("drive_kind_cdrom", nil, "optical")
		}
		out = append(out, fs.Entry{Name: name, Path: d.Root, IsDir: true})
	}
	for _, b := range m.bookmarks {
		out = append(out, fs.Entry{Name: "★ " + displayPath(b), Path: b, IsDir: true})
	}
	for _, c := range m.cfg.Connections {
		name := c.Name
		if name == "" {
			name = c.User + "@" + c.Host
		}
		key := connectionKey(c)
		seenRemote[key] = struct{}{}
		out = append(out, fs.Entry{Name: "[" + strings.ToUpper(c.Type) + "] " + name, Path: "remote://saved|" + key, IsDir: true})
	}
	for _, d := range discoverDefaultConnections() {
		c := d.profile
		key := connectionKey(c)
		if _, exists := seenRemote[key]; exists {
			continue
		}
		name := c.Name
		if name == "" {
			name = c.User + "@" + c.Host
		}
		out = append(out, fs.Entry{Name: "[" + strings.ToUpper(c.Type) + " " + d.source + "] " + name, Path: "remote://discovered|" + key, IsDir: true})
	}
	return append(out, toolKindEntries()...)
}

func (m *model) resolveRemotePathProfile(path string) (remote.Profile, string, bool) {
	raw := strings.TrimPrefix(path, "remote://")
	parts := strings.SplitN(raw, "|", 2)
	if len(parts) != 2 {
		return remote.Profile{}, "", false
	}
	kind := parts[0]
	key := parts[1]
	if kind == "saved" {
		for _, c := range m.cfg.Connections {
			if connectionKey(c) == key {
				return c, "saved", true
			}
		}
		return remote.Profile{}, "", false
	}
	if kind == "discovered" {
		for _, d := range discoverDefaultConnections() {
			if connectionKey(d.profile) == key {
				return d.profile, "discovered", true
			}
		}
	}
	return remote.Profile{}, "", false
}

// localDrives lists drive roots as Windows reports them. Drives are not probed: an offline
// mapped network drive could stall the listing for many seconds.
func localDrives() []string {
	var out []string
	for _, d := range fs.Drives() {
		out = append(out, d.Root)
	}
	return out
}

func (m *model) toggleSort() {
	m.setSort(m.sortModes[(m.sortIndex+1)%len(m.sortModes)], m.cfg.SortAsc)
}

// sortByColumn sorts by the clicked column, or reverses the order when it already does.
func (m *model) sortByColumn(mode fs.SortMode) {
	asc := m.cfg.SortAsc
	if m.sortModes[m.sortIndex] == mode {
		asc = !asc
	}
	m.setSort(mode, asc)
}

func (m *model) setSort(mode fs.SortMode, asc bool) {
	m.sortIndex = max(0, slices.Index(m.sortModes, mode))
	m.cfg.SortAsc = asc
	m.resortPanes()
	m.status = uiText("m_status_sort", map[string]any{"Sort": mode, "Asc": asc}, "Sort: "+string(mode)+" "+m.sortArrow())
}

// resortPanes orders the listings already in memory; nothing is read again, so sorting a
// slow remote folder is instant. The cursor stays on its item.
func (m *model) resortPanes() {
	for i := range m.panes {
		p := &m.panes[i]
		if p.isInfo() || !hasDetails(*p) || len(p.Entries) == 0 {
			continue
		}
		at := ""
		if p.Cursor >= 0 && p.Cursor < len(p.Entries) {
			at = p.Entries[p.Cursor].Path
		}
		// A new backing array: frames and folder totals are cached per listing.
		p.Entries = slices.Clone(p.Entries)
		m.sortListing(p.Entries)
		p.Cursor = max(0, slices.IndexFunc(p.Entries, func(e fs.Entry) bool { return e.Path == at }))
	}
}

// sortListing sorts a pane's listing, leaving a leading ".." in place. Folders whose size
// was measured (Alt+S) take part in sorting by size.
func (m *model) sortListing(entries []fs.Entry) {
	if len(entries) > 0 && entries[0].Name == ".." {
		entries = entries[1:]
	}
	fs.SortEntriesSized(entries, m.sortModes[m.sortIndex], m.cfg.SortAsc, func(path string) int64 {
		return m.dirSizes[path].Bytes
	})
}

func (m *model) refresh() {
	m.refreshAll()
	m.status = uiText("m_status_refreshed_at", map[string]any{"Time": time.Now().Format("15:04:05")}, "Refreshed "+time.Now().Format("15:04:05"))
}

func (m *model) switchToTab(index int) {
	if index < 0 || index >= len(m.navTabs.Items) {
		return
	}
	if index != m.navTabs.Active {
		m.syncCurrentPathsToTab() // keep where the old tab was before leaving it
	}
	m.navTabs.Active = index
	m.clearTypedJump()
	cur := m.navTabs.Current()
	if cur == nil {
		return
	}
	paths := cur.AllPaths()
	for i := range m.panes {
		if to := paths[min(i, len(paths)-1)]; to != m.panes[i].Path {
			m.leaveFolder(&m.panes[i], to)
		}
	}
	m.refreshAll()
	m.status = uiText("st_tab", map[string]any{"Value": cur.Name}, "Tab: "+cur.Name)
}

func (m *model) syncCurrentPathsToTab() {
	cur := m.navTabs.Current()
	if cur == nil {
		return
	}
	cur.SetPaths(m.panePaths())
}

func (m *model) openDriveSwitchMenu() {
	drives := localDrives()
	opts := make([]string, 0, len(drives))
	paths := make([]string, 0, len(drives))
	for _, d := range drives {
		opts = append(opts, d)
		paths = append(paths, d)
	}
	if len(opts) == 0 {
		m.status = uiText("st_no_drives_found", nil, "No drives found")
		return
	}
	m.driveOptionPaths = paths
	m.openConfirm(prompt.KindDrive, "Switch Drive", opts, 0)
}

// readDirFunc lists local folders; tests replace it to simulate slow drives.
var readDirFunc = fs.ReadDir
