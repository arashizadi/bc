package app

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCwdFile_WrittenOnExit(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	m.cfg.CwdFile = filepath.Join(t.TempDir(), "cwd")
	m.saveSession()
	if b, err := os.ReadFile(m.cfg.CwdFile); err != nil || string(b) != root {
		t.Fatalf("cwd file = %q, %v", b, err)
	}
}

func TestCwdSequence(t *testing.T) {
	host, _ := os.Hostname()
	if runtime.GOOS == "windows" {
		got := cwdSequence(`C:\Users\me\my docs`, true)
		want := "\x1b]7;file://" + host + "/C:/Users/me/my%20docs\x1b\\" + "\x1b]9;9;" + `C:\Users\me\my docs` + "\x1b\\"
		if got != want {
			t.Fatalf("got %q\nwant %q", got, want)
		}
		return
	}
	if got := cwdSequence("/home/me/my docs", false); got != "\x1b]7;file://"+host+"/home/me/my%20docs\x1b\\" {
		t.Fatalf("got %q", got)
	}
}

func TestCwdReport_OncePerChange(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	if m.cwdReportCmd() == nil {
		t.Fatal("the first folder should be reported")
	}
	if m.cwdReportCmd() != nil {
		t.Fatal("an unchanged folder is not reported again")
	}
	off := false
	m.cfg.ReportCwd = &off
	m.navigateTo(m.active(), t.TempDir(), true)
	if m.cwdReportCmd() != nil {
		t.Fatal("report_cwd: false turns it off")
	}
}

func TestShellInit(t *testing.T) {
	for _, shell := range []string{"pwsh", "bash", "zsh", "fish"} {
		var out bytes.Buffer
		cmd := newShellInitCmd()
		cmd.SetOut(&out)
		cmd.SetArgs([]string{shell})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s: %v", shell, err)
		}
		if s := out.String(); !strings.Contains(s, "bcd") || !strings.Contains(s, "--cwd-file") {
			t.Fatalf("%s wrapper:\n%s", shell, s)
		}
	}
	cmd := newShellInitCmd()
	cmd.SetArgs([]string{"tcsh"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if cmd.Execute() == nil {
		t.Fatal("unknown shells are refused")
	}
}
