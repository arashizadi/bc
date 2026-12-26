package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/remote"
)

const userConfig = `# My bc settings — hand-written, keep my notes!
show_hidden: false   # I like it clean

sort_by: [not, a, string]

connections:
  # the box under my desk
  - name: box   # main one
    type: ssh
    host: box.lan

# themes below
theme:
  preset: nord
`

func writeUserConfig(t *testing.T, content string) (home, path string) {
	t.Helper()
	home = t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	path = filepath.Join(home, ".config", "bc", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func TestSaveKeys_EditsOnlyTheNamedKey(t *testing.T) {
	_, path := writeUserConfig(t, userConfig)
	t.Setenv("BC_SHOW_HIDDEN", "true") // a one-off override must never be persisted
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShowHidden {
		t.Fatal("env override should apply in memory")
	}
	cfg.Connections = append(cfg.Connections, remote.Profile{Name: "pi", Type: "ssh", Host: "pi.local"})
	if err := SaveKeys(cfg, "connections"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	for _, keep := range []string{
		"# My bc settings — hand-written, keep my notes!\nshow_hidden: false   # I like it clean\n\nsort_by: [not, a, string]\n\n",
		"# the box under my desk",
		"# main one",
		"\n# themes below\ntheme:\n  preset: nord\n",
	} {
		if !strings.Contains(got, keep) {
			t.Fatalf("lost %q from:\n%s", keep, got)
		}
	}
	for _, never := range []string{"session_path", "user_data_path", "show_hidden: true", "sort_asc"} {
		if strings.Contains(got, never) {
			t.Fatalf("wrote %q into the user's file:\n%s", never, got)
		}
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Connections) != 2 || again.Connections[1].Host != "pi.local" {
		t.Fatalf("connections = %+v", again.Connections)
	}
}

func TestSaveKeys_RemovesEmptyKeyAndKeepsNeighbours(t *testing.T) {
	_, path := writeUserConfig(t, userConfig)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections = nil
	if err := SaveKeys(cfg, "connections"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	if strings.Contains(got, "connections") || strings.Contains(got, "box.lan") {
		t.Fatalf("connections should be gone:\n%s", got)
	}
	if !strings.Contains(got, "# themes below\ntheme:\n  preset: nord\n") || !strings.HasPrefix(got, "# My bc settings") {
		t.Fatalf("neighbours changed:\n%s", got)
	}
}

func TestSaveKeys_AddsMissingKeyAndCreatesFile(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Layouts = []GridLayout{{Name: "Two", Columns: []GridColumn{{Weight: 1, Rows: 1}, {Weight: 1, Rows: 2}}}}
	if err := SaveKeys(cfg, "layouts"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".config", "bc", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "layouts:\n") || strings.Contains(string(b), "session_path") {
		t.Fatalf("new file should hold only the saved key:\n%s", b)
	}
}

func TestSaveKeys_LeavesInvalidYAMLAlone(t *testing.T) {
	bad := "connections: [unclosed\n# keep me\n"
	_, path := writeUserConfig(t, bad)
	cfg := Config{Connections: []remote.Profile{{Name: "x", Host: "x"}}}
	if err := SaveKeys(cfg, "connections"); err == nil {
		t.Fatal("expected an error for invalid YAML")
	}
	if b, _ := os.ReadFile(path); string(b) != bad {
		t.Fatalf("invalid file must not be touched:\n%s", b)
	}
}

func TestSaveKeys_KeepsCRLF(t *testing.T) {
	_, path := writeUserConfig(t, strings.ReplaceAll(userConfig, "\n", "\r\n"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections = append(cfg.Connections, remote.Profile{Name: "pi", Host: "pi.local"})
	if err := SaveKeys(cfg, "connections"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if strings.Count(string(b), "\n") != strings.Count(string(b), "\r\n") {
		t.Fatalf("mixed line endings:\n%q", b)
	}
}

func TestSaveKeys_NoChangeNoWrite(t *testing.T) {
	_, path := writeUserConfig(t, userConfig)
	before, _ := os.Stat(path)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveKeys(cfg); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("saving no keys must not rewrite the file")
	}
}
