package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/charmbracelet/x/ansi"
)

// infoView is what an info pane shows for one item. It is rebuilt only when the item
// under the source navigator's cursor changes, never on every frame.
type infoView struct {
	Path  string
	Title string
	Meta  [][2]string // label, value
	Body  []string    // file head, folder listing, or kube details
	Note  string      // e.g. "binary file"

	text  []string      // a text file's lines as they are; Body may show them rendered
	stamp entryStamp    // the version of the file this describes
	asked infoRenderKey // the last render started (or found unnecessary)
}

// entryStamp tells versions of a file apart.
type entryStamp struct {
	size int64
	mod  int64
}

func stampOf(e fs.Entry) entryStamp { return entryStamp{e.Size, e.ModTime.UnixNano()} }

// infoMaxRead bounds how much of a file the info pane reads.
const infoMaxRead = 32 << 10

// infoTarget is the entry the info pane describes.
func (m model) infoTarget() (fs.Entry, bool) {
	src := m.panes[m.infoSourceIndex()]
	if src.Cursor < 0 || src.Cursor >= len(src.Entries) {
		return fs.Entry{}, false
	}
	return src.Entries[src.Cursor], true
}

func (m model) hasInfoPane() bool {
	return slices.ContainsFunc(m.panes, func(p pane) bool { return p.isInfo() })
}

// syncInfoPane refreshes the cached info view after the cursor moved to another item.
func (m *model) syncInfoPane() {
	if !m.hasInfoPane() {
		return
	}
	e, ok := m.infoTarget()
	if !ok {
		m.infoCache = infoView{}
		return
	}
	prev := m.infoCache
	if prev.Path == e.Path && prev.Title != "" && (prev.stamp == stampOf(e) || !isLocalEntry(e)) {
		m.syncInfoRender(e)
		return
	}
	if prev.Path != e.Path {
		m.infoScroll = 0
	}
	m.loadInfoView(e)
	m.infoCache.stamp = stampOf(e)
	if m.syncInfoRender(e) && prev.Path == e.Path && len(prev.Body) > 0 {
		m.infoCache.Body = prev.Body // no flicker while a changed file is rendered again
	}
}

// loadInfoView reads what the info pane shows for e.
func (m *model) loadInfoView(e fs.Entry) {
	if !isLocalEntry(e) {
		m.infoCache = m.buildInfoView(e) // no I/O
		return
	}
	// Local items are read off the UI goroutine; a slow drive shows "Loading" instead of
	// stalling every keystroke while the cursor moves.
	showHidden, icons := m.cfg.ShowHidden, m.renderIcons
	ch := make(chan infoView, 1)
	go func() { ch <- infoReader(e, showHidden, icons) }()
	timer := time.NewTimer(infoBudget)
	defer timer.Stop()
	select {
	case v := <-ch:
		m.infoCache = v
		return
	case <-timer.C:
	}
	m.infoCache = infoView{Path: e.Path, Title: e.Name, Note: uiText("info_loading", nil, "Loading...")}
	m.pendingCmds = append(m.pendingCmds, func() tea.Msg { return infoViewMsg{View: <-ch} })
}

// infoBudget is how long the UI waits for the info pane's reads before showing "Loading".
var infoBudget = 15 * time.Millisecond

// infoViewMsg delivers an info view that took longer than infoBudget to read.
type infoViewMsg struct{ View infoView }

// applyInfoView installs a late info view if the pane still describes that item.
func (m *model) applyInfoView(msg infoViewMsg) {
	if m.infoCache.Path == msg.View.Path {
		stamp := m.infoCache.stamp
		m.infoCache = msg.View
		m.infoCache.stamp = stamp
	}
}

// isLocalEntry reports an item on a local or mounted file system (one that needs I/O).
func isLocalEntry(e fs.Entry) bool {
	return e.Name != ".." && !strings.HasPrefix(e.Path, kubeScheme) && !isArcPath(e.Path) &&
		!strings.HasPrefix(e.Path, "remote://") && !strings.HasPrefix(e.Path, "ssh://") && e.Path != myComputerPath
}

func (m model) buildInfoView(e fs.Entry) infoView {
	v := infoView{Path: e.Path, Title: e.Name}
	switch {
	case e.Name == "..":
		v.Title = ".."
		v.Note = uiText("info_parent", nil, "Parent folder")
		return v
	case strings.HasPrefix(e.Path, kubeScheme):
		return m.kubeInfoView(e)
	case strings.HasPrefix(e.Path, "remote://"):
		v.Meta = append(v.Meta, [2]string{uiText("info_type", nil, "Type"), uiText("info_connection", nil, "Connection")})
		v.Note = uiText("info_connection_hint", nil, "Enter opens the connection")
		return v
	case isArcPath(e.Path):
		v.Meta = append(v.Meta, [2]string{uiText("info_type", nil, "Type"), kindLabel(e)})
		if !e.IsDir {
			v.Meta = append(v.Meta, [2]string{uiText("info_size", nil, "Size"), humanSize(e.Size)})
		}
		if !e.ModTime.IsZero() {
			v.Meta = append(v.Meta, [2]string{uiText("info_modified", nil, "Modified"), e.ModTime.Format("2006-01-02 15:04")})
		}
		v.Note = uiText("info_archive_hint", nil, "Inside an archive — Enter previews, F8 copies it out")
		return v
	case strings.HasPrefix(e.Path, "ssh://"):
		v.Meta = append(v.Meta, [2]string{uiText("info_type", nil, "Type"), kindLabel(e)})
		if !e.IsDir {
			v.Meta = append(v.Meta, [2]string{uiText("info_size", nil, "Size"), humanSize(e.Size)})
		}
		if !e.ModTime.IsZero() {
			v.Meta = append(v.Meta, [2]string{uiText("info_modified", nil, "Modified"), e.ModTime.Format("2006-01-02 15:04")})
		}
		v.Note = uiText("info_remote_hint", nil, "Remote item — Enter opens a full preview")
		return v
	}
	return localInfoView(e, m.cfg.ShowHidden, m.renderIcons)
}

// localInfoView reads what the info pane shows for a local item. It touches no model
// state, so it can run on any goroutine.
func localInfoView(e fs.Entry, showHidden, icons bool) infoView {
	v := infoView{Path: e.Path, Title: e.Name}
	v.Meta = append(v.Meta, [2]string{uiText("info_type", nil, "Type"), kindLabel(e)})
	info, err := os.Lstat(e.Path)
	if err != nil {
		v.Note = err.Error()
		return v
	}
	if !e.IsDir && fs.IsCloudOnly(info) {
		// Reading it would download it from the cloud just because the cursor passed by.
		v.Meta = append(v.Meta,
			[2]string{uiText("info_size", nil, "Size"), humanSize(info.Size())},
			[2]string{uiText("info_storage", nil, "Storage"), uiText("info_cloud_only", nil, "online-only")},
			[2]string{uiText("info_modified", nil, "Modified"), info.ModTime().Format("2006-01-02 15:04:05")})
		v.Note = uiText("info_cloud_note", nil, "Online-only file: not downloaded. Enter opens it (and downloads it).")
		return v
	}
	if !e.IsDir {
		size := humanSize(info.Size())
		if info.Size() >= 1024 {
			size += " (" + strconv.FormatInt(info.Size(), 10) + " B)"
		}
		v.Meta = append(v.Meta, [2]string{uiText("info_size", nil, "Size"), size})
	}
	v.Meta = append(v.Meta,
		[2]string{uiText("info_modified", nil, "Modified"), info.ModTime().Format("2006-01-02 15:04:05")},
		[2]string{uiText("info_mode", nil, "Mode"), info.Mode().String()},
	)
	if e.IsLink {
		if target, err := os.Readlink(e.Path); err == nil {
			v.Meta = append(v.Meta, [2]string{uiText("info_target", nil, "Target"), target})
		}
	}
	if !e.IsDir {
		// Opening a pipe waits for a writer, and reading a device can do anything.
		if st, err := os.Stat(e.Path); err == nil && !st.Mode().IsRegular() {
			v.Note = uiText("info_special_file", nil, "Special file: no content to show")
			return v
		}
	}
	if e.IsDir {
		entries, err := fs.ReadDir(e.Path, showHidden, fs.SortName, true)
		if err != nil {
			v.Note = err.Error()
			return v
		}
		dirs, files := 0, 0
		var total int64
		for _, c := range entries {
			if c.IsDir {
				dirs++
			} else {
				files++
				total += c.Size
			}
		}
		v.Meta = append(v.Meta, [2]string{uiText("info_contains", nil, "Contains"),
			uiText("info_contains_value", map[string]any{"Dirs": dirs, "Files": files, "Size": humanSize(total)},
				strconv.Itoa(dirs)+" folders, "+strconv.Itoa(files)+" files")})
		for _, c := range entries {
			name := c.Name
			if c.IsDir {
				name += "/"
			}
			icon := ""
			if icons {
				icon = iconForEntry(c.Name, c.IsDir) + " "
			}
			v.Body = append(v.Body, icon+safeName(name))
		}
		if len(entries) == 0 {
			v.Note = uiText("info_empty_folder", nil, "Empty folder")
		}
		return v
	}
	v.Body, v.text, v.Note = fileHead(e.Path)
	return v
}

// fileHead returns the first lines of a text file (highlighted, and as they are), or a note
// for binary/unreadable files.
func fileHead(path string) (shown, text []string, note string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err.Error()
	}
	defer f.Close()
	buf := make([]byte, infoMaxRead)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, nil, err.Error()
	}
	b := buf[:n]
	// A read that stopped mid-character is still text.
	for i := 0; i < 3 && len(b) > 0 && !utf8.Valid(b) && n == infoMaxRead; i++ {
		b = b[:len(b)-1]
	}
	b, ok := asText(b)
	if !ok {
		return nil, nil, uiText("info_binary", nil, "Binary file — Enter opens a full preview")
	}
	if len(b) == 0 {
		return nil, nil, uiText("preview_empty", nil, "(empty file)")
	}
	var lines []string
	for l := range strings.Lines(string(b)) {
		l = strings.TrimRight(l, "\r\n")
		lines = append(lines, sanitizeLine(strings.ReplaceAll(l, "\t", "    ")))
	}
	if hl := highlightLines(filepath.Base(path), lines, richDark.Load()); hl != nil {
		return hl, lines, ""
	}
	return lines, lines, ""
}

// kindLabel names what an entry is.
func kindLabel(e fs.Entry) string {
	switch {
	case e.IsLink && e.IsDir:
		return uiText("info_kind_link_dir", nil, "Folder link")
	case e.IsLink:
		return uiText("info_kind_link", nil, "File link")
	case e.IsDir:
		return uiText("info_kind_dir", nil, "Folder")
	}
	if ext := strings.TrimPrefix(filepath.Ext(e.Name), "."); ext != "" {
		return uiText("info_kind_file_ext", map[string]any{"Ext": strings.ToUpper(ext)}, strings.ToUpper(ext)+" file")
	}
	return uiText("info_kind_file", nil, "File")
}

// renderInfoPane draws the info pane in rect r with the same frame and height as a
// navigator, so panes line up regardless of their mode.
func (m model) renderInfoPane(r paneRect, focused bool) string {
	width := max(r.w, minPaneWidth)
	textW := max(1, width-4)
	v := m.infoCache
	e, ok := m.infoTarget()
	if ok && v.Path != e.Path {
		// Rendering without a preceding Update (e.g. the first frame): build directly.
		v = m.buildInfoView(e)
	}
	srcLabel := uiText("info_pane_title", map[string]any{"Pane": m.infoSourceIndex() + 1}, "Info")
	bodyRows := r.totalLines - paneChrome
	lines := []string{headerStyle.Render(ansi.Truncate(srcLabel, textW, "…"))}
	body := make([]string, 0, bodyRows)
	if !ok {
		body = append(body, mutedText(uiText("info_nothing", nil, "Nothing selected")))
	} else {
		title := safeName(v.Title)
		if m.renderIcons {
			title = iconForEntry(e.Name, e.IsDir) + " " + title
		}
		body = append(body, lipgloss.NewStyle().Bold(true).Foreground(colText).Render(ansi.Truncate(title, textW, "…")))
		labelW := 0
		for _, kv := range v.Meta {
			labelW = max(labelW, ansi.StringWidth(kv[0]))
		}
		for _, kv := range v.Meta {
			label := mutedText(kv[0] + strings.Repeat(" ", labelW-ansi.StringWidth(kv[0])))
			body = append(body, ansi.Truncate(label+"  "+safeLine(kv[1]), textW, "…"))
		}
		if len(v.Body) > 0 || v.Note != "" {
			body = append(body, lipgloss.NewStyle().Foreground(colBorderUnfocused).Render(strings.Repeat("─", textW)))
		}
		if v.Note != "" {
			body = append(body, mutedText(ansi.Truncate(safeLine(v.Note), textW, "…")))
		}
		scroll := min(max(m.infoScroll, 0), max(0, len(v.Body)-1))
		for _, l := range v.Body[scroll:] {
			if len(body) >= bodyRows {
				break
			}
			body = append(body, ansi.Truncate(l, textW, "…"))
		}
	}
	if len(body) > bodyRows {
		body = body[:bodyRows]
	}
	lines = append(lines, body...)
	for len(lines) < 1+bodyRows {
		lines = append(lines, "")
	}
	footer := uiText("info_pane_footer", nil, "peek · F11 pane manager")
	lines = append(lines, mutedText(ansi.Truncate(footer, textW, "…")))
	return drawBox(strings.Join(lines, "\n"), width, paneBox(focused, true))
}

// infoBorder is dashed so an info pane is distinguishable from a navigator at a glance.
var infoBorder = lipgloss.Border{
	Top: "╌", Bottom: "╌", Left: "┆", Right: "┆",
	TopLeft: "╭", TopRight: "╮", BottomLeft: "╰", BottomRight: "╯",
}

// infoReader builds local info views; tests replace it to simulate slow drives.
var infoReader = localInfoView
