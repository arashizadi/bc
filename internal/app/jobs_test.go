package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// pumpJob feeds worker events back into the model until every job has finished.
func pumpJob(t *testing.T, m *model, onAsk func(*model)) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(m.jobs) > 0 {
		cases := make([]reflect.SelectCase, 0, len(m.jobs)+1)
		for _, j := range m.jobs {
			cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(j.events)})
		}
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(time.After(time.Until(deadline)))})
		i, v, _ := reflect.Select(cases)
		if i == len(cases)-1 {
			t.Fatal("jobs did not finish")
		}
		msg := v.Interface().(tea.Msg)
		next, _ := m.Update(msg)
		*m = next.(model)
		if _, ok := msg.(opAskMsg); ok && onAsk != nil && m.prompts.Kind == prompt.KindConflict {
			onAsk(m)
		}
	}
}

func TestJob_QueueRunsInBackgroundAndTrimsQueue(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "A")
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "a.txt")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	if len(m.jobs) != 1 {
		t.Fatal("expected a background job")
	}
	pumpJob(t, &m, nil)
	if len(m.queue.Tasks) != 0 {
		t.Fatalf("queue not trimmed: %d", len(m.queue.Tasks))
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "A" {
		t.Fatalf("copy missing, status=%q", m.status)
	}
}

func TestJob_AskPolicyOpensConflictPrompt(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "new")
	writeFile(t, filepath.Join(dst, "a.txt"), "old")
	m := newTestModel(t, src, dst)
	m.queuePolicy = ops.ConflictAsk
	cursorTo(t, &m, "a.txt")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	asked := false
	pumpJob(t, &m, func(m *model) {
		if m.prompts.Kind != prompt.KindConflict {
			t.Fatalf("expected conflict prompt, got %q", m.prompts.Kind)
		}
		asked = true
		m.prompts.Selected = 1 // Overwrite
		m.submitConfirmPrompt()
	})
	if !asked {
		t.Fatal("conflict prompt never shown")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "new" {
		t.Fatalf("overwrite not applied: %q", b)
	}
}

func TestJob_DismissedConflictPromptSkips(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "new")
	writeFile(t, filepath.Join(dst, "a.txt"), "old")
	m := newTestModel(t, src, dst)
	m.queuePolicy = ops.ConflictAsk
	cursorTo(t, &m, "a.txt")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	pumpJob(t, &m, func(m *model) {
		next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		*m = next.(model)
	})
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "old" {
		t.Fatalf("dismissed prompt should skip, got %q", b)
	}
}

func TestJob_PauseAndCancelRemovesPartialFile(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "big.bin"), make([]byte, 8<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "big.bin")
	m.togglePause(false)
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	if !m.jobs[0].gate.Paused() {
		t.Fatal("job should start paused")
	}
	m.cancelJob()
	pumpJob(t, &m, nil)
	if !strings.Contains(strings.ToLower(m.status), "cancel") {
		t.Fatalf("status = %q", m.status)
	}
	if _, err := os.Stat(filepath.Join(dst, "big.bin")); !os.IsNotExist(err) {
		t.Fatal("partial file left after cancel")
	}
	if len(m.queue.Tasks) != 1 {
		t.Fatal("canceled task should stay queued for retry")
	}
}

func TestView_FitsTerminal(t *testing.T) {
	root := t.TempDir()
	for i := range 80 {
		writeFile(t, filepath.Join(root, fmt.Sprintf("f%02d-%s.txt", i, strings.Repeat("long", i%20))), "x")
	}
	for _, bar := range []bool{false, true} {
		for _, size := range [][2]int{{60, 20}, {101, 30}, {200, 50}} {
			w, h := size[0], size[1]
			m := newTestModel(t, root, root)
			m.showMonitorBar = bar
			var mm tea.Model = m
			mm, _ = mm.Update(tea.WindowSizeMsg{Width: w, Height: h})
			lines := strings.Split(mm.View().Content, "\n")
			if len(lines) > h {
				t.Errorf("bar=%v %dx%d rendered %d lines", bar, w, h, len(lines))
			}
			for i, l := range lines {
				if lw := ansi.StringWidth(l); lw > w {
					t.Errorf("bar=%v %dx%d line %d is %d cells wide", bar, w, h, i, lw)
					break
				}
			}
		}
	}
}

func TestJob_CanceledCopyIsJournaledAndRetryable(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "A")
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "a.txt")
	m.togglePause(false)
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	m.cancelJob()
	pumpJob(t, &m, nil)
	m.togglePause(false) // resume for the retry
	m.queue.Clear()

	m.openHistory()
	if m.prompts.Kind != prompt.KindHistory || !strings.HasPrefix(m.prompts.Options[0], "↻") {
		t.Fatalf("history should list the canceled copy as retryable: %v", m.prompts.Options)
	}
	m.prompts.Selected = 0
	m.submitConfirmPrompt()
	if len(m.queue.Tasks) != 1 {
		t.Fatalf("retry should queue the task, queue=%d status=%q", len(m.queue.Tasks), m.status)
	}
	m.executeQueue()
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "A" {
		t.Fatalf("retried copy did not complete: %q", m.status)
	}
	entries, _ := m.journal.Recent(5)
	if len(entries) != 2 || entries[0].Status != journal.StatusOK || entries[1].Status != journal.StatusCanceled {
		t.Fatalf("journal = %+v", entries)
	}
}

func TestJob_FailedTaskKeepsOnlyUnfinishedSources(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	a, missing, c := filepath.Join(src, "a.txt"), filepath.Join(src, "gone.txt"), filepath.Join(src, "c.txt")
	writeFile(t, a, "A")
	writeFile(t, c, "C")
	m := newTestModel(t, src, dst)
	m.queue.AddWithPolicy(ops.TaskCopy, []string{a, missing, c}, dst, ops.ConflictOverwrite)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if len(m.queue.Tasks) != 1 {
		t.Fatalf("failed task should stay queued: %+v (%s)", m.queue.Tasks, m.status)
	}
	if got := m.queue.Tasks[0].Sources; len(got) != 2 || got[0] != missing || got[1] != c {
		t.Fatalf("queue should keep only unfinished sources, got %v", got)
	}
	entries, _ := m.journal.Recent(1)
	if len(entries) != 1 || entries[0].Status != journal.StatusFailed {
		t.Fatalf("journal = %+v", entries)
	}
	if got := entries[0].Tasks[0].Sources; len(got) != 2 || got[0] != missing {
		t.Fatalf("journal should record only unfinished sources, got %v", got)
	}

	// A retry never silently overwrites: the destination may have changed since.
	m.queue.Clear()
	m.openHistory()
	m.prompts.Selected = 0
	m.submitConfirmPrompt()
	if len(m.queue.Tasks) != 1 || m.queue.Tasks[0].ConflictPolicy != ops.ConflictAsk {
		t.Fatalf("retry should queue with the ask policy: %+v", m.queue.Tasks)
	}
	if got := m.queue.Tasks[0].Sources; len(got) != 2 || got[1] != c {
		t.Fatalf("retry should cover the unfinished sources only: %v", got)
	}
}

func TestJob_DeleteRunsInBackgroundAndCanBeCanceled(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt"} {
		writeFile(t, filepath.Join(root, n), n)
	}
	m := newTestModel(t, root, t.TempDir())
	cursorTo(t, &m, "a.txt")
	m.togglePause(false) // hold the job so it can be canceled before it runs
	m.requestDelete(false)
	m.prompts.Selected = 2 // Delete permanently
	m.submitConfirmPrompt()
	if len(m.jobs) != 1 || m.jobs[0].source != "delete" {
		t.Fatal("delete should run as a background job")
	}
	if !strings.Contains(m.jobStatusLine(), "delete") {
		t.Fatalf("progress line should name the delete: %q", m.jobStatusLine())
	}
	m.cancelJob()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("canceled delete removed the file: %v", err)
	}
	entries, _ := m.journal.Recent(1)
	if len(entries) != 1 || entries[0].Kind != "delete" || entries[0].Status != journal.StatusCanceled || entries[0].Retryable() {
		t.Fatalf("journal = %+v (retryable=%v)", entries, entries[0].Retryable())
	}
	m.togglePause(false)

	// Run it for real: selections of deleted items are forgotten.
	cursorTo(t, &m, "a.txt")
	m.active().LocalSelection[filepath.Join(root, "a.txt")] = struct{}{}
	m.requestDelete(false)
	m.prompts.Selected = 2
	m.submitConfirmPrompt()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("delete did not run: %s", m.status)
	}
	if len(m.active().LocalSelection) != 0 || !strings.Contains(m.status, "Deleted 1") {
		t.Fatalf("selection=%v status=%q", m.active().LocalSelection, m.status)
	}
}
