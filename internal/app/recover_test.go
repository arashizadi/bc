package app

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
)

const deadPID = 99999999

func TestRecoverStaging_RenamesWithoutDeleting(t *testing.T) {
	dir := t.TempDir()
	dead := strconv.Itoa(deadPID)
	writeFile(t, filepath.Join(dir, ".a.txt.bc-old-"+dead+"-0"), "old a")  // swap never finished
	writeFile(t, filepath.Join(dir, "b.txt"), "new b")                     // swap finished...
	writeFile(t, filepath.Join(dir, ".b.txt.bc-old-"+dead+"-0"), "old b")  // ...backup left over
	writeFile(t, filepath.Join(dir, ".c.txt.bc-new-"+dead+"-1"), "staged") // never swapped in
	mine := ".d.txt.bc-new-" + strconv.Itoa(os.Getpid()) + "-0"
	writeFile(t, filepath.Join(dir, mine), "running")
	got := recoverStaging(dir)
	if len(got) != 3 {
		t.Fatalf("recovered %v", got)
	}
	for name, want := range map[string]string{
		"a.txt": "old a", "b.txt": "new b", "b (previous).txt": "old b", "c (recovered).txt": "staged", mine: "running",
	} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q (%v), want %q", name, b, err, want)
		}
	}
}

func TestRecoverCmd_FindsInterruptedJobsOnce(t *testing.T) {
	dst := t.TempDir()
	writeFile(t, filepath.Join(dst, ".x.bin.bc-new-"+strconv.Itoa(deadPID)+"-0"), "partial")
	m := newTestModel(t, dst, dst)
	m.record(journal.Entry{ID: "job1", PID: deadPID, Kind: "copy", Status: journal.StatusStarted,
		Tasks: []ops.Task{{Type: ops.TaskCopy, Sources: []string{filepath.Join(t.TempDir(), "x.bin")}, Target: dst}}})
	msg, ok := m.recoverCmd()().(recoveredMsg)
	if !ok || msg.Jobs != 1 || len(msg.Items) != 1 {
		t.Fatalf("msg = %+v", msg)
	}
	m.handleRecovered(msg)
	if _, err := os.Stat(filepath.Join(dst, "x (recovered).bin")); err != nil {
		t.Fatal(err)
	}
	if again := m.recoverCmd()().(recoveredMsg); again.Jobs != 0 {
		t.Fatalf("the notice must appear once, got %+v", again)
	}
	entries, _ := m.journal.Recent(5)
	if len(entries) == 0 || entries[0].Status != journal.StatusInterrupted || !entries[0].Retryable() {
		t.Fatalf("history should list the job as interrupted and retryable: %+v", entries)
	}
}

func TestJob_StartIsJournaledAndClosed(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "A")
	m := newTestModel(t, src, dst)
	cursorTo(t, &m, "a.txt")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if got, _ := m.journal.Unfinished(func(int) bool { return false }); len(got) != 0 {
		t.Fatalf("a finished job must not look interrupted: %+v", got)
	}
}
