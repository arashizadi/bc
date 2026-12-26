package termpane

import (
	"runtime"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestTerminal_RunsShellAndRendersOutput(t *testing.T) {
	shell := DefaultShell()
	marker := "bc-term-ok"
	term, err := Start(shell, t.TempDir(), 80, 20)
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer term.Close()

	cmd := "echo " + marker
	for _, r := range cmd {
		term.SendKey(uv.Key{Code: r, Text: string(r)})
	}
	term.SendKey(uv.Key{Code: uv.KeyEnter})

	// The output is a line of its own; the typed command may be wrapped by a long prompt.
	printed := func() bool {
		for _, line := range strings.Split(ansi.Strip(term.Render()), "\n") {
			if strings.TrimSpace(line) == marker {
				return true
			}
		}
		return false
	}
	deadline := time.After(20 * time.Second)
	for {
		if printed() {
			break
		}
		select {
		case <-term.Updates:
		case <-time.After(200 * time.Millisecond):
		case <-deadline:
			t.Fatalf("shell output not rendered:\n%s", term.Render())
		}
	}

	term.Resize(100, 30)
	if runtime.GOOS == "windows" {
		for _, r := range "exit" {
			term.SendKey(uv.Key{Code: r, Text: string(r)})
		}
		term.SendKey(uv.Key{Code: uv.KeyEnter})
	} else {
		term.SendKey(uv.Key{Code: 'd', Mod: uv.ModCtrl}) // EOF ends Unix shells
	}
	select {
	case <-term.Exited:
	case <-time.After(20 * time.Second):
		t.Fatal("shell did not exit")
	}
}
