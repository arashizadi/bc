//go:build windows

package safeexec

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if out := os.Getenv("SAFEEXEC_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(os.Args[1:], "\n")), 0o600)
		return
	}
	os.Exit(m.Run())
}

func TestCommand_BatchFilesGetArgumentsUnchanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with space & more")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "tool.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\n\""+exe+"\" %*\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	t.Setenv("SAFEEXEC_OUT", out)
	t.Setenv("NAME", "expanded")
	canary := filepath.Join(dir, "canary")
	args := []string{
		"--goto", `C:\x\a&echo hi>canary.txt`, "a|b", "^c", "50%", "%NAME%", "!NAME!", "(d)", "", `C:\dir with space\`,
		`C:\end\`, "é ü", "a;b,c=d", `say "hi"`, "x&echo.>" + canary,
	}
	cmd := Command(script, args...)
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, b, cmd.SysProcAttr.CmdLine)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(string(b), "\n"); !slices.Equal(got, args) {
		t.Fatalf("got  %q\nwant %q", got, args)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Fatalf("a file name ran a command: %v", ents)
	}
	if err := Command(script, "a\nb").Run(); err == nil {
		t.Fatal("line breaks end the command and must be refused")
	}
}

func TestCommand_ProgramsAreUntouched(t *testing.T) {
	exe, _ := os.Executable()
	if cmd := Command(exe, "a&b"); cmd.SysProcAttr != nil || cmd.Path != exe {
		t.Fatalf("%+v", cmd)
	}
}
