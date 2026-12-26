package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arashizadi/bc/internal/remote"
)

func TestSaveSession_DoesNotWriteConfigYAML(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.ShowHidden = true // runtime state lives in the session file, not config.yaml
	m.saveSession()
	if _, err := os.Stat(filepath.Join(xdg, "bc", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("quitting must not write config.yaml (err=%v)", err)
	}
}

func TestSaveConfigKeys_WritesOnlyConnections(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path := filepath.Join(xdg, "bc", "config.yaml")
	writeFile(t, path, "# mine\nsort_by: name\n")
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.Connections = []remote.Profile{{Name: "box", Type: "ssh", Host: "box.lan"}}
	m.saveConfigKeys("connections")
	b, _ := os.ReadFile(path)
	if got := string(b); got != "# mine\nsort_by: name\nconnections:\n  - name: box\n    type: ssh\n    host: box.lan\n" {
		t.Fatalf("config.yaml =\n%s", got)
	}
}
