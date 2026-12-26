package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
)

// journalPathFor keeps the journal next to the user data file (the config dir by default).
func journalPathFor(userDataPath string) string {
	return filepath.Join(filepath.Dir(userDataPath), "journal.jsonl")
}

// record appends an entry to the operation journal; journaling never fails an operation.
func (m *model) record(e journal.Entry) {
	if m.journal == nil {
		return
	}
	_ = m.journal.Append(e)
}

// openHistory lists recent journaled operations, newest first (RFC I4/I5).
func (m *model) openHistory() {
	if m.journal == nil {
		return
	}
	entries, err := m.journal.Recent(200)
	if err != nil {
		m.status = err.Error()
		return
	}
	if len(entries) == 0 {
		m.status = uiText("m_status_history_empty", nil, "No operations recorded yet")
		return
	}
	m.historyEntries = entries
	opts := make([]string, len(entries))
	for i, e := range entries {
		opts[i] = historyLine(e)
	}
	m.openConfirm(prompt.KindHistory, uiText("m_title_history", nil, "Operation history (Enter on a failed entry queues it for retry)"), opts, 0)
}

func historyLine(e journal.Entry) string {
	detail := ""
	switch {
	case len(e.Tasks) > 0:
		detail = fmt.Sprintf("%d item(s) -> %s", countSources(e.Tasks), e.Tasks[0].Target)
	case len(e.Paths) > 0:
		detail = e.Paths[0]
		if len(e.Paths) > 1 {
			detail += fmt.Sprintf(" (+%d)", len(e.Paths)-1)
		}
	}
	line := fmt.Sprintf("%s  %-8s %-7s %s", e.Time.Local().Format(time.DateTime), e.Status, e.Kind, detail)
	if e.Error != "" {
		line += "  — " + e.Error
	}
	if e.Retryable() {
		line = "↻ " + line
	}
	return strings.TrimSpace(line)
}

func countSources(tasks []ops.Task) int {
	n := 0
	for _, t := range tasks {
		n += len(t.Sources)
	}
	return n
}

// retryHistoryEntry queues the tasks of a failed/canceled entry for F9.
func (m *model) retryHistoryEntry(i int) {
	if i < 0 || i >= len(m.historyEntries) {
		return
	}
	e := m.historyEntries[i]
	if !e.Retryable() {
		m.status = uiText("m_status_history_not_retryable", nil, "Only failed or canceled copy/move operations can be retried")
		return
	}
	for _, t := range e.Tasks {
		t = t.Requeued()
		if t.Type == ops.TaskMove {
			// Items a move already finished are gone from the source; retry the rest.
			kept := t.Sources[:0]
			for _, s := range t.Sources {
				if strings.HasPrefix(s, "ssh://") || pathExists(s) {
					kept = append(kept, s)
				}
			}
			t.Sources = kept
		}
		if len(t.Sources) > 0 {
			m.queue.Tasks = append(m.queue.Tasks, t)
		}
	}
	m.status = uiText("m_status_history_requeued", map[string]any{"Count": len(e.Tasks)}, "Queued for retry; press F9")
}

func pathExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
