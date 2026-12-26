package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// The job center (Alt+O): several operations run at once (parallel_jobs, default 2), each
// with its own progress, throughput, time left, pause and cancel. Operations whose paths
// overlap never run at the same time: a later one waits for the earlier one, so "copy A
// to B" followed by "move B to C" still happens in order.

// jobByID returns the running job with id, or nil.
func (m *model) jobByID(id int) *opJob {
	for _, j := range m.jobs {
		if j.id == id {
			return j
		}
	}
	return nil
}

// jobPaths returns the paths a set of tasks writes (creates, replaces or removes) and
// every path it touches.
func jobPaths(tasks []ops.Task) (writes, touches []string) {
	for _, t := range tasks {
		srcs := make([]string, 0, len(t.Sources))
		for _, s := range t.Sources {
			srcs = append(srcs, jobPathKey(s))
		}
		target := jobPathKey(t.Target)
		switch t.Type {
		case ops.TaskMove, ops.TaskRename:
			writes = append(writes, srcs...)
			writes = append(writes, target)
		case ops.TaskDelete, ops.TaskTrash:
			writes = append(writes, srcs...)
		default: // copy, extract, zip
			writes = append(writes, target)
		}
		touches = append(touches, srcs...)
		if target != "" {
			touches = append(touches, target)
		}
	}
	return writes, touches
}

// jobPathKey normalizes a path for overlap checks: an item inside an archive counts as
// the archive file.
func jobPathKey(p string) string {
	if a, _, ok := parseArcPath(p); ok {
		return a
	}
	return p
}

// pathsOverlap reports whether a and b are the same item or one contains the other.
func pathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	fold := runtime.GOOS == "windows" && !strings.Contains(a, "://")
	eq := func(x, y string) bool {
		if fold {
			return strings.EqualFold(x, y)
		}
		return x == y
	}
	inside := func(child, parent string) bool {
		parent = strings.TrimRight(parent, `/\`)
		if len(child) <= len(parent) || !eq(child[:len(parent)], parent) {
			return false
		}
		c := child[len(parent)]
		return c == '/' || c == '\\'
	}
	a, b = strings.TrimRight(a, `/\`), strings.TrimRight(b, `/\`)
	if a == "" || b == "" {
		return true // a root contains everything
	}
	return eq(a, b) || inside(a, b) || inside(b, a)
}

func anyOverlap(xs, ys []string) bool {
	for _, x := range xs {
		for _, y := range ys {
			if pathsOverlap(x, y) {
				return true
			}
		}
	}
	return false
}

// jobsConflict reports whether two operations must not run at the same time.
func jobsConflict(a, b []ops.Task) bool {
	aw, at := jobPaths(a)
	bw, bt := jobPaths(b)
	return anyOverlap(aw, bt) || anyOverlap(bw, at)
}

// canStartJob reports whether pj may start now. Only the first `before` backlog entries
// count as ahead of it: an operation never overtakes an earlier one it depends on.
func (m *model) canStartJob(pj pendingJob, before int) bool {
	if m.allOpsPaused || len(m.jobs) >= m.cfg.MaxParallelJobs() {
		return false
	}
	for _, j := range m.jobs {
		if jobsConflict(j.tasks, pj.tasks) {
			return false
		}
	}
	for i := 0; i < before && i < len(m.jobBacklog); i++ {
		if jobsConflict(m.jobBacklog[i].tasks, pj.tasks) {
			return false
		}
	}
	return true
}

// pumpBacklog starts queued operations that may run now.
func (m *model) pumpBacklog() {
	if m.backlogHeld || m.allOpsPaused {
		return
	}
	for i := 0; i < len(m.jobBacklog) && len(m.jobs) < m.cfg.MaxParallelJobs(); {
		if pj := m.jobBacklog[i]; m.canStartJob(pj, i) {
			m.jobBacklog = append(m.jobBacklog[:i], m.jobBacklog[i+1:]...)
			m.launchJob(pj)
			continue
		}
		i++
	}
}

// observe records a progress report and updates the smoothed throughput.
func (j *opJob) observe(p ops.Progress, now time.Time) {
	done := p.DoneBytes
	if p.TotalBytes == 0 {
		done = int64(p.DoneItems)
	}
	switch {
	case j.rateAt.IsZero() || done < j.rateDone:
		j.rateAt, j.rateDone = now, done
	case now.Sub(j.rateAt) >= 500*time.Millisecond:
		inst := float64(done-j.rateDone) / now.Sub(j.rateAt).Seconds()
		if j.rate == 0 {
			j.rate = inst
		} else {
			j.rate = 0.7*j.rate + 0.3*inst
		}
		j.rateAt, j.rateDone = now, done
	}
	j.progress = p
}

// remaining estimates the time left, or 0 when unknown.
func (j *opJob) remaining() time.Duration {
	p := j.progress
	if j.rate <= 0 {
		return 0
	}
	left := float64(p.TotalBytes - p.DoneBytes)
	if p.TotalBytes == 0 {
		left = float64(p.TotalItems - p.DoneItems)
	}
	if left <= 0 {
		return 0
	}
	return time.Duration(left / j.rate * float64(time.Second))
}

// speedText is the throughput for display ("85 MB/s", "120 items/s"), or "".
func (j *opJob) speedText() string {
	if j.rate <= 0 {
		return ""
	}
	if j.progress.TotalBytes == 0 {
		return uiText("job_items_per_sec", map[string]any{"Rate": fmt.Sprintf("%.0f", j.rate)}, fmt.Sprintf("%.0f items/s", j.rate))
	}
	return humanSize(int64(j.rate)) + "/s"
}

// clockText formats a duration as m:ss or h:mm:ss.
func clockText(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// jobTitle describes an operation: "Copy 3 items → D:\backup".
func jobTitle(source string, tasks []ops.Task) string {
	items, kind, target := 0, "", ""
	for _, t := range tasks {
		items += len(t.Sources)
		if kind == "" {
			kind = string(t.Type)
		} else if kind != string(t.Type) {
			kind = "mixed"
		}
		if target == "" {
			target = t.Target
		}
	}
	if source == "delete" && kind == "" {
		kind = "delete"
	}
	title := uiText("job_title", map[string]any{"Kind": kind, "Items": items}, fmt.Sprintf("%s %d item(s)", kind, items))
	if target != "" && kind != string(ops.TaskDelete) && kind != string(ops.TaskTrash) {
		title += " → " + displayPath(target)
	}
	return safeName(title)
}

// aggregateProgress sums the progress of all running jobs.
func (m model) aggregateProgress() (p ops.Progress, rate float64, left time.Duration) {
	for _, j := range m.jobs {
		p.DoneBytes += j.progress.DoneBytes
		p.TotalBytes += j.progress.TotalBytes
		p.DoneItems += j.progress.DoneItems
		p.TotalItems += j.progress.TotalItems
		if j.progress.TotalBytes > 0 {
			rate += j.rate
		}
		left = max(left, j.remaining())
	}
	return p, rate, left
}

// jobCenterRow is one line of the job center: a running job or a queued one.
type jobCenterRow struct {
	job     *opJob // nil for a queued operation
	backlog int    // index into jobBacklog when job is nil
}

func (m model) jobCenterRows() []jobCenterRow {
	rows := make([]jobCenterRow, 0, len(m.jobs)+len(m.jobBacklog))
	for _, j := range m.jobs {
		rows = append(rows, jobCenterRow{job: j})
	}
	for i := range m.jobBacklog {
		rows = append(rows, jobCenterRow{backlog: i})
	}
	return rows
}

func (m *model) openJobCenter() {
	m.jobCenterSel = 0
	m.openPrompt(prompt.KindJobs, uiText("job_center_title", nil, "Operations"), "")
	m.status = uiText("job_center_opened", nil, "Operations: P pause · X cancel")
}

// handleJobCenterKey handles keys in the job center.
func (m *model) handleJobCenterKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	rows := m.jobCenterRows()
	m.jobCenterSel = min(max(m.jobCenterSel, 0), max(0, len(rows)-1))
	var row *jobCenterRow
	if len(rows) > 0 {
		row = &rows[m.jobCenterSel]
	}
	switch strings.ToLower(msg.String()) {
	case "up", "k":
		m.jobCenterSel = max(0, m.jobCenterSel-1)
	case "down", "j":
		m.jobCenterSel = min(max(0, len(rows)-1), m.jobCenterSel+1)
	case "p", "space":
		if row != nil && row.job != nil {
			paused := !row.job.gate.Paused()
			row.job.gate.SetPaused(paused)
			key := "job_status_resumed"
			if paused {
				key = "job_status_paused"
			}
			m.status = uiText(key, map[string]any{"Title": jobTitle(row.job.source, row.job.tasks)}, "Paused="+boolText(paused))
		}
	case "x", "delete":
		switch {
		case row == nil:
		case row.job != nil:
			m.cancelJobByID(row.job.id)
		default:
			pj := m.jobBacklog[row.backlog]
			m.jobBacklog = append(m.jobBacklog[:row.backlog], m.jobBacklog[row.backlog+1:]...)
			m.status = uiText("job_status_unqueued", map[string]any{"Title": jobTitle(pj.source, pj.tasks)}, "Removed from the queue")
		}
	case "r":
		if m.backlogHeld || m.allOpsPaused {
			m.backlogHeld = false
			if m.allOpsPaused {
				m.togglePause(true)
			}
			m.pumpBacklog()
			m.status = uiText("job_status_backlog_resumed", nil, "Queued operations resumed")
		}
	case "enter":
		m.prompts.Close()
	default:
		return nil, false
	}
	return nil, true
}

// renderJobCenter draws the job center window.
func (m model) renderJobCenter() string {
	w := m.modalWidth(60, 8, 120)
	bodyW := w - 6
	head := splitLines(modalTitle(m.prompts.Title, bodyW))
	var lines []string
	selLine := 0
	rows := m.jobCenterRows()
	sel := min(max(m.jobCenterSel, 0), max(0, len(rows)-1))
	if len(rows) == 0 {
		lines = append(lines, "", mutedText(uiText("job_center_empty", nil, "No operations are running or queued.")))
	}
	barW := max(10, min(24, bodyW/5))
	for i, r := range rows {
		if r.job == nil && (i == 0 || rows[i-1].job != nil) {
			label := uiText("job_center_queued", nil, "Queued")
			if m.backlogHeld {
				label = uiText("job_center_held", nil, "Queued — on hold after a failure (R resumes)")
			} else if m.allOpsPaused {
				label = uiText("job_center_frozen", nil, "Queued — all operations paused (R resumes)")
			}
			lines = append(lines, "", mutedText(label))
		} else if i == 0 {
			lines = append(lines, "", mutedText(uiText("job_center_running", map[string]any{"Count": len(m.jobs), "Max": m.cfg.MaxParallelJobs()}, "Running")))
		}
		marker := "  "
		if i == sel {
			marker = "▸ "
			selLine = len(lines)
		}
		if r.job == nil {
			pj := m.jobBacklog[r.backlog]
			lines = append(lines, ansi.Truncate(marker+jobTitle(pj.source, pj.tasks), bodyW, "…"))
			continue
		}
		j := r.job
		title := marker + jobTitle(j.source, j.tasks)
		if i == sel {
			title = lipgloss.NewStyle().Bold(true).Render(title)
		}
		lines = append(lines, ansi.Truncate(title, bodyW, "…"))
		pct := progressPercent(j.progress)
		filled := pct * barW / 100
		bar := strings.Repeat("█", min(filled, barW)) + strings.Repeat("░", max(0, barW-filled))
		parts := []string{bar, fmt.Sprintf("%3d%%", pct)}
		if j.progress.TotalBytes > 0 {
			parts = append(parts, humanSize(j.progress.DoneBytes)+"/"+humanSize(j.progress.TotalBytes))
		} else if j.progress.TotalItems > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d", j.progress.DoneItems, j.progress.TotalItems))
		}
		switch {
		case j.asking:
			parts = append(parts, lipgloss.NewStyle().Foreground(colWarning).Render(uiText("job_state_asking", nil, "waiting for your answer")))
		case j.gate.Paused():
			parts = append(parts, lipgloss.NewStyle().Foreground(colWarning).Render(uiText("job_state_paused", nil, "paused")))
		default:
			if s := j.speedText(); s != "" {
				parts = append(parts, s)
			}
			if left := j.remaining(); left > 0 {
				parts = append(parts, uiText("job_time_left", map[string]any{"Left": clockText(left)}, clockText(left)+" left"))
			}
		}
		parts = append(parts, mutedText(uiText("job_elapsed", map[string]any{"Elapsed": clockText(time.Since(j.started))}, clockText(time.Since(j.started)))))
		lines = append(lines, ansi.Truncate("    "+strings.Join(parts, "  "), bodyW, "…"))
		if cur := j.progress.Current; cur != "" {
			lines = append(lines, mutedText(ansi.Truncate("    "+safeName(filepath.Base(cur)), bodyW, "…")))
		}
	}
	hint := splitLines(hintBar(uiText("hint_job_center", nil, "↑↓: select  P: pause/resume  X: cancel  R: resume queue  Esc: close"), bodyW))
	// A long queue scrolls with the selection.
	room := m.dialogRoom(len(head)+1+len(hint), len(lines))
	if len(lines) > room {
		start := scrollStart(selLine-room/2, min(selLine+3, len(lines)-1), len(lines), room)
		lines = lines[start : start+room]
	}
	lines = append(append(append(head, lines...), ""), hint...)
	return m.dialogFrame(w).Render(strings.Join(lines, "\n"))
}
