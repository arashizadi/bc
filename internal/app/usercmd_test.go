package app

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/prompt"
)

// shellCmd returns argv that prints two lines, fails with exit code 3, or sleeps.
func shellCmd(t *testing.T, what string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("cmd"); err != nil {
			t.Skip("cmd not found")
		}
		switch what {
		case "lines":
			return []string{"cmd", "/c", "echo first&& echo second"}
		case "fail":
			return []string{"cmd", "/c", "echo boom&& exit 3"}
		}
		return []string{"powershell", "-NoProfile", "-Command", "Start-Sleep -Seconds 30"}
	}
	switch what {
	case "lines":
		return []string{"sh", "-c", "echo first; echo second"}
	case "fail":
		return []string{"sh", "-c", "echo boom; exit 3"}
	}
	return []string{"sleep", "30"}
}

// runCmd starts command c and returns the run plus the command that waits for it.
func runCmd(t *testing.T, m *model, c config.UserCommand) (*userCmdRun, tea.Cmd) {
	t.Helper()
	cmd := m.runUserCommand(c)
	if cmd == nil || len(m.cmdRuns) == 0 {
		t.Fatalf("command did not start: %q", m.status)
	}
	return m.cmdRuns[len(m.cmdRuns)-1], cmd
}

func TestUserCommand_OutputExitCodeAndPalette(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	_, cmd := runCmd(t, &m, config.UserCommand{Name: "Lines", Run: shellCmd(t, "lines")})
	done := msgOf[userCommandDoneMsg](t, cmd)
	m.handleUserCommandDone(done)
	r := m.runByID(done.ID)
	if got := strings.Join(r.snapshot(), "|"); !strings.Contains(got, "first") || !strings.Contains(got, "second") {
		t.Fatalf("output = %q", got)
	}
	_, cmd = runCmd(t, &m, config.UserCommand{Name: "Fail", Run: shellCmd(t, "fail")})
	done = msgOf[userCommandDoneMsg](t, cmd)
	m.handleUserCommandDone(done)
	if done.Code != 3 || !strings.Contains(m.status, "exit 3") || !strings.Contains(m.status, "boom") {
		t.Fatalf("exit code not reported: code=%d status=%q", done.Code, m.status)
	}
	m.openUserCommandPalette()
	if m.prompts.Kind != prompt.KindUserCommandPalette || !strings.Contains(m.prompts.Options[0], "Fail") || !strings.Contains(m.prompts.Options[0], "exit 3") {
		t.Fatalf("palette should list recent runs first: %v", m.prompts.Options)
	}
	m.prompts.Selected = 0
	m.submitConfirmPrompt()
	if m.prompts.Kind != prompt.KindFilePreview || !strings.Contains(strings.Join(m.previewLines, "\n"), "boom") {
		t.Fatalf("selecting a run should show its output: %q %v", m.prompts.Kind, m.previewLines)
	}
}

func TestUserCommand_CancelFromOutputView(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	r, cmd := runCmd(t, &m, config.UserCommand{Name: "Sleep", Run: shellCmd(t, "sleep")})
	m.showCommandOutput(r.id)
	start := time.Now()
	if !m.cancelShownCommand() {
		t.Fatal("Ctrl+X in the output view should cancel the command")
	}
	done := msgOf[userCommandDoneMsg](t, cmd)
	if time.Since(start) > 10*time.Second {
		t.Fatalf("cancel took %v", time.Since(start))
	}
	m.handleUserCommandDone(done)
	if !strings.Contains(m.status, "canceled") || !strings.Contains(r.state(), "canceled") {
		t.Fatalf("status=%q state=%q", m.status, r.state())
	}
}

func TestUserCommand_Timeout(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	r, cmd := runCmd(t, &m, config.UserCommand{Name: "Slow", Run: shellCmd(t, "sleep"), Timeout: "300ms"})
	done := msgOf[userCommandDoneMsg](t, cmd)
	m.handleUserCommandDone(done)
	if !strings.Contains(r.state(), "timed out") {
		t.Fatalf("state = %q (err %v)", r.state(), done.Err)
	}
}
