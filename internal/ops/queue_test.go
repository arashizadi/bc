package ops

import "testing"

func TestQueueAddAndClear(t *testing.T) {
	var q Queue
	q.Add(TaskCopy, []string{"/a"}, "/b")
	if len(q.Tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(q.Tasks))
	}
	if q.Tasks[0].ConflictPolicy != ConflictSkip {
		t.Fatalf("expected default conflict policy skip, got %q", q.Tasks[0].ConflictPolicy)
	}
	if !q.IsQueued("/a") {
		t.Fatal("expected /a to be queued")
	}
	q.Clear()
	if len(q.Tasks) != 0 {
		t.Fatalf("expected empty queue, got %d", len(q.Tasks))
	}
}

func TestQueueAddWithPolicy(t *testing.T) {
	var q Queue
	q.AddWithPolicy(TaskMove, []string{"/a"}, "/b", ConflictOverwrite)
	if len(q.Tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(q.Tasks))
	}
	if q.Tasks[0].ConflictPolicy != ConflictOverwrite {
		t.Fatalf("expected overwrite policy, got %q", q.Tasks[0].ConflictPolicy)
	}
}
