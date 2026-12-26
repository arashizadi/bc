package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

// opJob is a copy/move batch running in a background goroutine. The UI talks to it only
// through its channels and the pause gate / cancel func, so Update never blocks on I/O.
type opJob struct {
	id        int
	source    string // "queue", "shift", or "direct"
	tasks     []ops.Task
	cancel    context.CancelFunc
	gate      *ops.PauseGate
	events    chan tea.Msg
	askReply  chan ops.ConflictPolicy
	asking    bool
	askAll    ops.ConflictPolicy
	taskIndex int
	progress  ops.Progress
	started   time.Time
	// kept counts items a delete job deliberately left in place.
	kept int
	// journalID ties the job's "started" journal entry to its final one.
	journalID string
	// rate is the smoothed throughput (bytes/s, or items/s when sizes are unknown),
	// measured since rateAt/rateDone.
	rate     float64
	rateAt   time.Time
	rateDone int64
}

type opProgressMsg struct {
	ID       int
	Task     int
	Progress ops.Progress
}

type opAskMsg struct {
	ID       int
	Conflict ops.Conflict
}

type opDoneMsg struct {
	ID        int
	Completed []string // IDs of tasks that finished
	Err       error
	// Finished lists every source that completed, across all tasks.
	Finished []string
	// Placed lists {task type, source, destination} for items that landed in a free place.
	Placed [][3]string
	// Failed is the ID of the task that stopped the job, and Remaining its sources that
	// did not finish; a retry runs only those.
	Failed    string
	Remaining []string
	// Notes are remarks for the user, such as items that were skipped.
	Notes []string
}

type pendingJob struct {
	source string
	tasks  []ops.Task
}

func waitOpEvent(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// Update wraps the main reducer so helpers deep in the call tree can schedule commands
// (e.g. starting a background job from a prompt submit) via m.pendingCmds.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	layer := m.currentLayer()
	next, cmd := m.update(msg)
	nm, ok := next.(model)
	if !ok {
		return next, cmd
	}
	// Bubble Tea renders after every message. A key release that leaves the footer layer
	// as it was changes nothing on screen, so the previous frame is reused (halving the
	// rendering per keystroke on terminals that report releases).
	_, release := msg.(tea.KeyReleaseMsg)
	nm.reuseFrame = release && nm.currentLayer() == layer
	// A conflict prompt dismissed by any means other than an answer resolves as "skip"
	// so the worker goroutine never stays blocked.
	if nm.askingJob != 0 && nm.prompts.Kind != prompt.KindConflict {
		nm.answerConflict(ops.ConflictSkip, false)
	}
	// Likewise a dismissed authentication prompt declines the question.
	if nm.authShown && nm.prompts.Kind != prompt.KindAuth {
		nm.answerAuth("", remote.ErrCanceled)
	}
	if len(nm.authQueue) > 0 || len(nm.pendingAsks) > 0 {
		nm.showQuestions() // those that waited for a window to close
	}
	nm.syncWatches()
	nm.syncInfoPane()
	nm.syncPaneScroll()
	nm.syncHelpScroll()
	nm.refreshBulkPreview()
	if nm.gitStale {
		nm.gitStale = false
		if c := nm.gitRefreshCmd(); c != nil {
			nm.pendingCmds = append(nm.pendingCmds, c)
		}
		nm.pendingCmds = append(nm.pendingCmds, nm.freeSpaceCmds()...)
	}
	if c := nm.cwdReportCmd(); c != nil {
		nm.pendingCmds = append(nm.pendingCmds, c)
	}
	if len(nm.pendingCmds) == 0 {
		return nm, cmd
	}
	cmds := append(nm.pendingCmds, cmd)
	nm.pendingCmds = nil
	return nm, tea.Batch(cmds...)
}

// waitingTasks returns the queued tasks that no running or waiting job already has. Queued
// tasks stay in the queue until they are done, so starting the queue twice would run them
// twice.
func (m *model) waitingTasks(tasks []ops.Task) []ops.Task {
	taken := map[string]struct{}{}
	for _, j := range m.jobs {
		for _, t := range j.tasks {
			taken[t.ID] = struct{}{}
		}
	}
	for _, pj := range m.jobBacklog {
		for _, t := range pj.tasks {
			taken[t.ID] = struct{}{}
		}
	}
	return removeTasks(tasks, taken)
}

// startJob runs tasks in the background, or queues them while too many operations run
// or an earlier one touches the same paths.
func (m *model) startJob(source string, tasks []ops.Task) {
	if len(tasks) == 0 {
		return
	}
	pj := pendingJob{source: source, tasks: tasks}
	if !m.canStartJob(pj, len(m.jobBacklog)) {
		m.jobBacklog = append(m.jobBacklog, pj)
		m.status = uiText("m_status_job_backlogged", map[string]any{"Count": len(m.jobBacklog)}, "Operation queued behind the running one")
		return
	}
	m.launchJob(pj)
}

// launchJob starts a background worker for pj.
func (m *model) launchJob(pj pendingJob) {
	source, tasks := pj.source, pj.tasks
	m.jobSeq++
	ctx, cancel := context.WithCancel(context.Background())
	job := &opJob{
		id:       m.jobSeq,
		source:   source,
		tasks:    append([]ops.Task(nil), tasks...),
		cancel:   cancel,
		gate:     ops.NewPauseGate(),
		events:   make(chan tea.Msg, 16),
		askReply: make(chan ops.ConflictPolicy),
		started:  time.Now(),
	}
	if source == "delete" {
		job.kept, m.deleteKeptNext = m.deleteKeptNext, 0
	}
	// Journal the start, so a job cut short by a crash is found (and its hidden staging
	// files recovered) on the next launch.
	job.journalID = fmt.Sprintf("%d-%d", time.Now().UnixNano(), job.id)
	start := journal.Entry{ID: job.journalID, PID: os.Getpid(), Kind: jobKind(job.tasks), Source: source, Status: journal.StatusStarted, Total: len(job.tasks), Tasks: job.tasks}
	if source == "delete" {
		start.Tasks = nil
		for _, t := range job.tasks {
			start.Paths = append(start.Paths, t.Sources...)
		}
	}
	m.record(start)
	job.gate.SetPaused(m.opsPaused)
	m.jobs = append(m.jobs, job)
	// The worker resolves ssh endpoints from a snapshot so it never reads live UI state.
	worker := &model{
		cfg:        config.Config{Connections: append([]remote.Profile(nil), m.cfg.Connections...), VerifyCopies: m.cfg.VerifyCopies},
		remotePool: m.remotePool, // the pool is safe for concurrent use
		authEvents: m.authEvents, // worker connections may prompt through the UI
	}
	go worker.runJob(ctx, job)
	m.pendingCmds = append(m.pendingCmds, waitOpEvent(job.events))
	m.status = uiText("m_status_job_started", map[string]any{"Count": len(tasks)}, "Operation started")
}

func (w *model) runJob(ctx context.Context, job *opJob) {
	completed := make([]string, 0, len(job.tasks))
	var runErr error
	var failed string
	var remaining, all []string
	var placed [][3]string
	var notes []string
	for i, t := range job.tasks {
		idx := i
		var finished []string
		kind := string(t.Type)
		ctl := ops.Control{
			Verify: w.cfg.VerifyCopies,
			Placed: func(src, dst string) { placed = append(placed, [3]string{kind, src, dst}) },
			Note:   func(text string) { notes = append(notes, text) },
			Done: func(src string) {
				finished = append(finished, src)
				all = append(all, src)
			},
			Ctx:   ctx,
			Pause: job.gate,
			Progress: func(p ops.Progress) {
				select {
				case job.events <- opProgressMsg{ID: job.id, Task: idx, Progress: p}:
				default: // drop progress updates rather than stall the copy
				}
			},
			Ask: func(c ops.Conflict) (ops.ConflictPolicy, error) {
				select {
				case job.events <- opAskMsg{ID: job.id, Conflict: c}:
				case <-ctx.Done():
					return "", ops.ErrCanceled
				}
				select {
				case p := <-job.askReply:
					return p, nil
				case <-ctx.Done():
					return "", ops.ErrCanceled
				}
			},
		}
		if err := w.executeTaskWithControl(t, ctl); err != nil {
			runErr, failed, remaining = err, t.ID, t.Without(finished)
			break
		}
		completed = append(completed, t.ID)
	}
	job.events <- opDoneMsg{ID: job.id, Completed: completed, Err: runErr, Failed: failed, Remaining: remaining, Finished: all, Placed: placed, Notes: notes}
}

// handleJobMsg processes worker events; ok is false when msg is not a job message.
func (m *model) handleJobMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case opProgressMsg:
		j := m.jobByID(msg.ID)
		if j == nil {
			return nil, true
		}
		j.taskIndex = msg.Task
		j.observe(msg.Progress, time.Now())
		return waitOpEvent(j.events), true
	case opAskMsg:
		j := m.jobByID(msg.ID)
		if j == nil {
			return nil, true
		}
		if j.askAll != "" {
			j.askReply <- j.askAll
			return waitOpEvent(j.events), true
		}
		j.asking = true
		m.pendingAsks = append(m.pendingAsks, msg)
		m.showNextAsk()
		if m.askingJob == 0 {
			m.status = uiText("m_status_question_waiting", nil, "An operation has a question; it opens when this window closes")
		}
		return waitOpEvent(j.events), true
	case opDoneMsg:
		j := m.jobByID(msg.ID)
		if j == nil {
			return nil, true
		}
		m.finishJob(j, msg)
		return nil, true
	}
	return nil, false
}

// showNextAsk puts the next waiting conflict question on screen (one at a time).
func (m *model) showNextAsk() {
	for m.askingJob == 0 && len(m.pendingAsks) > 0 && m.canInterrupt() {
		a := m.pendingAsks[0]
		m.pendingAsks = m.pendingAsks[1:]
		j := m.jobByID(a.ID)
		if j == nil || !j.asking {
			continue
		}
		if m.prompts.Kind == prompt.KindJobs {
			m.reopenJobCenter = true
		}
		m.askingJob = a.ID
		title := conflictTitle(a.Conflict)
		if len(m.jobs) > 1 {
			title = jobTitle(j.source, j.tasks) + "\n" + title
		}
		m.openConfirm(prompt.KindConflict, title, conflictOptions(), 0)
	}
}

// conflictTitle compares the incoming and existing items: size and modification time,
// marking which one is newer and larger.
func conflictTitle(c ops.Conflict) string {
	describe := func(size int64, t time.Time, dir bool, other int64, otherT time.Time) string {
		parts := []string{}
		if !dir {
			s := humanSize(size)
			if size > other {
				s += " " + uiText("conflict_larger", nil, "(larger)")
			}
			parts = append(parts, s)
		} else {
			parts = append(parts, uiText("conflict_folder", nil, "folder"))
		}
		if !t.IsZero() {
			d := t.Local().Format("2006-01-02 15:04:05")
			if !otherT.IsZero() && t.After(otherT) {
				d += " " + uiText("conflict_newer", nil, "(newer)")
			}
			parts = append(parts, d)
		}
		return strings.Join(parts, " · ")
	}
	return uiText("m_title_conflict_detail", map[string]any{
		"Name":     filepath.Base(c.Dst),
		"Dir":      filepath.Dir(c.Dst),
		"Incoming": describe(c.SrcSize, c.SrcTime, c.SrcDir, c.DstSize, c.DstTime),
		"Existing": describe(c.DstSize, c.DstTime, c.DstDir, c.SrcSize, c.SrcTime),
	}, "Destination exists: "+c.Dst)
}

// conflictChoices pairs each option with the policy it answers and whether it applies to
// the rest of the job.
var conflictChoices = []struct {
	key    string
	label  string
	policy ops.ConflictPolicy
	all    bool
	cancel bool
}{
	{"m_opt_conflict_skip", "Skip", ops.ConflictSkip, false, false},
	{"m_opt_conflict_overwrite", "Overwrite", ops.ConflictOverwrite, false, false},
	{"m_opt_conflict_overwrite_newer", "Overwrite if newer", ops.ConflictNewer, false, false},
	{"m_opt_conflict_keep_both", "Keep both", ops.ConflictRename, false, false},
	{"m_opt_conflict_skip_all", "Skip all", ops.ConflictSkip, true, false},
	{"m_opt_conflict_overwrite_all", "Overwrite all", ops.ConflictOverwrite, true, false},
	{"m_opt_conflict_overwrite_older_all", "Overwrite all older", ops.ConflictNewer, true, false},
	{"m_opt_conflict_cancel", "Cancel operation", ops.ConflictSkip, false, true},
}

func conflictOptions() []string {
	out := make([]string, len(conflictChoices))
	for i, c := range conflictChoices {
		out[i] = uiText(c.key, nil, c.label)
	}
	return out
}

// submitConflictPrompt maps the selected conflict option to a policy for the worker.
func (m *model) submitConflictPrompt() {
	sel := m.prompts.Selected
	if sel < 0 || sel >= len(conflictChoices) {
		sel = 0
	}
	c := conflictChoices[sel]
	id := m.askingJob
	m.prompts.Close()
	m.answerConflict(c.policy, c.all) // may show the next question
	if c.cancel {
		m.cancelJobByID(id)
	}
}

// answerConflict replies to the question on screen and shows the next one, if any.
func (m *model) answerConflict(p ops.ConflictPolicy, all bool) {
	j := m.jobByID(m.askingJob)
	m.askingJob = 0
	if j != nil && j.asking {
		j.asking = false
		if all {
			j.askAll = p
		}
		select {
		case j.askReply <- p:
		case <-time.After(2 * time.Second):
		}
	}
	m.showQuestions()
}

// dropAsks forgets the questions of a job that ended.
func (m *model) dropAsks(id int) {
	kept := m.pendingAsks[:0]
	for _, a := range m.pendingAsks {
		if a.ID != id {
			kept = append(kept, a)
		}
	}
	m.pendingAsks = kept
	if m.askingJob == id {
		m.askingJob = 0
		if m.prompts.Kind == prompt.KindConflict {
			m.prompts.Close()
		}
		m.showNextAsk()
	}
}

func (m *model) finishJob(job *opJob, msg opDoneMsg) {
	for i, j := range m.jobs {
		if j == job {
			m.jobs = append(m.jobs[:i], m.jobs[i+1:]...)
			break
		}
	}
	job.cancel()
	m.dropAsks(job.id)
	m.forgetSizes(changedPaths(job.tasks)...)
	done := make(map[string]struct{}, len(msg.Completed))
	for _, id := range msg.Completed {
		done[id] = struct{}{}
	}
	// Finished tasks leave the queue; the task that failed keeps only its unfinished sources.
	unfinished := func(tasks []ops.Task) []ops.Task {
		out := removeTasks(tasks, done)
		for i := range out {
			if out[i].ID == msg.Failed && msg.Failed != "" {
				out[i].Sources = append([]string(nil), msg.Remaining...)
			}
		}
		return out
	}
	switch job.source {
	case "queue":
		m.queue.Tasks = unfinished(m.queue.Tasks)
	case "shift":
		m.shiftQueue.Tasks = unfinished(m.shiftQueue.Tasks)
	}
	elapsed := time.Since(job.started).Round(100 * time.Millisecond)
	if job.source == "delete" {
		m.finishDeleteJob(job, msg, elapsed)
		return
	}
	if job.source != "undo" { // or undoing again would redo it
		m.recordPlaced(job.tasks, msg.Placed)
	}
	m.jobHooks(job, msg)
	m.planJobDone(job, msg)
	entry := journal.Entry{ID: job.journalID, Kind: jobKind(job.tasks), Source: job.source, Status: journal.StatusOK, Done: len(msg.Completed), Total: len(job.tasks), Elapsed: elapsed.String(), Tasks: job.tasks}
	switch {
	case errors.Is(msg.Err, ops.ErrCanceled):
		entry.Status = journal.StatusCanceled
	case msg.Err != nil:
		entry.Status, entry.Error = journal.StatusFailed, msg.Err.Error()
	}
	if entry.Status != journal.StatusOK {
		// Only unfinished work is worth retrying.
		entry.Tasks = unfinished(job.tasks)
	}
	m.record(entry)
	switch {
	case errors.Is(msg.Err, ops.ErrCanceled):
		m.opHistory = append(m.opHistory, fmt.Sprintf("canceled %s after %d/%d task(s)", job.source, len(msg.Completed), len(job.tasks)))
		m.status = uiText("m_status_job_canceled", map[string]any{"Done": len(msg.Completed), "Total": len(job.tasks)}, "Operation canceled")
	case msg.Err != nil:
		m.opHistory = append(m.opHistory, "failed "+job.source+": "+msg.Err.Error())
		m.lastJobErr = msg.Err.Error()
		m.status = uiText("m_status_job_failed", map[string]any{"Error": msg.Err.Error(), "Done": len(msg.Completed), "Total": len(job.tasks)}, "Operation failed: "+msg.Err.Error())
	default:
		for _, t := range job.tasks {
			m.opHistory = append(m.opHistory, "ok "+string(t.Type)+" -> "+t.Target+" ["+string(t.ConflictPolicy)+"]")
		}
		m.status = uiText("m_status_job_done", map[string]any{"Total": len(job.tasks), "Elapsed": elapsed.String()}, "Operation completed")
	}
	if len(msg.Notes) > 0 {
		for _, n := range msg.Notes {
			m.opHistory = append(m.opHistory, "note "+job.source+": "+n)
		}
		m.status += " · " + strings.Join(msg.Notes, " · ")
	}
	if c := m.notifyDone(elapsed, m.status); c != nil {
		m.pendingCmds = append(m.pendingCmds, c)
	}
	m.afterJob(msg.Err)
}

// finishDeleteJob records a finished delete job, forgets deleted items' selections, and
// reports the outcome.
func (m *model) finishDeleteJob(job *opJob, msg opDoneMsg, elapsed time.Duration) {
	var paths []string
	kind := ""
	for _, t := range job.tasks {
		paths = append(paths, t.Sources...)
		if kind == "" || t.Type == ops.TaskDelete {
			kind = string(t.Type)
		}
	}
	for _, p := range msg.Finished {
		delete(m.globalSelection, p)
		for i := range m.panes {
			delete(m.panes[i].LocalSelection, p)
		}
	}
	// What went to the trash can be restored with Ctrl+Z.
	trashed := map[string]bool{}
	for _, t := range job.tasks {
		if t.Type == ops.TaskTrash {
			for _, s := range t.Sources {
				trashed[s] = true
			}
		}
	}
	undoT := undoRec{kind: undoTrash}
	for _, p := range msg.Finished {
		if trashed[p] {
			undoT.pairs = append(undoT.pairs, [2]string{p, ""})
		}
	}
	if len(undoT.pairs) > 0 {
		m.pushUndo(undoT)
		m.undo[len(m.undo)-1].when = job.started
	}
	m.jobHooks(job, msg)
	entry := journal.Entry{ID: job.journalID, Kind: kind, Source: job.source, Status: journal.StatusOK, Done: len(msg.Finished), Total: len(paths), Elapsed: elapsed.String(), Paths: paths}
	switch {
	case errors.Is(msg.Err, ops.ErrCanceled):
		entry.Status = journal.StatusCanceled
		m.status = uiText("m_status_delete_canceled_after", map[string]any{"Done": len(msg.Finished), "Total": len(paths)}, "Delete canceled")
	case msg.Err != nil:
		entry.Status, entry.Error = journal.StatusFailed, msg.Err.Error()
		m.lastJobErr = msg.Err.Error()
		m.status = uiText("m_status_delete_failed", map[string]any{"Error": msg.Err.Error(), "Count": len(msg.Finished)}, "Delete failed: "+msg.Err.Error())
	default:
		m.status = uiText("m_status_deleted_count", map[string]any{"Count": len(msg.Finished), "Kept": job.kept}, "Deleted")
	}
	m.record(entry)
	if c := m.notifyDone(elapsed, m.status); c != nil {
		m.pendingCmds = append(m.pendingCmds, c)
	}
	m.opHistory = append(m.opHistory, fmt.Sprintf("%s %s: %d/%d item(s)", entry.Status, kind, len(msg.Finished), len(paths)))
	m.afterJob(msg.Err)
}

// afterJob runs when any job ends: quit if that was asked for, refresh the panes, and
// start queued operations. After a failure the queue is held: what comes next may depend
// on what did not happen.
func (m *model) afterJob(err error) {
	if m.quitAfterJob {
		if len(m.jobs) == 0 {
			m.saveSession()
			m.pendingCmds = append(m.pendingCmds, tea.Quit)
		}
		return
	}
	m.refreshAll()
	if err != nil && len(m.jobBacklog) > 0 {
		m.backlogHeld = true
		m.status += uiText("m_status_backlog_held", map[string]any{"Count": len(m.jobBacklog)}, " · queued operations on hold (Alt+O)")
	}
	m.pumpBacklog()
}

// jobHooks runs plugin hooks for a finished job, once per kind of task in it, with the
// sources of that kind that finished.
func (m *model) jobHooks(job *opJob, msg opDoneMsg) {
	if len(m.plugins) == 0 || m.quitAfterJob {
		return
	}
	status := "ok"
	switch {
	case errors.Is(msg.Err, ops.ErrCanceled):
		status = "canceled"
	case msg.Err != nil:
		status = "failed"
	}
	finished := map[string]bool{}
	for _, p := range msg.Finished {
		finished[p] = true
	}
	seen := map[ops.TaskType]bool{}
	for _, t := range job.tasks {
		if seen[t.Type] {
			continue
		}
		seen[t.Type] = true
		var paths []string
		for _, u := range job.tasks {
			if u.Type != t.Type {
				continue
			}
			for _, s := range u.Sources {
				if finished[s] {
					paths = append(paths, s)
				}
			}
		}
		m.runHooks(string(t.Type), status, paths, t.Target)
	}
}

func removeTasks(tasks []ops.Task, done map[string]struct{}) []ops.Task {
	out := tasks[:0:0]
	for _, t := range tasks {
		if _, ok := done[t.ID]; !ok {
			out = append(out, t)
		}
	}
	return out
}

// cancelJob cancels the running operation. With several running, the job center opens
// so the right one can be picked.
func (m *model) cancelJob() {
	switch len(m.jobs) {
	case 0:
		m.status = uiText("m_status_no_running_job", nil, "No running operation")
	case 1:
		m.cancelJobByID(m.jobs[0].id)
	default:
		m.openJobCenter()
		m.status = uiText("m_status_pick_job_to_cancel", nil, "Several operations are running: pick one and press X")
	}
}

// cancelAllJobs cancels every running operation (used when quitting).
func (m *model) cancelAllJobs() {
	for _, j := range m.jobs {
		m.cancelJobByID(j.id)
	}
}

func (m *model) cancelJobByID(id int) {
	j := m.jobByID(id)
	if j == nil {
		return
	}
	j.gate.SetPaused(false)
	j.cancel()
	m.status = uiText("m_status_job_canceling", nil, "Canceling operation...")
}

func (m *model) togglePause(all bool) {
	if all {
		m.allOpsPaused = !m.allOpsPaused
		m.opsPaused = m.allOpsPaused
	} else {
		m.opsPaused = !m.opsPaused
	}
	for _, j := range m.jobs {
		j.gate.SetPaused(m.opsPaused)
	}
	if all && !m.allOpsPaused {
		m.backlogHeld = false // resuming everything also releases a held queue
	}
	m.pumpBacklog()
	key := "m_status_ops_resumed"
	if m.opsPaused {
		key = "m_status_ops_paused"
	}
	m.status = uiText(key, map[string]any{"All": all}, "Operations paused="+boolText(m.opsPaused))
}

// jobStatusLine renders a one-line progress summary of the running operations.
func (m model) jobStatusLine() string {
	if len(m.jobs) == 0 {
		switch {
		case len(m.jobBacklog) > 0 && m.allOpsPaused:
			return uiText("m_job_line_paused_backlog", map[string]any{"Count": len(m.jobBacklog)}, "Operations paused")
		case len(m.jobBacklog) > 0 && m.backlogHeld:
			return uiText("m_job_line_held_backlog", map[string]any{"Count": len(m.jobBacklog)}, "Queued operations on hold")
		}
		return ""
	}
	width := 20
	bar := func(pct int) string {
		filled := pct * width / 100
		return strings.Repeat("█", min(filled, width)) + strings.Repeat("░", max(0, width-filled))
	}
	if len(m.jobs) > 1 {
		p, rate, left := m.aggregateProgress()
		pct := progressPercent(p)
		speed, eta := "", ""
		if rate > 0 {
			speed = humanSize(int64(rate)) + "/s"
		}
		if left > 0 {
			eta = clockText(left)
		}
		paused := true
		for _, j := range m.jobs {
			paused = paused && j.gate.Paused()
		}
		return uiText("m_job_line_many", map[string]any{
			"Count": len(m.jobs), "Queued": len(m.jobBacklog), "Bar": bar(pct), "Percent": fmt.Sprintf("%d%%", pct),
			"Speed": speed, "Left": eta, "Paused": paused,
		}, fmt.Sprintf("%d operations %s %d%%", len(m.jobs), bar(pct), pct))
	}
	j := m.jobs[0]
	p := j.progress
	pct := progressPercent(p)
	kind := "copy"
	if j.taskIndex < len(j.tasks) {
		kind = string(j.tasks[j.taskIndex].Type)
	}
	eta := ""
	if left := j.remaining(); left > 0 && !j.gate.Paused() {
		eta = clockText(left)
	}
	return uiText("m_job_line", map[string]any{
		"Kind":    kind,
		"Task":    j.taskIndex + 1,
		"Tasks":   len(j.tasks),
		"Bar":     bar(pct),
		"Percent": fmt.Sprintf("%d%%", pct),
		"Done":    humanSize(p.DoneBytes),
		"Total":   humanSize(p.TotalBytes),
		"Current": safeName(p.Current),
		"Paused":  j.gate.Paused(),
		"Speed":   j.speedText(),
		"Left":    eta,
		"Queued":  len(m.jobBacklog),
	}, fmt.Sprintf("%s %s %d%%", kind, bar(pct), pct))
}

// progressPercent reports completion by bytes when known, otherwise by items.
func progressPercent(p ops.Progress) int {
	switch {
	case p.TotalBytes > 0:
		return int(p.DoneBytes * 100 / p.TotalBytes)
	case p.TotalItems > 0:
		return p.DoneItems * 100 / p.TotalItems
	}
	return 0
}

// jobKind names a job for the journal: "copy", "move", or "mixed".
func jobKind(tasks []ops.Task) string {
	kind := ""
	for _, t := range tasks {
		switch {
		case kind == "":
			kind = string(t.Type)
		case kind != string(t.Type):
			return "mixed"
		}
	}
	return kind
}
