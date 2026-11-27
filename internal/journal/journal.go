// Package journal keeps an append-only, on-disk record of file operations (RFC I4) so
// outcomes can be inspected and failed work retried after the fact or after a restart.
package journal

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/arash/bc/internal/ops"
)

// Status of a journaled operation.
const (
	StatusOK       = "ok"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

// Entry is one finished operation.
type Entry struct {
	Time    time.Time  `json:"time"`
	Kind    string     `json:"kind"` // "copy", "move", "delete", "command", ...
	Source  string     `json:"source,omitzero"`
	Status  string     `json:"status"`
	Error   string     `json:"error,omitzero"`
	Done    int        `json:"done"`
	Total   int        `json:"total"`
	Elapsed string     `json:"elapsed,omitzero"`
	Tasks   []ops.Task `json:"tasks,omitzero"`
	Paths   []string   `json:"paths,omitzero"`
	// Backup is the folder holding copies of edited files (search & replace), for undo.
	Backup string `json:"backup,omitzero"`
}

// Retryable reports whether the entry's tasks can be queued again. Only copies and moves
// are: a delete is never put back into the paste queue, where F9 would run it unasked.
func (e Entry) Retryable() bool {
	if e.Status == StatusOK || len(e.Tasks) == 0 {
		return false
	}
	for _, t := range e.Tasks {
		if t.Type != ops.TaskCopy && t.Type != ops.TaskMove {
			return false
		}
	}
	return true
}

// Journal appends entries to a JSON-lines file, trimming it when it grows past maxBytes.
type Journal struct {
	path     string
	maxBytes int64
	mu       sync.Mutex
}

// Open returns a journal stored at path (created on first append).
func Open(path string) *Journal {
	return &Journal{path: path, maxBytes: 2 << 20}
}

// Append records e. Failures are returned but never block the caller's operation.
func (j *Journal) Append(e Entry) error {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(j.path), 0o755); err != nil {
		return err
	}
	if info, err := os.Stat(j.path); err == nil && info.Size() > j.maxBytes {
		j.trimLocked()
	}
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// trimLocked keeps the newest half of the file so it never grows without bound.
func (j *Journal) trimLocked() {
	b, err := os.ReadFile(j.path)
	if err != nil {
		return
	}
	cut := len(b) / 2
	if i := bytes.IndexByte(b[cut:], '\n'); i >= 0 {
		_ = os.WriteFile(j.path, b[cut+i+1:], 0o600)
	}
}

// Recent returns up to n entries, newest first. Corrupt lines are skipped.
func (j *Journal) Recent(n int) ([]Entry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f, err := os.Open(j.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var all []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	slices.Reverse(all)
	if len(all) > n {
		all = all[:n]
	}
	return all, sc.Err()
}
