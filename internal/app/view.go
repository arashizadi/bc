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
	out := fitHeight(m.baseFrame(), m.height-1)
	shadow := m.shadowsOn()
	if m.blockingMode && len(m.jobs) > 0 {
		out = overlayDialog(out, m.renderBlockingModal(), shadow)
	}
	if m.prompts.Active() {
		out = overlayDialog(out, m.renderPromptModal(), shadow)
	}
	if m.helpVisible {
		out = overlayDialog(out, m.renderHelpOverlay(), shadow)
	}
	return out + "\n" + m.renderFKeyBar()
}

// fitHeight makes s exactly h lines, so the function keys always sit on the last screen row
// (where clicks look for them) and the terminal never scrolls.
func fitHeight(s string, h int) string {
	n := strings.Count(s, "\n") + 1
	if n < h {
		return s + strings.Repeat("\n", h-n)
	}
	for ; n > max(1, h); n-- {
		s = s[:strings.LastIndexByte(s, '\n')]
	}
	return s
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
	chrome := paneChrome + 3 // header, status, and function keys
	if m.showMonitorBar {
		chrome++
	}
	if m.jobStatusLine() != "" {
		chrome++
	}
	if m.utilityVisible {
		chrome += 3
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
		w := m.dialogWidth()
		hint := splitLines(hintBar(uiText("hint_close", nil, "Esc: close"), w-6))
		lines := splitLines(modalTitle(m.prompts.Title, w-6))
		body := splitLines(m.keyboardDiagnosticsText(w - 6))
		if room := m.dialogRoom(len(lines)+len(hint)+1, len(body)); len(body) > room {
			body = body[:room]
		}
		lines = append(append(append(lines, body...), ""), hint...)
		return m.dialogFrame(w).Render(strings.Join(lines, "\n"))
	}
	return m.layoutDialog().view
}

func (m model) renderMonitorModal() string {
	bodyLines := m.monitorBodyCache
	fresh := len(bodyLines) == 0 || m.monitorCacheW != m.width || m.monitorCacheH != m.height || m.monitorDirty
	if fresh {
		bodyLines = m.monitorBodyLines()
	}
	key := fmt.Sprint(themeGen, m.width, m.height, m.monitorScroll, m.monitorVersion)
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
	w := m.monitorWidth()
	lines := splitLines(modalTitle(uiText("monitor_title", nil, "System monitor"), w-6))
	lines = append(append(lines, visible...), "")
	hint := splitLines(hintBar(renderUI("hint_monitor_modal", nil), w-6))
	pos := mutedText(renderUI("monitor_scroll", map[string]any{"From": scroll + 1, "To": end, "Total": len(bodyLines)}))
	lines[0] = rightText(lines[0], pos, w-6)
	return m.dialogFrame(w).Render(strings.Join(append(lines, hint...), "\n"))
}

// monitorWidth is the width of the monitor window.
func (m model) monitorWidth() int { return m.modalWidth(40, 4, 132) }

func (m model) monitorBodyLines() []string {
	contentW := m.monitorWidth() - 6
	twoCols := contentW >= 70
	colW := contentW
	if twoCols {
		colW = (contentW - 2) / 2
	}
	graphW := max(12, colW-14)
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
	leftBody := cpuSection + "\n" + memSection + "\n" + netSection
	rightBody := diskRWSection + "\n" + diskUsageSection + "\n" + connSection
	if gpu := m.renderGPUSection(colW); gpu != "" {
		rightBody += "\n" + gpu
	}
	body := leftBody + "\n" + rightBody
	if twoCols {
		body = joinH(padBlock(leftBody, colW), "  ", padBlock(rightBody, colW))
	}
	body += "\n\n" + ifaceGraphs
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
	return sectionFrame(width).Render(truncateLines(strings.Join(lines, "\n"), width-4))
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
		return mutedText(uiText("monitor_no_disks", nil, "(no disks sampled yet)"))
	}
	barW := max(8, width-30)
	lines := make([]string, 0, len(m.monitorDisks))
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
