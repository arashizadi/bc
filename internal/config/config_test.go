package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad_Table(t *testing.T) {
	tmpHome := t.TempDir()
	setHomeEnv(t, tmpHome)
	cfgDir := filepath.Join(tmpHome, ".config", "bc")

	tests := []struct {
		name        string
		writeConfig string // path relative to home, "" for none
		env         map[string]string
		assert      func(*testing.T, Config)
	}{
		{
			name: "defaults without config",
			assert: func(t *testing.T, c Config) {
				if c.StartPath != tmpHome || c.SortBy != "name" || c.Language != "en" || c.Source != "defaults+env" {
					t.Fatalf("unexpected defaults: %#v", c)
				}
				if c.UserDataPath != filepath.Join(cfgDir, "userdata.json") || c.SessionPath != filepath.Join(cfgDir, "session.json") {
					t.Fatalf("state paths should live in the config dir: %#v", c)
				}
			},
		},
		{
			name: "env override",
			env:  map[string]string{"BC_SHOW_HIDDEN": "true"},
			assert: func(t *testing.T, c Config) {
				if !c.ShowHidden {
					t.Fatalf("expected show_hidden from env, got %#v", c)
				}
			},
		},
		{
			name: "legacy BM env still honored",
			env:  map[string]string{"BM_SORT_BY": "size"},
			assert: func(t *testing.T, c Config) {
				if c.SortBy != "size" {
					t.Fatalf("expected legacy env, got %#v", c)
				}
			},
		},
		{
			name:        "config file override",
			writeConfig: filepath.Join(".config", "bc", "config.yaml"),
			assert: func(t *testing.T, c Config) {
				if c.SortBy != "time" || c.Source == "defaults+env" {
					t.Fatalf("expected config overrides, got %#v", c)
				}
			},
		},
		{
			name:        "legacy bm config is read",
			writeConfig: filepath.Join(".config", "bm", "config.yaml"),
			assert: func(t *testing.T, c Config) {
				if c.SortBy != "time" {
					t.Fatalf("expected legacy config, got %#v", c)
				}
			},
		},
		{
			name: "relative user data path is anchored to the config dir",
			env:  map[string]string{"BC_USER_DATA_PATH": "ud.json"},
			assert: func(t *testing.T, c Config) {
				if c.UserDataPath != filepath.Join(cfgDir, "ud.json") {
					t.Fatalf("got %q", c.UserDataPath)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			_ = os.RemoveAll(filepath.Join(tmpHome, ".config"))
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if tc.writeConfig != "" {
				p := filepath.Join(tmpHome, tc.writeConfig)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("sort_by: time\nlanguage: en\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			tc.assert(t, cfg)
		})
	}
}

func TestDir_HonorsXDG(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err := Dir()
	if err != nil || got != filepath.Join(xdg, "bc") {
		t.Fatalf("Dir() = %q, %v", got, err)
	}
}

func TestSave_RoundTrip(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SortBy = "type"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.SortBy != "type" {
		t.Fatalf("round trip lost sort_by: %#v", again)
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".config", "bc"))
	for _, e := range entries {
		if e.Name() != "config.yaml" {
			t.Fatalf("unexpected file left behind: %s", e.Name())
		}
	}
}

func setHomeEnv(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range envKeys {
		for _, prefix := range []string{"BC_", "BM_"} {
			key := prefix + upper(k)
			t.Setenv(key, "")
			_ = os.Unsetenv(key)
		}
	}
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func TestLoad_NestedSectionsAndSaveRoundTrip(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	p := filepath.Join(home, ".config", "bc", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	yamlDoc := `
theme:
  preset: high-contrast
  overrides:
    accent: "#ff00ff"
openers:
  ".go":
    terminal: ["nvim"]
  ".mp4":
    terminal: ["ffplay", "-autoexit"]
    fallback_os: true
commands:
  - name: Git status
    key: shift+f1
    run: ["git", "-C", "{dir}", "status"]
    terminal: true
keybindings:
  quit: f10
connections:
  - name: box
    type: ssh
    host: example.internal
`
	if err := os.WriteFile(p, []byte(yamlDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveThemePreset() != "high-contrast" || cfg.Theme.Overrides["accent"] != "#ff00ff" {
		t.Fatalf("theme not loaded: %#v", cfg.Theme)
	}
	if r, ok := cfg.Openers[".go"]; !ok || r.Terminal[0] != "nvim" || !cfg.Openers[".mp4"].FallbackOS {
		t.Fatalf("openers not loaded (dotted keys must survive): %#v", cfg.Openers)
	}
	if len(cfg.Commands) != 1 || cfg.Commands[0].Key != "shift+f1" || !cfg.Commands[0].Terminal {
		t.Fatalf("commands not loaded: %#v", cfg.Commands)
	}
	if cfg.Keybindings["quit"] != "f10" || len(cfg.Connections) != 1 {
		t.Fatalf("keybindings/connections not loaded: %#v", cfg)
	}
	cfg.SortBy = "size"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.SortBy != "size" || len(again.Openers) != 2 || len(again.Commands) != 1 || again.Theme.Overrides["accent"] != "#ff00ff" {
		t.Fatalf("save dropped sections: %#v", again)
	}
}

func TestLoad_UpgradesLegacyPathsAndKeyPath(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	legacy := filepath.Join(home, ".config", "bm")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "session_path: " + filepath.Join(legacy, "session.json") + "\nuser_data_path: .bc-userdata.json\nconnections:\n  - name: pi\n    type: ssh\n    host: h\n    keypath: /k/id_ed25519\n"
	if err := os.WriteFile(filepath.Join(legacy, "config.yaml"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".config", "bc")
	if cfg.SessionPath != filepath.Join(dir, "session.json") || cfg.UserDataPath != filepath.Join(dir, "userdata.json") {
		t.Fatalf("legacy state paths not upgraded: %q %q", cfg.SessionPath, cfg.UserDataPath)
	}
	if len(cfg.Connections) != 1 || cfg.Connections[0].KeyPath != "/k/id_ed25519" {
		t.Fatalf("legacy keypath not recovered: %+v", cfg.Connections)
	}
}

func TestLoad_LenientScalarsAndWarnings(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	dir := filepath.Join(home, ".config", "bc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `show_hidden: "true"
sort_asc: "no"
reduced_motion: yes
sort_by: size
connections:
  - name: pi
    host: h
    port: "2222"
openers:
  ".Go": {terminal: [vim]}
  Makefile: {fallback_os: "true"}
keybindings:
  quit: f10
layouts:
  - name: Mine
    columns: [{weight: "2", rows: 1}]
monitors:
  gpu: [not, a, bool]
layout: grid
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("a bad value must not stop loading: %v", err)
	}
	if !cfg.ShowHidden || cfg.SortAsc || !cfg.ReducedMotion || cfg.SortBy != "size" || cfg.Layout != "grid" {
		t.Fatalf("scalars: %+v", cfg)
	}
	if len(cfg.Connections) != 1 || cfg.Connections[0].Port != 2222 {
		t.Fatalf("quoted port: %+v", cfg.Connections)
	}
	if r, ok := cfg.Openers[".Go"]; !ok || len(r.Terminal) != 1 || !cfg.Openers["Makefile"].FallbackOS {
		t.Fatalf("opener keys keep their case and nested values relax: %+v", cfg.Openers)
	}
	if len(cfg.Layouts) != 1 || cfg.Layouts[0].Columns[0].Weight != 2 {
		t.Fatalf("layouts: %+v", cfg.Layouts)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "bool") {
		t.Fatalf("the wrong-typed gpu value should be one warning: %q", cfg.Warnings)
	}
	if cfg.PersistentGlobalSelection != true || cfg.Language != "en" {
		t.Fatal("absent keys keep their defaults")
	}

	t.Setenv("BC_SHOW_HIDDEN", "maybe")
	cfg, _ = Load()
	if !cfg.ShowHidden || len(cfg.Warnings) != 2 {
		t.Fatalf("an invalid env value is ignored with a warning: %v %q", cfg.ShowHidden, cfg.Warnings)
	}
}

func TestLoad_EmptyAndBrokenFiles(t *testing.T) {
	home := t.TempDir()
	setHomeEnv(t, home)
	clearEnv(t)
	dir := filepath.Join(home, ".config", "bc")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "config.yaml"), nil, 0o644)
	if cfg, err := Load(); err != nil || cfg.SortBy != "name" {
		t.Fatalf("empty file: %v %+v", err, cfg)
	}
	_ = os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("show_hidden: [unclosed"), 0o644)
	if _, err := Load(); err == nil {
		t.Fatal("malformed YAML is an error (the file cannot be understood at all)")
	}
}
