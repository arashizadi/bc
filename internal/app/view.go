package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
	"github.com/guptarohit/asciigraph"
)

// View declares the terminal state for this frame. Terminal features that v1 toggled with
// program options/commands (alt screen, mouse, title, progress) are fields here.
func (m model) View() tea.View {
	if m.reuseFrame && m.rc != nil && m.rc.viewValid {
		return m.rc.view
	}
	v := m.buildView()
	if m.rc != nil {
		m.rc.view, m.rc.viewValid = v, true
	}
	return v
}

func (m model) buildView() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.BackgroundColor, v.ForegroundColor = m.screenColors()
	if m.enableMouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.WindowTitle = m.windowTitle()
	// Ask for press/release events so a bare Shift press can show the Shift key guide.
	v.KeyboardEnhancements.ReportEventTypes = true
	v.ReportFocus = true // long jobs notify only while the terminal is in the background
	if len(m.jobs) > 0 {
		v.ProgressBar = m.nativeProgressBar()
	}
	if m.termFocus && m.term != nil && !m.prompts.Active() {
		// Show the real cursor where the shell's cursor is (the terminal starts below the header).
		x, y := m.term.Cursor()
		v.Cursor = tea.NewCursor(x, y+1)
	}
	return v
}

// windowTitle names the focused pane's folder, so terminal tabs stay identifiable.
func (m model) windowTitle() string {
	p := m.active().Path
	switch {
	case p == myComputerPath:
		return "bc — " + uiText("my_computer", nil, "My Computer")
	case strings.HasPrefix(p, "ssh://"):
		if c, rp, ok := m.resolveSSHPanePath(p); ok {
			return "bc — " + sshTarget(c) + ":" + rp
		}
	}
	return "bc — " + filepath.Base(p)
}

// nativeProgressBar mirrors the running jobs on the terminal's own progress indicator
// (Windows Terminal, ConEmu, and other OSC 9;4 capable terminals).
func (m model) nativeProgressBar() *tea.ProgressBar {
	p, _, _ := m.aggregateProgress()
	paused := true
	for _, j := range m.jobs {
		paused = paused && j.gate.Paused()
	}
	switch {
	case paused:
		return tea.NewProgressBar(tea.ProgressBarWarning, progressPercent(p))
	case p.TotalBytes == 0 && p.TotalItems == 0:
		return tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	}
	return tea.NewProgressBar(tea.ProgressBarDefault, progressPercent(p))
}

func (m model) render() string {
	setUILanguage(m.cfg.Language)
	if m.width == 0 {
		return renderUI("starting", nil)
	}
	out := m.baseFrame()
	if m.blockingMode && len(m.jobs) > 0 {
		out = overlayCentered(out, m.renderBlockingModal())
	}
	if m.prompts.Active() {
		out = overlayCentered(out, m.renderPromptModal())
	}
	if m.helpVisible {
		out = overlayCentered(out, m.renderHelpOverlay())
	}
	return out + "\n" + m.renderFKeyBar()
}

// renderBase draws everything above the footer except overlays (dialogs are centered on it).
func (m model) renderBase() string {

	header, _ := m.renderHeader()
	panes := ""
	if m.termFocus && m.term != nil {
		panes = m.renderTerminal()
	} else {
		panes = m.renderPanes()
	}
	statusText := safeName(m.status)
	if m.jumpBuffer != "" && time.Now().Before(m.jumpUntil) {
		statusText = renderUI("jump_status", map[string]any{"Status": statusText, "Jump": safeName(m.jumpBuffer)})
	}
	status := statusStyle.Render(ansi.Truncate(statusText, max(1, m.width), "…"))

	// Every row is already clipped to the terminal width, so rows are simply stacked:
	// lipgloss.JoinVertical would re-measure all accumulated lines on each call.
	parts := []string{header, panes}
	if line := m.jobStatusLine(); line != "" {
		parts = append(parts, jobStyle.Render(ansi.Truncate(line, max(1, m.width-1), "…")))
	}
	parts = append(parts, status)
	if m.showMonitorBar {
		parts = append(parts, helpStyle.Render(ansi.Truncate(m.monitorBarText(), max(1, m.width), "…")))
	}
	if m.utilityVisible {
		panelText := renderUI("utility_panel", map[string]any{"Summary": m.utilitySummary()})
		panel := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorderUnfocused).
			Padding(0, 1).
			Render(panelText)
		if m.shadowsOn() {
			panel = withShadow(panel)
		}
		parts = append(parts, panel)
	}
	return strings.Join(parts, "\n")
}

// truncateLeft keeps the tail of s (the most specific part of a path) within w cells.
func truncateLeft(s string, w int) string {
	if over := cellWidth(s) - w; over > 0 {
		return ansi.TruncateLeft(s, over+1, "…")
	}
	return s
}

// paneRows is the number of entry rows that fit after all fixed and optional chrome rows.
func (m model) paneRows() int {
	chrome := 9
	if m.showMonitorBar {
		chrome++
	}
	if m.jobStatusLine() != "" {
		chrome++
	}
	if m.utilityVisible {
		chrome += 4
	}
	return max(3, m.height-chrome)
}

// renderBlockingModal shows the running operation prominently while blocking mode is on.
func (m model) renderBlockingModal() string {
	body := renderUI("blocking_modal", map[string]any{"Line": m.jobStatusLine(), "Current": safeName(m.jobs[0].progress.Current)})
	modal := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colWarning).
		Padding(1, 2).
		Width(max(40, min(m.width-8, 96)))
	return modal.Render(body)
}

func (m model) selectedEntryMetaForPane(p pane) string {
	if len(p.Entries) == 0 || p.Cursor < 0 || p.Cursor >= len(p.Entries) {
		return ""
	}
	e := p.Entries[p.Cursor]
	if strings.HasPrefix(e.Path, kubeScheme) && e.Name != ".." {
		return m.kubeEntryMeta(e)
	}
	kind := "file"
	if e.IsDir {
		kind = "dir"
	}
	ext := e.Ext
	if ext == "" && !e.IsDir {
		ext = "-"
	}
	size := "-"
	if !e.IsDir {
		size = humanSize(e.Size)
	} else if l := m.dirSizeLabel(e.Path); l != "" {
		size = l
	}
	mod := "-"
	if !e.ModTime.IsZero() {
		mod = e.ModTime.Local().Format(time.DateTime)
	}
	return kind + " | size:" + size + " | ext:" + ext + " | mod:" + mod
}

func (m model) renderGlobalHeaderMarks() string {
	parts := make([]string, 0, 3)
	if len(m.globalSelection) > 0 {
		parts = append(parts, lipgloss.NewStyle().Foreground(colWarning).Bold(true).Render("[GSEL]"))
	}
	if m.globalFilter != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colSuccess).Bold(true).Render("[GF:"+m.globalFilter+"]"))
	}
	if m.globalExtFilter != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colBorderFocused).Bold(true).Render("[GEXT:"+m.globalExtFilter+"]"))
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

func humanSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + "B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	u := 0
	for v >= 1024 && u < len(units)-1 {
		v /= 1024
		u++
	}
	if u == 0 {
		return strconv.FormatInt(n, 10) + units[u]
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + units[u]
}

func (m model) renderPane(p pane, focused bool, width, rows int) string {
	if width < 24 {
		width = 24
	}
	pathLine := safeName(filepath.Clean(p.Path))
	if p.Path == myComputerPath || strings.HasPrefix(p.Path, kubeScheme) || isArcPath(p.Path) {
		pathLine = safeName(displayPath(p.Path))
	}
	if p.Filter != "" || p.ExtFilter != "" {
		pathLine = renderUI("pane_path", map[string]any{
			"Path":   pathLine,
			"Filter": p.Filter,
			"Ext":    p.ExtFilter,
		})
	}
	// Text area inside the border and padding; every row is clipped to it so long
	// paths or names never wrap and both panes keep the same height.
	textW := max(1, width-4)
	if p.Filter == "" && p.ExtFilter == "" {
		pathLine, _ = breadcrumbLine(m.breadcrumbs(p.Path), textW)
	}
	lines := []string{headerStyle.Render(truncateLeft(pathLine, textW))}
	filteredIdx := make([]int, 0, len(p.Entries))
	jumpFilterActive := focused && m.jumpBuffer != "" && time.Now().Before(m.jumpUntil)
	if jumpFilterActive {
		pat := strings.ToLower(m.jumpBuffer)
		for i := range p.Entries {
			if strings.HasPrefix(strings.ToLower(p.Entries[i].Name), pat) {
				filteredIdx = append(filteredIdx, i)
			}
		}
	}
	if p.Error != "" {
		lines = append(lines, renderUI("pane_error", map[string]any{"Error": safeName(p.Error)}))
	} else if p.Loading && len(p.Entries) == 0 {
		lines = append(lines, renderUI("pane_loading", nil))
	} else if len(p.Entries) == 0 || (jumpFilterActive && len(filteredIdx) == 0) {
		lines = append(lines, renderUI("pane_empty", nil))
	} else {
		maxRows := rows
		entriesN := len(p.Entries)
		cursorPos := p.Cursor
		if jumpFilterActive {
			entriesN = len(filteredIdx)
			cursorPos = 0
			for j, idx := range filteredIdx {
				if idx == p.Cursor {
					cursorPos = j
					break
				}
			}
		}
		start := max(0, cursorPos-maxRows/2)
		end := min(entriesN, start+maxRows)
		for row := start; row < end; row++ {
			i := row
			if jumpFilterActive {
				i = filteredIdx[row]
			}
			e := p.Entries[i]
			name := safeName(e.Name)
			if e.IsDir {
				name = dirStyle.Render(name + "/")
			} else if e.CloudOnly {
				name += mutedText(" ☁")
			}
			icon := ""
			lineTpl := "entry_line_no_icon"
			if m.renderIcons {
				icon = iconForEntry(e.Name, e.IsDir)
				lineTpl = "entry_line"
				if m.queue.IsQueued(e.Path) {
					icon = queuedStyle.Render(icon)
				}
			}
			// Rows are assembled directly: running a template per row per frame was a
			// measurable share of frame time.
			line := name
			if lineTpl == "entry_line" {
				line = icon + " " + name
			}
			if _, ok := p.LocalSelection[e.Path]; ok {
				line = localSelStyle.Render(line)
			} else if _, ok := m.globalSelection[e.Path]; ok {
				line = globalSelStyle.Render(line)
			}
			if it, ok := m.kubeItems[e.Path]; ok && it.Status != "" {
				line = withRightStatus(line, it.Status, it.Warn, textW)
			} else if l := m.dirSizeLabel(e.Path); e.IsDir && l != "" {
				line = withRightStatus(line, l, false, textW)
			} else if g := m.gitMark(e.Path, e.IsDir); g != "" {
				line = withRightStatus(line, g, g == "U" || g == "D", textW)
			}
			if cellWidth(line) > textW {
				line = ansi.Truncate(line, textW, "…")
			}
			if i == p.Cursor && focused {
				line = cursorStyle.Render(line)
			}
			lines = append(lines, line)
		}
	}
	// Entry rows were clipped as they were built; clip the remaining header/message rows.
	for i := range min(2, len(lines)) {
		if cellWidth(lines[i]) > textW {
			lines[i] = ansi.Truncate(lines[i], textW, "…")
		}
	}
	for len(lines) < 1+rows {
		lines = append(lines, "")
	}

	meta := m.selectedEntryMetaForPane(p)
	if cellWidth(meta) > textW {
		meta = ansi.Truncate(meta, textW, "...")
	}
	metaLine := lipgloss.NewStyle().Foreground(colMuted).Render(meta)
	lines = append(lines, metaLine)

	// Lip Gloss v2 widths include border and padding, so width is the pane's total width.
	return drawBox(strings.Join(lines, "\n"), width, paneBox(focused, false))
}

func (m model) renderPromptModal() string {
	if m.prompts.Kind == "search" {
		return m.renderSearchModal()
	}
	if m.prompts.Kind == "monitors" {
		return m.renderMonitorModal()
	}
	if m.prompts.Kind == prompt.KindAIChat {
		return m.renderAIChatModal()
	}
	if m.prompts.Kind == prompt.KindWindows {
		return m.renderWindowManager()
	}
	if m.prompts.Kind == "file_preview" {
		return m.renderFilePreviewModal()
	}
	if m.prompts.Kind == prompt.KindJobs {
		return m.renderJobCenter()
	}
	if m.prompts.Kind == prompt.KindAIPlan {
		return m.renderPlanReview()
	}
	if m.prompts.Kind == prompt.KindHelp {
		text := m.helpText()
		if strings.Contains(strings.ToLower(m.prompts.Title), "keyboard") {
			text = m.keyboardDiagnosticsText()
		}
		w := m.dialogWidth()
		body := modalTitle(m.prompts.Title, w-6) + "\n\n" + text + "\n\n" + hintBar(renderUI("hint_default", nil), w-6)
		rendered := modalFrame(w).Render(body)
		if m.shadowsOn() {
			rendered = withShadow(rendered)
		}
		return rendered
	}
	return m.layoutDialog().view
}

func (m model) renderFilePreviewModal() string {
	modalWidth := max(68, min(m.width-8, 132))
	bodyW := m.previewBodyWidth()
	maxBodyRows := m.previewBodyRows()
	scroll := min(max(m.previewScroll, 0), max(0, len(m.previewLines)-1))
	end := min(len(m.previewLines), scroll+maxBodyRows)
	lines := make([]string, 0, maxBodyRows+8+len(m.previewMeta))
	lines = append(lines, strings.Split(modalTitle(m.prompts.Title, bodyW), "\n")...)
	lines = append(lines, mutedText(ansi.Truncate(displayPath(m.previewPath), bodyW, "…")), "")
	if len(m.previewLines) == 0 {
		lines = append(lines, mutedText(uiText("preview_empty", nil, "(empty file)")))
	} else if m.previewMode != previewPlain {
		// Rendered Markdown and pictures have no source line numbers.
		for i := scroll; i < end; i++ {
			lines = append(lines, ansi.Truncate(m.previewLines[i], bodyW, "…"))
		}
	} else {
		// A line-number gutter makes long files easier to follow while scrolling.
		gw := len(strconv.Itoa(len(m.previewLines)))
		gutter := lipgloss.NewStyle().Foreground(colMuted)
		for i := scroll; i < end; i++ {
			num := gutter.Render(fmt.Sprintf("%*d │ ", gw, i+1))
			lines = append(lines, num+ansi.Truncate(m.previewLines[i], max(1, bodyW-gw-3), "…"))
		}
	}
	if len(m.previewLines) > maxBodyRows {
		pos := uiText("preview_position", map[string]any{"From": scroll + 1, "To": end, "Total": len(m.previewLines)},
			fmt.Sprintf("lines %d–%d of %d", scroll+1, end, len(m.previewLines)))
		lines = append(lines, lipgloss.PlaceHorizontal(bodyW, lipgloss.Right, mutedText(pos)))
	}
	if len(m.previewMeta) > 0 {
		lines = append(lines, "", lipgloss.NewStyle().Bold(true).Foreground(colAccent).Render(uiText("preview_info_title", nil, "File Info")))
		for _, meta := range m.previewMeta {
			k, v, ok := strings.Cut(meta, ": ")
			if ok {
				meta = mutedText(k+":") + " " + v
			}
			lines = append(lines, ansi.Truncate(meta, bodyW, "…"))
		}
	}
	hint := uiText("hint_preview", nil, "Enter: open read-only  Shift+Enter: open writable  Up/Down/PgUp/PgDn/Home/End: scroll  Esc: close")
	if m.previewIsText() {
		hint = uiText("hint_preview_text", nil, "↑↓ PgUp PgDn: scroll  Enter: close  Esc: close")
	}
	if m.previewRendered != nil {
		key := "hint_preview_markdown_source"
		if m.previewMode != previewMarkdown {
			key = "hint_preview_markdown_rendered"
		}
		hint = uiText(key, nil, "Tab: source") + "  " + hint
	}
	lines = append(lines, "", hintBar(hint, bodyW))
	rendered := modalFrame(modalWidth).Render(strings.Join(lines, "\n"))
	if m.shadowsOn() {
		rendered = withShadow(rendered)
	}
	return rendered
}

func (m model) renderHelpOverlay() string {
	topics := m.filteredHelpTopics()
	sel := max(m.helpSelected, 0)
	if len(topics) == 0 {
		sel = 0
	}
	if sel >= len(topics) && len(topics) > 0 {
		sel = len(topics) - 1
	}
	leftW := max(24, min(40, m.width/3))
	rightW := max(40, min(88, m.width-18-leftW))
	query := m.renderInputWithSelection(m.helpQuery, m.helpCursor, m.helpSelAnchor)
	list := make([]string, 0, max(1, len(topics)))
	if len(topics) == 0 {
		list = append(list, uiText("help_no_topics", nil, "(no help topics matched)"))
	} else {
		for i, t := range topics {
			prefix := "  "
			if i == sel {
				prefix = "> "
			}
			list = append(list, ansi.Truncate(prefix+t.Title, leftW-2, "..."))
		}
	}
	preview := ""
	if len(topics) > 0 {
		preview = topics[sel].Content
	}
	bodyLeft := uiText("help_search_label", nil, "Search:") + " " + query + "\n\n" + strings.Join(list, "\n")
	left := sectionFrame(leftW).Render(bodyLeft)
	right := sectionFrame(rightW).Render(preview)
	grid := joinH(left, "  ", right)
	modal := modalFrame(max(74, min(m.width-6, leftW+rightW+10)))
	rendered := modal.Render(uiText("help_title", nil, "Help") + "\n\n" + grid + "\n\n" + uiText("help_hint", nil, "Type: search  Up/Down: select topic  Esc/F1: close"))
	if m.shadowsOn() {
		rendered = withShadow(rendered)
	}
	return rendered
}

func (m model) renderMonitorModal() string {
	bodyLines := m.monitorBodyCache
	fresh := len(bodyLines) == 0 || m.monitorCacheW != m.width || m.monitorCacheH != m.height || m.monitorDirty
	if fresh {
		bodyLines = m.monitorBodyLines()
	}
	key := fmt.Sprint(themeGen, m.width, m.height, m.monitorScroll, m.monitorVersion, m.shadowsOn())
	if !fresh && m.rc != nil && m.rc.monKey == key {
		return m.rc.monView
	}
	out := m.renderMonitorFrame(bodyLines)
	if !fresh && m.rc != nil {
		m.rc.monKey, m.rc.monView = key, out
	}
	return out
}

func (m model) renderMonitorFrame(bodyLines []string) string {
	vh := m.monitorViewportRows()
	scroll := m.monitorScroll
	maxScroll := max(len(bodyLines)-vh, 0)
	if scroll < 0 {
		scroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := min(len(bodyLines), scroll+vh)
	visible := bodyLines[scroll:end]
	scrollInfo := renderUI("monitor_scroll", map[string]any{"From": scroll + 1, "To": end, "Total": len(bodyLines)})
	body := strings.Join(visible, "\n") + "\n\n" + scrollInfo
	modal := modalFrame(max(72, min(m.width-4, 132)))
	rendered := modal.Render(renderUI("prompt_with_hint", map[string]any{
		"Body": body,
		"Hint": renderUI("hint_monitor_modal", nil),
	}))
	if m.shadowsOn() {
		rendered = withShadow(rendered)
	}
	return rendered
}

func (m model) monitorBodyLines() []string {
	contentW := max(70, min(m.width-6, 124))
	colW := max(28, (contentW-6)/2)
	graphW := max(20, colW-12)
	cpu := m.monitorCPU
	mem := m.monitorMem
	netRx := m.monitorNetRxKB
	netTx := m.monitorNetTxKB
	diskR := m.monitorDiskRKB
	diskW := m.monitorDiskWKB
	if len(cpu) == 0 {
		cpu = []float64{0}
	}
	if len(mem) == 0 {
		mem = []float64{0}
	}
	if len(netRx) == 0 {
		netRx = []float64{0}
	}
	if len(netTx) == 0 {
		netTx = []float64{0}
	}
	if len(diskR) == 0 {
		diskR = []float64{0}
	}
	if len(diskW) == 0 {
		diskW = []float64{0}
	}
	cpuGraph := colorLines(
		asciigraph.Plot(cpu, asciigraph.Height(4), asciigraph.Width(graphW), asciigraph.Caption("")),
		lipgloss.NewStyle().Foreground(colSeries[0]),
	)
	memGraph := colorLines(
		asciigraph.Plot(mem, asciigraph.Height(4), asciigraph.Width(graphW), asciigraph.Caption("")),
		lipgloss.NewStyle().Foreground(colAccent),
	)
	netLegend := lipgloss.NewStyle().Bold(true).Render("Rx/Tx ") +
		lipgloss.NewStyle().Foreground(colSeries[0]).Render("Rx "+formatRateKBs(latestPoint(netRx))) +
		" / " +
		lipgloss.NewStyle().Foreground(colSeries[1]).Render("Tx "+formatRateKBs(latestPoint(netTx)))
	netTxPlot := disambiguateSeries(netTx, netRx)
	netGraph := asciigraph.PlotMany(
		[][]float64{netRx, netTxPlot},
		asciigraph.Height(4),
		asciigraph.Width(graphW),
		asciigraph.Caption(""),
		asciigraph.SeriesColors(
			asciigraph.AnsiColor(2),
			asciigraph.AnsiColor(3),
		),
	)
	netRow := netLegend + "\n" + netGraph
	diskLegend := lipgloss.NewStyle().Bold(true).Render("Read/Write ") +
		lipgloss.NewStyle().Foreground(colSeries[2]).Render("Read "+formatRateKBs(latestPoint(diskR))) +
		" / " +
		lipgloss.NewStyle().Foreground(colSeries[3]).Render("Write "+formatRateKBs(latestPoint(diskW)))
	diskWPlot := disambiguateSeries(diskW, diskR)
	diskRWGraph := asciigraph.PlotMany(
		[][]float64{diskR, diskWPlot},
		asciigraph.Height(4),
		asciigraph.Width(graphW),
		asciigraph.Caption(""),
		asciigraph.SeriesColors(
			asciigraph.AnsiColor(4),
			asciigraph.AnsiColor(5),
		),
	)
	diskRow := diskLegend + "\n" + diskRWGraph
	ifaceGraphs := m.renderNetworkInterfaceGraphs(contentW)
	diskUsageGraph := m.renderDiskUsageGraph(graphW)
	cpuSection := monitorSection("CPU Usage %", cpuGraph, []string{
		fmt.Sprintf("Current %.2f%%  Avg %.2f%%  Peak %.2f%%", latestPoint(cpu), seriesAvg(cpu), seriesMax(cpu)),
		fmt.Sprintf("Cores %d  Goroutines %d", max(1, m.monitorNumCPU), m.monitorGoroutine),
	}, colW)
	memSection := monitorSection("System Memory MB", memGraph, []string{
		fmt.Sprintf("Used %.0f MB of %d MB (%.1f%%)  Peak %.0f MB", latestPoint(mem), m.monitorMemTotalMB, m.monitorMemPct, seriesMax(mem)),
		fmt.Sprintf("bc heap %d MB", m.monitorAllocMB),
	}, colW)
	netSection := monitorSection("Network Rx/Tx", netRow, []string{
		fmt.Sprintf("Rx Avg %s  Tx Avg %s", formatRateKBs(seriesAvg(netRx)), formatRateKBs(seriesAvg(netTx))),
	}, colW)
	diskRWSection := monitorSection("Disk Read/Write", diskRow, []string{
		fmt.Sprintf("Read Avg %s  Write Avg %s", formatRateKBs(seriesAvg(diskR)), formatRateKBs(seriesAvg(diskW))),
	}, colW)
	diskUsageSection := monitorSection("Disk Usage", diskUsageGraph, []string{
		fmt.Sprintf("Drives %d", len(m.monitorDisks)),
	}, colW)
	connSection := m.renderConnectionResourceSection(colW)
	leftCol := padBlock(cpuSection+"\n\n"+memSection+"\n\n"+netSection, colW)
	rightBody := diskRWSection + "\n\n" + diskUsageSection + "\n\n" + connSection
	if gpu := m.renderGPUSection(colW); gpu != "" {
		rightBody += "\n\n" + gpu
	}
	rightCol := padBlock(rightBody, colW)
	graphGrid := joinH(leftCol, "  ", rightCol)
	body := graphGrid + "\n\n" + ifaceGraphs
	return strings.Split(body, "\n")
}

func latestPoint(series []float64) float64 {
	if len(series) == 0 {
		return 0
	}
	return series[len(series)-1]
}

func formatRateKBs(v float64) string {
	units := []string{"KB/s", "MB/s", "GB/s", "TB/s"}
	value := v
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	return fmt.Sprintf("%.2f %s", value, units[unit])
}

func disambiguateSeries(primary []float64, other []float64) []float64 {
	if len(primary) == 0 {
		return primary
	}
	out := make([]float64, len(primary))
	copy(out, primary)
	maxV := 0.0
	for _, v := range primary {
		if v > maxV {
			maxV = v
		}
	}
	eps := 0.01
	if alt := maxV * 0.005; alt > eps {
		eps = alt
	}
	for i := 0; i < len(out) && i < len(other); i++ {
		if absFloat(out[i]-other[i]) < 1e-9 {
			out[i] += eps
		}
	}
	return out
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func seriesAvg(series []float64) float64 {
	if len(series) == 0 {
		return 0
	}
	total := 0.0
	for _, v := range series {
		total += v
	}
	return total / float64(len(series))
}

func seriesMax(series []float64) float64 {
	if len(series) == 0 {
		return 0
	}
	m := series[0]
	for _, v := range series[1:] {
		if v > m {
			m = v
		}
	}
	return m
}

func monitorSection(title, body string, extra []string, width int) string {
	lines := []string{
		lipgloss.NewStyle().Bold(true).Render(title),
		body,
	}
	if len(extra) > 0 {
		lines = append(lines, extra...)
	}
	return sectionFrame(max(24, width)).Render(strings.Join(lines, "\n"))
}

func (m model) renderNetworkInterfaceGraphs(width int) string {
	if len(m.monitorNetStats) == 0 {
		return "Network Interfaces\n(none)"
	}
	lines := []string{"Network Interfaces"}
	cards := make([]string, 0, len(m.monitorNetStats))
	tileW := min(max(30, (width-2)/2), width)
	graphW := max(16, tileW-12)
	for i, n := range m.monitorNetStats {
		if !n.Up {
			continue
		}
		series := m.monitorNetIface[n.Name]
		if len(series) == 0 {
			continue
		}
		col := colPalette[i%len(colPalette)]
		ifaceName := ansi.Truncate(n.Name, max(8, tileW-18), "...")
		graph := lipgloss.NewStyle().
			Foreground(col).
			Render(asciigraph.Plot(series, asciigraph.Height(3), asciigraph.Width(graphW), asciigraph.Caption("")))
		card := monitorSection(
			"Network "+ifaceName,
			graph,
			[]string{
				lipgloss.NewStyle().Foreground(col).Render("Current " + formatRateKBs(latestPoint(series))),
				fmt.Sprintf("IPv4 %s", oneLineOrDash(n.IPv4)),
				fmt.Sprintf("IPv6 %s", oneLineOrDash(n.IPv6)),
				fmt.Sprintf("MTU %d", n.MTU),
				fmt.Sprintf("RxPkts %d  TxPkts %d", n.RxPackets, n.TxPackets),
			},
			tileW,
		)
		cards = append(cards, lipgloss.NewStyle().Width(tileW).Render(card))
	}
	if len(cards) == 0 {
		return "Network Interfaces\n(no samples yet)"
	}
	for i := 0; i < len(cards); i += 2 {
		if i+1 < len(cards) {
			lines = append(lines, joinH(cards[i], "  ", cards[i+1]))
		} else {
			lines = append(lines, cards[i])
		}
	}
	return strings.Join(lines, "\n\n")
}

func (m model) renderConnectionResourceSection(width int) string {
	if len(m.monitorConnStats) == 0 {
		return monitorSection("Connections", "(none)", []string{"No saved/reachable connections sampled"}, width)
	}
	maxN := min(len(m.monitorConnStats), 6)
	lines := make([]string, 0, maxN*3)
	for i := range maxN {
		c := m.monitorConnStats[i]
		state := "down"
		lat := "-"
		if c.Up {
			state = "up"
			lat = fmt.Sprintf("%.2f ms", c.LatencyMS)
		}
		k8s := "n/a"
		if c.K8sAPIUp {
			k8s = "reachable"
		}
		lines = append(lines,
			fmt.Sprintf("%s [%s] %s", c.Name, state, lat),
			fmt.Sprintf("addr %s  k8s-api %s", c.Addr, k8s),
			fmt.Sprintf("ipv4 %s  ipv6 %s", oneLineOrDash(c.IPv4), oneLineOrDash(c.IPv6)),
		)
		if mt := c.Metrics; mt != nil {
			memUsed := 0.0
			if mt.MemTotalKB > 0 {
				memUsed = float64(mt.MemTotalKB-mt.MemAvailKB) * 100 / float64(mt.MemTotalKB)
			}
			disk := "-"
			if mt.DiskTotal > 0 {
				disk = fmt.Sprintf("%s free of %s", humanSize(int64(mt.DiskFree)), humanSize(int64(mt.DiskTotal)))
			}
			lines = append(lines,
				fmt.Sprintf("load %.2f %.2f %.2f on %d cpu  mem %.0f%% of %s", mt.Load1, mt.Load5, mt.Load15, mt.CPUs, memUsed, humanSize(int64(mt.MemTotalKB)*1024)),
				fmt.Sprintf("disk %s  up %s", disk, (time.Duration(mt.UptimeSecs)*time.Second).String()),
			)
		}
	}
	return monitorSection("Connection Resources", strings.Join(lines, "\n"), []string{
		"Load/memory/disk shown for hosts with an open SSH session",
	}, width)
}

func oneLineOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func (m model) renderDiskUsageGraph(width int) string {
	if len(m.monitorDisks) == 0 {
		return "Disk Usage\n(no disks)"
	}
	barW := max(8, width-30)
	lines := []string{"Disk Usage (per drive)"}
	for i, d := range m.monitorDisks {
		usedPct := d.UsedPct / 100.0
		if usedPct < 0 {
			usedPct = 0
		}
		if usedPct > 1 {
			usedPct = 1
		}
		usedN := min(int(usedPct*float64(barW)), barW)
		freeN := barW - usedN
		col := colPalette[i%len(colPalette)]
		used := lipgloss.NewStyle().Foreground(col).Render(strings.Repeat("█", usedN))
		free := lipgloss.NewStyle().Foreground(colMuted).Render(strings.Repeat("░", freeN))
		label := d.Mount
		if len(label) > 10 {
			label = label[:10]
		}
		lines = append(lines, fmt.Sprintf("%-10s %s%s  %.1f%% used  %dMB free", label, used, free, d.UsedPct, d.FreeMB))
	}
	return strings.Join(lines, "\n")
}

func (m model) renderSearchModal() string {
	focusMark := func(i int) string {
		if m.searchFocus == i {
			return ">"
		}
		return " "
	}
	query := m.searchQuery
	if m.searchFocus == 0 {
		query = m.renderInputWithSelection(m.searchQuery, m.searchQueryCur, m.searchQuerySel)
	}
	replace := m.searchReplace
	if m.searchFocus == 1 {
		replace = m.renderInputWithSelection(m.searchReplace, m.searchReplaceCur, m.searchReplaceSel)
	}
	mode := renderUI("search_mode_find", nil)
	if m.searchMode {
		mode = renderUI("search_mode_replace", nil)
	}
	modalWidth := max(64, min(m.width-8, 118))
	contentWidth := max(20, modalWidth-8)
	lines := make([]string, 0, 24)
	lines = append(lines, renderUI("search_header", map[string]any{"Mode": mode, "Names": m.searchByName, "Regex": m.searchRegex, "Case": m.searchCase}))
	lines = append(lines, ansi.Truncate(renderUI("search_input", map[string]any{"Prefix": focusMark(0), "Label": renderUI("search_label_find", nil), "Value": query}), contentWidth, "..."))
	lines = append(lines, ansi.Truncate(renderUI("search_input", map[string]any{"Prefix": focusMark(1), "Label": renderUI("search_label_replace", nil), "Value": replace}), contentWidth, "..."))
	lines = append(lines, renderUI("search_count", map[string]any{"Count": len(m.searchResults)}))
	lines = append(lines, "")
	maxList := max(5, min(10, m.height/4))
	if plan := m.replacePlan; plan != nil {
		lines = append(lines, renderUI("search_plan_title", map[string]any{"Matches": plan.total, "Files": len(plan.files), "Partial": plan.partial}))
		for _, smp := range plan.samples {
			lines = append(lines, "  "+ansi.Truncate(safeName(smp), contentWidth-2, "…"))
		}
		if more := plan.total - len(plan.samples); more > 0 {
			lines = append(lines, "  "+renderUI("search_plan_more", map[string]any{"Count": more}))
		}
		lines = append(lines, "", renderUI("search_plan_hint", nil))
		modal := modalFrame(modalWidth)
		rendered := modal.Render(renderUI("prompt_with_hint", map[string]any{
			"Body": strings.Join(lines, "\n"),
			"Hint": renderUI("hint_search", nil),
		}))
		if m.shadowsOn() {
			rendered = withShadow(rendered)
		}
		return rendered
	}
	start := max(0, m.searchSelected-maxList/2)
	end := min(len(m.searchResults), start+maxList)
	if end-start < maxList {
		start = max(0, end-maxList)
	}
	for i := start; i < end; i++ {
		h := m.searchResults[i]
		prefix := "  "
		if i == m.searchSelected {
			prefix = ">"
		}
		lineTpl := "search_result_line"
		if m.searchByName {
			lineTpl = "search_result_name_line"
		}
		lines = append(lines, ansi.Truncate(renderUI(lineTpl, map[string]any{
			"Dir":    h.IsDir,
			"Prefix": prefix,
			"Path":   safeName(h.Path),
			"Line":   h.Line,
			"Col":    h.Col,
		}), contentWidth, "..."))
	}
	if len(m.searchResults) == 0 {
		lines = append(lines, renderUI("search_no_results", nil))
	}
	lines = append(lines, "")
	lines = append(lines, renderUI("search_preview_title", nil))
	preview := safeName(m.searchPreview)
	if preview == "" {
		preview = renderUI("search_preview_empty", nil)
	}
	lines = append(lines, ansi.Truncate(preview, contentWidth, "..."))

	modal := modalFrame(modalWidth)
	rendered := modal.Render(renderUI("prompt_with_hint", map[string]any{
		"Body": strings.Join(lines, "\n"),
		"Hint": renderUI("hint_search", nil),
	}))
	if m.shadowsOn() {
		rendered = withShadow(rendered)
	}
	return rendered
}

func (m model) caretGlyph() string {
	switch m.caretStyle {
	case "block":
		return "█"
	case "underline":
		return "_"
	case "none":
		return ""
	default:
		return "|"
	}
}

func (m model) promptInputWithCaret() string {
	if m.promptSecret {
		// Secret input is masked and never shows the selection or content.
		return strings.Repeat("•", len([]rune(m.prompts.Input))) + m.caretGlyph()
	}
	return m.renderInputWithSelection(m.prompts.Input, m.prompts.Cursor, m.promptSelAnchor)
}

func (m model) renderInputWithSelection(value string, cursor, anchor int) string {
	g := m.caretGlyph()
	r := []rune(value)
	c := min(max(cursor, 0), len(r))
	selStart, selEnd, hasSel := selectionRange(value, c, anchor)
	highlight := lipgloss.NewStyle().Reverse(true)
	var b strings.Builder
	for i := 0; i <= len(r); i++ {
		if g != "" && i == c {
			b.WriteString(g)
		}
		if i == len(r) {
			break
		}
		ch := string(r[i])
		if hasSel && i >= selStart && i < selEnd {
			ch = highlight.Render(ch)
		}
		b.WriteString(ch)
	}
	return b.String()
}

func overlayCentered(background, foreground string) string {
	bgLines := strings.Split(background, "\n")
	fgLines := strings.Split(foreground, "\n")
	bgH := len(bgLines)
	fgH := len(fgLines)
	if bgH == 0 || fgH == 0 {
		return background
	}
	// Measure every line once.
	bgWs := make([]int, bgH)
	bgW := 0
	for i, l := range bgLines {
		bgWs[i] = cellWidth(l)
		bgW = max(bgW, bgWs[i])
	}
	fgWs := make([]int, fgH)
	fgW := 0
	for i, l := range fgLines {
		fgWs[i] = cellWidth(l)
		fgW = max(fgW, fgWs[i])
	}
	canvasW := max(bgW, fgW+2)
	canvasH := max(bgH, fgH+2)

	// Normalize the background into a full canvas so the modal never gets clipped.
	canvas := make([]string, canvasH)
	for i := range canvasH {
		switch {
		case i >= bgH:
			canvas[i] = strings.Repeat(" ", canvasW)
		case bgWs[i] < canvasW:
			canvas[i] = bgLines[i] + strings.Repeat(" ", canvasW-bgWs[i])
		default:
			canvas[i] = bgLines[i]
		}
	}

	rowStart := (canvasH - fgH) / 2
	colStart := (canvasW - fgW) / 2
	for i := 0; i < fgH && rowStart+i < canvasH; i++ {
		line := canvas[rowStart+i]
		end := colStart + fgWs[i]
		var b strings.Builder
		b.WriteString(cutCells(line, 0, colStart))
		b.WriteString(fgLines[i])
		if end < canvasW {
			b.WriteString(cutCells(line, end, canvasW))
		}
		canvas[rowStart+i] = b.String()
	}
	return strings.Join(canvas, "\n")
}

func withShadow(content string) string {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 {
		return content
	}
	maxW := 0
	for _, l := range lines {
		if w := cellWidth(l); w > maxW {
			maxW = w
		}
	}
	hi := lipgloss.NewStyle().Foreground(colShadowHi).Render("▘")
	hiEdge := lipgloss.NewStyle().Foreground(colShadowEdge).Render("▏")
	depthEdge := lipgloss.NewStyle().Foreground(colShadowDepth).Render("▕")
	depthFill := lipgloss.NewStyle().Foreground(colShadowDepth).Render("▄")

	out := make([]string, 0, len(lines)+3)
	// subtle highlight on top-left for raised 3D effect
	out = append(out, " "+hi+strings.Repeat(" ", maxW))
	for _, l := range lines {
		padded := l + strings.Repeat(" ", max(0, maxW-cellWidth(l)))
		out = append(out, hiEdge+padded+depthEdge)
	}
	// depth on bottom/right
	out = append(out, " "+strings.Repeat(depthFill, maxW+1))
	out = append(out, "  "+strings.Repeat(depthFill, maxW))
	return strings.Join(out, "\n")
}

// renderGPUSection shows per-GPU utilization, memory, temperature, and power (RFC K3).
func (m model) renderGPUSection(width int) string {
	if len(m.monitorGPU) == 0 {
		return ""
	}
	barW := max(8, width-24)
	lines := make([]string, 0, len(m.monitorGPU)*3)
	for i, g := range m.monitorGPU {
		filled := min(barW, int(g.UtilPct/100*float64(barW)))
		bar := lipgloss.NewStyle().Foreground(colPalette[i%len(colPalette)]).Render(strings.Repeat("█", filled)) +
			lipgloss.NewStyle().Foreground(colMuted).Render(strings.Repeat("░", barW-filled))
		lines = append(lines,
			ansi.Truncate(g.Name, width-4, "…"),
			fmt.Sprintf("%s %3.0f%%", bar, g.UtilPct),
			fmt.Sprintf("mem %.0f/%.0f MB  %.0f°C  %.1f W", g.MemUsedMB, g.MemTotalMB, g.TempC, g.PowerW),
		)
	}
	return monitorSection("GPU", strings.Join(lines, "\n"), nil, width)
}

// ansiTruncatePad fits a styled line to exactly w cells.
func ansiTruncatePad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}
