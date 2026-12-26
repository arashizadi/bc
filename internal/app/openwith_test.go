package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/remote"
)

func captureStart(t *testing.T) *[]string {
	t.Helper()
	var got []string
	prevStart, prevLook := startDetached, lookFirst
	startDetached = func(dir string, argv ...string) error { got = append([]string{dir}, argv...); return nil }
	lookFirst = func(names ...string) (string, bool) { return names[0], true }
	t.Cleanup(func() { startDetached, lookFirst = prevStart, prevLook })
	return &got
}

func TestOpenInCode_FileFolderAndRemote(t *testing.T) {
	got := captureStart(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "main.go")
	m.openInCode()
	if strings.Join((*got)[1:], " ") != "code --goto "+filepath.Join(root, "main.go") {
		t.Fatalf("file: %v", *got)
	}
	m, prof, _ := remoteFixtureModel(t)
	m.panes[m.activePane].Path = buildSSHPanePath(connectionKey(prof), "/srv/app")
	m.panes[m.activePane].Entries = nil
	m.openInCode()
	if j := strings.Join((*got)[1:], " "); !strings.HasPrefix(j, "code --remote ssh-remote+bc@") || !strings.HasSuffix(j, " /srv/app") {
		t.Fatalf("remote: %v", *got)
	}
}

func TestTerminalHere_UsesTheFolder(t *testing.T) {
	got := captureStart(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.txt"), "x")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "f.txt") // a file: its folder
	m.openTerminalHere()
	if len(*got) == 0 || (*got)[0] != root {
		t.Fatalf("started %v", *got)
	}
	if runtime.GOOS == "windows" && !strings.Contains(strings.Join(*got, " "), "-d "+root) {
		t.Fatalf("Windows Terminal should get the folder: %v", *got)
	}
}

// remoteFixtureModel returns a model with an SSH connection profile (no server needed).
func remoteFixtureModel(t *testing.T) (model, remote.Profile, struct{}) {
	t.Helper()
	m := newTestModel(t, t.TempDir(), t.TempDir())
	prof := remote.Profile{Name: "box", Type: "ssh", Host: "box.lan", User: "bc"}
	m.cfg.Connections = append(m.cfg.Connections, prof)
	return m, prof, struct{}{}
}
