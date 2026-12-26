package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/arashizadi/bc/internal/termpane"
)

// TestE2E_RealTerminal builds bc and drives it inside a real pseudo terminal (ConPTY on
// Windows), so key decoding and rendering are exercised end to end. It is opt-in:
//
//	BC_E2E=1 go test ./internal/app -run E2E -v
func TestE2E_RealTerminal(t *testing.T) {
	if os.Getenv("BC_E2E") == "" {
		t.Skip("set BC_E2E=1 to run the pseudo-terminal end-to-end test")
	}
	bin := filepath.Join(t.TempDir(), "bc")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "../../cmd/bc")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "left", "readme.md"), "# hello from the info pane\n")
	writeFile(t, filepath.Join(root, "right", "data.txt"), "x")
	// TestMain already points XDG_CONFIG_HOME at a temp folder; a temp home keeps the child
	// from reading (legacy) settings of the person running the tests.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	term, err := termpane.Start([]string{bin, filepath.Join(root, "left"), filepath.Join(root, "right")}, root, 150, 36)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()

	screen := func() string { return ansi.Strip(term.Render()) }
	waitFor := func(what string) string {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if s := screen(); strings.Contains(s, what) {
				return s
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; screen:\n%s", what, screen())
		return ""
	}
	key := func(k uv.Key) {
		term.SendKey(k)
		time.Sleep(150 * time.Millisecond)
	}

	s := waitFor("F1 Help")
	if !strings.Contains(s, "Tab 1") || !strings.Contains(s, "readme.md") || !strings.Contains(s, "data.txt") {
		t.Fatalf("tabs or panes missing:\n%s", s)
	}
	t.Logf("start:\n%s", s)

	key(uv.Key{Code: uv.KeyF11, Mod: uv.ModShift}) // tab manager
	waitFor("Tab Manager")
	key(uv.Key{Code: uv.KeyEscape})
	key(uv.Key{Code: uv.KeyF11}) // pane manager
	waitFor("Pane Manager")
	key(uv.Key{Code: uv.KeyInsert})
	s = waitFor("Pane added (3 panes)")
	t.Logf("window manager after add:\n%s", s)
	key(uv.Key{Code: uv.KeyEscape})
	waitFor("panes 3 tiled")

	key(uv.Key{Code: uv.KeyF11, Mod: uv.ModCtrl | uv.ModShift}) // cycle layout -> accordion
	waitFor("panes 3 accordion")

	key(uv.Key{Code: uv.KeyF12, Mod: uv.ModCtrl}) // remove focused pane
	waitFor("panes 2 accordion")

	key(uv.Key{Code: uv.KeyF12, Mod: uv.ModCtrl | uv.ModShift}) // info pane
	waitFor("Info for pane")
	key(uv.Key{Code: uv.KeyDown})
	s = waitFor("Size")
	if !strings.Contains(s, "Modified") {
		t.Fatalf("info pane details missing:\n%s", s)
	}
	t.Logf("info pane:\n%s", s)

	key(uv.Key{Code: uv.KeyF10}) // quit dialog with buttons
	s = waitFor("Yes")
	t.Logf("quit dialog:\n%s", s)
	key(uv.Key{Code: uv.KeyRight})
	key(uv.Key{Code: uv.KeyEnter})
	select {
	case <-term.Exited:
	case <-time.After(10 * time.Second):
		t.Fatalf("bc did not exit; screen:\n%s", screen())
	}
}
