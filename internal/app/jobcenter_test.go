package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

func copyTask(id, src, dst string, policy ops.ConflictPolicy) ops.Task {
	return ops.Task{ID: id, Type: ops.TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: policy}
}

func key(s string) tea.KeyPressMsg {
	if len(s) == 1 {
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	}
	switch s {
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	}
	panic(s)
}

func TestPathsOverlap(t *testing.T) {
	sep := string(filepath.Separator)
	a := filepath.Join(t.TempDir(), "a")
	for _, tc := range []struct {
		x, y string
		want bool
	}{
		{a, a, true},
		{a, a + sep + "b", true},
		{a + sep + "b", a, true},
		{a, a + "b", false},
		{a + sep, a, true},
		{"ssh://h/x/y", "ssh://h/x", true},
		{"ssh://h/x/y", "ssh://h/x/yz", false},
		{"ssh://h/x", "ssh://H/x", false},
		{"", a, false},
	} {
		if got := pathsOverlap(tc.x, tc.y); got != tc.want {
			t.Errorf("pathsOverlap(%q, %q) = %v", tc.x, tc.y, got)
		}
	}
	if runtime.GOOS == "windows" && !pathsOverlap(`C:\Data`, `c:\data\x`) {
		t.Fatal("Windows paths compare without case")
	}
}

func TestJobsConflict(t *testing.T) {
	A, B, T, U := "/s/a", "/s/b", "/t", "/u"
	cases := []struct {
		name string
		a, b ops.Task
		want bool
	}{
		{"same source, different targets", copyTask("1", A, T, ""), copyTask("2", A, U, ""), false},
		{"same target", copyTask("1", A, T, ""), copyTask("2", B, T, ""), true},
		{"move removes what the copy reads", ops.Task{Type: ops.TaskMove, Sources: []string{A}, Target: U}, copyTask("2", A, T, ""), true},
		{"delete inside the copy's target", copyTask("1", A, T, ""), ops.Task{Type: ops.TaskDelete, Sources: []string{T + "/a"}}, true},
		{"unrelated", copyTask("1", A, T, ""), copyTask("2", B, U, ""), false},
		{"archive item counts as the archive", copyTask("1", arcScheme+"/z.zip|x", T, ""), ops.Task{Type: ops.TaskDelete, Sources: []string{"/z.zip"}}, true},
	}
	for _, tc := range cases {
		if got := jobsConflict([]ops.Task{tc.a}, []ops.Task{tc.b}); got != tc.want {
			t.Errorf("%s: conflict=%v", tc.name, got)
		}
	}
}

// jobFixture has two source folders with one file each and two empty targets.
func jobFixture(t *testing.T) (m model, a1, a2, d1, d2 string) {
	t.Helper()
	s1, s2 := t.TempDir(), t.TempDir()
	d1, d2 = t.TempDir(), t.TempDir()
	a1, a2 = filepath.Join(s1, "one.txt"), filepath.Join(s2, "two.txt")
	writeFile(t, a1, "1")
	writeFile(t, a2, "2")
	m = newTestModel(t, s1, d1)
	m.width, m.height = 140, 40
	return m, a1, a2, d1, d2
}

func TestJobs_DisjointRunTogetherOverlappingWaitInOrder(t *testing.T) {
	m, a1, a2, d1, d2 := jobFixture(t)
	m.opsPaused = true // start paused so the jobs can be inspected
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d2, ops.ConflictSkip)})
	if len(m.jobs) != 2 || len(m.jobBacklog) != 0 {
		t.Fatalf("disjoint operations run together: %d running, %d queued", len(m.jobs), len(m.jobBacklog))
	}
	// Deleting what the first job is writing must wait for it, even though the limit
	// (2) is reached anyway; raise the limit to show it is the overlap that holds it.
	m.cfg.ParallelJobs = 4
	del := ops.Task{ID: "t3", Type: ops.TaskDelete, Sources: []string{filepath.Join(d1, "one.txt")}}
	m.startJob("delete", []ops.Task{del})
	if len(m.jobs) != 2 || len(m.jobBacklog) != 1 {
		t.Fatalf("an overlapping operation waits: %d running, %d queued", len(m.jobs), len(m.jobBacklog))
	}
	line := ansi.Strip(m.jobStatusLine())
	if !strings.Contains(line, "2 operations") || !strings.Contains(line, "1 queued") {
		t.Fatalf("status line: %q", line)
	}
	m.togglePause(false)
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(d1, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("the delete ran after the copy finished, so the copied file is gone")
	}
	if b, _ := os.ReadFile(filepath.Join(d2, "two.txt")); string(b) != "2" {
		t.Fatal("second copy missing")
	}
}

func TestJobs_ParallelLimit(t *testing.T) {
	m, a1, a2, d1, d2 := jobFixture(t)
	m.cfg.ParallelJobs = 1
	m.opsPaused = true
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d2, ops.ConflictSkip)})
	if len(m.jobs) != 1 || len(m.jobBacklog) != 1 {
		t.Fatalf("parallel_jobs 1 runs one at a time: %d running, %d queued", len(m.jobs), len(m.jobBacklog))
	}
	m.togglePause(false)
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(d2, "two.txt")); err != nil {
		t.Fatal("the queued job ran after the first")
	}
}

func TestJobCenter_PauseAndCancelOneJob(t *testing.T) {
	m, a1, a2, d1, d2 := jobFixture(t)
	m.opsPaused = true
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d2, ops.ConflictSkip)})
	m.opsPaused = false
	next, _ := m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModAlt})
	m = next.(model)
	if m.prompts.Kind != prompt.KindJobs {
		t.Fatalf("Alt+O opens the job center, got %q", m.prompts.Kind)
	}
	view := ansi.Strip(m.renderJobCenter())
	if !strings.Contains(view, "Copy 1 item") || !strings.Contains(view, "paused") {
		t.Fatalf("job center:\n%s", view)
	}
	for _, k := range []string{"down", "p"} { // resume only the second job
		next, _ = m.Update(key(k))
		m = next.(model)
	}
	first, second := m.jobs[0], m.jobs[1]
	if !first.gate.Paused() || second.gate.Paused() {
		t.Fatalf("P acts on the selected job only: first paused=%v second paused=%v", first.gate.Paused(), second.gate.Paused())
	}
	for _, k := range []string{"up", "x"} { // cancel the first
		next, _ = m.Update(key(k))
		m = next.(model)
	}
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(d1, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("the canceled job copied anyway")
	}
	if _, err := os.Stat(filepath.Join(d2, "two.txt")); err != nil {
		t.Fatal("the other job should finish")
	}
}

func TestCancelKey_WithSeveralJobsOpensJobCenter(t *testing.T) {
	m, a1, a2, d1, d2 := jobFixture(t)
	m.opsPaused = true
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d2, ops.ConflictSkip)})
	m.cancelJob()
	if m.prompts.Kind != prompt.KindJobs {
		t.Fatal("with several jobs, cancel asks which one")
	}
	m.cancelAllJobs()
	pumpJob(t, &m, nil)
}

func TestJob_ObserveRateAndTimeLeft(t *testing.T) {
	j := &opJob{}
	t0 := time.Now()
	j.observe(ops.Progress{TotalBytes: 3000}, t0)
	j.observe(ops.Progress{DoneBytes: 100, TotalBytes: 3000}, t0.Add(100*time.Millisecond)) // too soon to measure
	if j.rate != 0 {
		t.Fatal("rates are measured over at least half a second")
	}
	j.observe(ops.Progress{DoneBytes: 1000, TotalBytes: 3000}, t0.Add(time.Second))
	if j.rate != 1000 || j.remaining() != 2*time.Second || j.speedText() != humanSize(1000)+"/s" {
		t.Fatalf("rate %.0f, left %v, speed %q", j.rate, j.remaining(), j.speedText())
	}
	j.observe(ops.Progress{DoneBytes: 1500, TotalBytes: 3000}, t0.Add(2*time.Second)) // slowed to 500/s
	if j.rate != 0.7*1000+0.3*500 {
		t.Fatalf("smoothed rate %.1f", j.rate)
	}
	items := &opJob{}
	items.observe(ops.Progress{TotalItems: 10}, t0)
	items.observe(ops.Progress{DoneItems: 5, TotalItems: 10}, t0.Add(time.Second))
	if items.remaining() != time.Second || !strings.Contains(items.speedText(), "items/s") {
		t.Fatalf("item rate: left %v speed %q", items.remaining(), items.speedText())
	}
	for d, want := range map[time.Duration]string{65 * time.Second: "1:05", 3725 * time.Second: "1:02:05", 0: "0:00"} {
		if got := clockText(d); got != want {
			t.Errorf("clockText(%v) = %q", d, got)
		}
	}
}

func TestJobs_ConflictQuestionsOneAtATime(t *testing.T) {
	m, a1, a2, d1, d2 := jobFixture(t)
	writeFile(t, filepath.Join(d1, "one.txt"), "old")
	writeFile(t, filepath.Join(d2, "two.txt"), "old")
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictAsk)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d2, ops.ConflictAsk)})
	asked := 0
	pumpJob(t, &m, func(m *model) {
		asked++
		if len(m.pendingAsks) > 1 {
			t.Fatal("at most one question waits behind the one on screen")
		}
		if !strings.Contains(m.prompts.Title, "Copy 1 item") && len(m.jobs) > 1 {
			t.Fatalf("with several jobs the question names its job: %q", m.prompts.Title)
		}
		m.prompts.Selected = 1 // Overwrite
		m.submitConfirmPrompt()
	})
	if asked != 2 {
		t.Fatalf("both jobs should have asked, got %d", asked)
	}
	for _, p := range []string{filepath.Join(d1, "one.txt"), filepath.Join(d2, "two.txt")} {
		if b, _ := os.ReadFile(p); string(b) == "old" {
			t.Fatalf("%s not overwritten", p)
		}
	}
}

func TestJobs_FailureHoldsDependentQueue(t *testing.T) {
	m, _, a2, d1, _ := jobFixture(t)
	missing := filepath.Join(t.TempDir(), "gone.txt")
	m.startJob("direct", []ops.Task{copyTask("t1", missing, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d1, ops.ConflictSkip)}) // same target: waits
	if len(m.jobBacklog) != 1 {
		t.Fatal("the second copy waits for the first")
	}
	pumpJob(t, &m, nil)
	if !m.backlogHeld || len(m.jobBacklog) != 1 {
		t.Fatalf("after a failure the queue is held: held=%v queued=%d status=%q", m.backlogHeld, len(m.jobBacklog), m.status)
	}
	if !strings.Contains(ansi.Strip(m.jobStatusLine()), "on hold") {
		t.Fatalf("status line should say the queue is on hold: %q", m.jobStatusLine())
	}
	m.openJobCenter()
	next, _ := m.Update(key("r"))
	m = next.(model)
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(d1, "two.txt")); err != nil {
		t.Fatal("R resumes the queue")
	}
}

func TestJobCenter_RemoveQueuedOperation(t *testing.T) {
	m, a1, a2, d1, _ := jobFixture(t)
	m.cfg.ParallelJobs = 1
	m.opsPaused = true
	m.startJob("direct", []ops.Task{copyTask("t1", a1, d1, ops.ConflictSkip)})
	m.startJob("direct", []ops.Task{copyTask("t2", a2, d1, ops.ConflictSkip)})
	m.openJobCenter()
	for _, k := range []string{"down", "x"} {
		next, _ := m.Update(key(k))
		m = next.(model)
	}
	if len(m.jobBacklog) != 0 || len(m.jobs) != 1 {
		t.Fatalf("X on a queued operation removes it: %d queued", len(m.jobBacklog))
	}
	m.togglePause(false)
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(d1, "two.txt")); !os.IsNotExist(err) {
		t.Fatal("the removed operation must not run")
	}
}
