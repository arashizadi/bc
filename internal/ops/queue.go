package ops

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"
)

var taskSeq atomic.Uint64

type TaskType string

const (
	TaskCopy TaskType = "copy"
	TaskMove TaskType = "move"
)

type ConflictPolicy string

const (
	ConflictSkip      ConflictPolicy = "skip"
	ConflictOverwrite ConflictPolicy = "overwrite"
	ConflictRename    ConflictPolicy = "rename"
	ConflictAsk       ConflictPolicy = "ask"
)

type Task struct {
	ID             string         `json:"id"`
	Type           TaskType       `json:"type"`
	Sources        []string       `json:"sources"`
	Target         string         `json:"target"`
	ConflictPolicy ConflictPolicy `json:"conflict_policy"`
	AddedAt        time.Time      `json:"added_at,omitzero"`
}

// Requeued returns a copy of t with a fresh ID, for retrying journaled work. A retry
// runs later, when the destination may hold newer edits, so "overwrite" becomes "ask".
func (t Task) Requeued() Task {
	t.ID = fmt.Sprintf("%d-%d", time.Now().UnixNano(), taskSeq.Add(1))
	t.AddedAt = time.Now()
	t.Sources = append([]string(nil), t.Sources...)
	if t.ConflictPolicy == ConflictOverwrite {
		t.ConflictPolicy = ConflictAsk
	}
	return t
}

// Without returns the sources of t that are not in done (in their original order).
func (t Task) Without(done []string) []string {
	if len(done) == 0 {
		return append([]string(nil), t.Sources...)
	}
	skip := make(map[string]struct{}, len(done))
	for _, d := range done {
		skip[d] = struct{}{}
	}
	out := make([]string, 0, len(t.Sources))
	for _, s := range t.Sources {
		if _, ok := skip[s]; !ok {
			out = append(out, s)
		}
	}
	return out
}

type Queue struct {
	Tasks []Task
}

// Add appends a task to the queue using the default conflict policy.
func (q *Queue) Add(t TaskType, sources []string, target string) {
	q.AddWithPolicy(t, sources, target, ConflictSkip)
}

// AddWithPolicy appends a task to the queue using an explicit conflict policy.
func (q *Queue) AddWithPolicy(t TaskType, sources []string, target string, policy ConflictPolicy) {
	if policy == "" {
		policy = ConflictSkip
	}
	q.Tasks = append(q.Tasks, Task{
		ID:             fmt.Sprintf("%d-%d", time.Now().UnixNano(), taskSeq.Add(1)),
		Type:           t,
		Sources:        append([]string(nil), sources...),
		Target:         target,
		ConflictPolicy: policy,
		AddedAt:        time.Now(),
	})
}

// Clear removes all queued tasks.
func (q *Queue) Clear() {
	q.Tasks = nil
}

// IsQueued reports whether the given source path exists in any queued task.
func (q *Queue) IsQueued(path string) bool {
	for _, t := range q.Tasks {
		for _, src := range t.Sources {
			if samePath(src, path) {
				return true
			}
		}
	}
	return false
}

func samePath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	return ca == cb
}
