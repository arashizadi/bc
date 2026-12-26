package journal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arashizadi/bc/internal/ops"
)

func TestJournal_AppendRecentAndRetryable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "journal.jsonl")
	j := Open(p)
	task := ops.Task{ID: "1", Type: ops.TaskCopy, Sources: []string{"/a"}, Target: "/b", ConflictPolicy: ops.ConflictSkip}
	for _, e := range []Entry{
		{Kind: "copy", Status: StatusOK, Done: 1, Total: 1, Tasks: []ops.Task{task}},
		{Kind: "move", Status: StatusFailed, Error: "boom", Tasks: []ops.Task{task}},
		{Kind: "delete", Status: StatusOK, Paths: []string{"/x"}},
	} {
		if err := j.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	// A corrupt line must not hide the others.
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("{not json\n")
	_ = f.Close()

	got, err := Open(p).Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Kind != "delete" || got[2].Kind != "copy" {
		t.Fatalf("unexpected order/content: %+v", got)
	}
	if !got[1].Retryable() || got[0].Retryable() || got[2].Retryable() {
		t.Fatal("only failed entries with tasks are retryable")
	}
	if got[1].Tasks[0].Target != "/b" {
		t.Fatalf("tasks not round-tripped: %+v", got[1].Tasks)
	}
}

func TestJournal_TrimsWhenLarge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "journal.jsonl")
	j := Open(p)
	j.maxBytes = 2048
	for range 200 {
		if err := j.Append(Entry{Kind: "copy", Status: StatusOK, Paths: []string{"/some/long/path/to/make/lines/bigger"}}); err != nil {
			t.Fatal(err)
		}
	}
	info, _ := os.Stat(p)
	if info.Size() > 4096 {
		t.Fatalf("journal not trimmed: %d bytes", info.Size())
	}
	if got, _ := j.Recent(5); len(got) != 5 {
		t.Fatalf("recent after trim: %d", len(got))
	}
}

func TestUnfinished_StartedWithoutFinalEntry(t *testing.T) {
	j := Open(filepath.Join(t.TempDir(), "journal.jsonl"))
	dead := func(int) bool { return false }
	alive := func(int) bool { return true }
	_ = j.Append(Entry{ID: "a", PID: 4242, Kind: "copy", Status: StatusStarted})
	_ = j.Append(Entry{ID: "b", PID: 4242, Kind: "move", Status: StatusStarted})
	_ = j.Append(Entry{ID: "b", Kind: "move", Status: StatusOK})
	got, err := j.Unfinished(dead)
	if err != nil || len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("Unfinished = %+v, %v", got, err)
	}
	if got, _ := j.Unfinished(alive); len(got) != 0 {
		t.Fatal("a job whose bc is still running is not interrupted")
	}
	recent, _ := j.Recent(10)
	if len(recent) != 2 || recent[0].ID != "b" || recent[0].Status != StatusOK || recent[1].Status != StatusInterrupted {
		t.Fatalf("history should show b as ok and a as interrupted: %+v", recent)
	}
}
