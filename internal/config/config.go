package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arashizadi/bc/internal/atomicfile"
	"github.com/arashizadi/bc/internal/remote"
)

type Config struct {
	StartPath                 string           `yaml:"start_path,omitempty"`
	ShowHidden                bool             `yaml:"show_hidden"`
	SortBy                    string           `yaml:"sort_by,omitempty"`
	SortAsc                   bool             `yaml:"sort_asc"`
	Language                  string           `yaml:"language,omitempty"`
	LogLevel                  string           `yaml:"log_level,omitempty"`
	SessionPath               string           `yaml:"session_path,omitempty"`
	UserDataPath              string           `yaml:"user_data_path,omitempty"`
	ThemePreset               string           `yaml:"theme_preset,omitempty"`
	PersistentGlobalSelection bool             `yaml:"persistent_global_selection"`
	Connections               []remote.Profile `yaml:"connections,omitempty"`

	// Theme selects a preset and per-token color overrides (RFC §11).
	Theme ThemeConfig `yaml:"theme,omitempty"`
	// Openers maps a file extension (".go") or exact file name ("Makefile") to an opener rule.
	Openers map[string]OpenerRule `yaml:"openers,omitempty"`
	// Readers maps a file extension, exact file name, or "*" to the programs that show text
	// without editing it. The default is md-reader.
	Readers map[string]ReaderRule `yaml:"readers,omitempty"`
	// Commands are user-defined actions, typically bound to Shift+F1..F12.
	Commands []UserCommand `yaml:"commands,omitempty"`
	// Keybindings maps an action id (see Preferences > Keyboard) to a key, e.g. quit: "f10".
	Keybindings map[string]string `yaml:"keybindings,omitempty"`
	// Keymap picks a key preset: default, mc (Midnight Commander), tc (Total Commander)
	// or vim. Keybindings above still win over it.
	Keymap string `yaml:"keymap,omitempty"`
	// Layout is the default layout preset name.
	Layout string `yaml:"layout,omitempty"`
	// Layouts are grid layout templates saved from the Pane Manager.
	Layouts []GridLayout `yaml:"layouts,omitempty"`
	// ReducedMotion disables decorative animation and shadows.
	ReducedMotion bool          `yaml:"reduced_motion,omitempty"`
	Monitors      MonitorConfig `yaml:"monitors,omitempty"`
	AI            AIConfig      `yaml:"ai,omitempty"`
	// Notify says how a long job that finished in the background is announced: auto
	// (terminal and system), terminal, system, or off.
	Notify string `yaml:"notify,omitempty"`
	// VerifyCopies re-reads each copied file and compares it with its source (slower).
	VerifyCopies bool `yaml:"verify_copies,omitempty"`
	// ParallelJobs is how many operations may run at once (default 2, 1 to 8).
	ParallelJobs int `yaml:"parallel_jobs,omitempty"`
	// Plugins controls plugins found under <config dir>/plugins.
	Plugins PluginsConfig `yaml:"plugins,omitempty"`
	// ProtectedPaths are extra folders that need their name typed before they are deleted
	// and are never moved or renamed (system folders and the home folder always are).
	ProtectedPaths []string `yaml:"protected_paths,omitempty"`
	// Tools overrides discovery of external binaries (ffprobe, ffmpeg, chafa, pdftotext, nvidia-smi).
	Tools map[string]string `yaml:"tools,omitempty"`

	Source string `yaml:"-"`
	// Warnings lists config values that were ignored (wrong type), for the log and doctor.
	Warnings []string `yaml:"-"`
	// StartPaths come from the command line (left, right); they override the saved session.
	StartPaths []string `yaml:"-"`
	// CwdFile (--cwd-file) receives the active folder on exit, for "bc shell-init" wrappers.
	CwdFile string `yaml:"-"`
	// StartWorkspace (--workspace) opens a saved workspace at start.
	StartWorkspace string `yaml:"-"`
	// ReportCwd tells the terminal bc's folder (OSC 7) so new tabs open there (default on).
	ReportCwd *bool `yaml:"report_cwd,omitempty"`
	// Git shows git status marks and the branch for folders in a work tree (default on).
	Git *bool `yaml:"git,omitempty"`
	// SearchBackend picks content search: "auto" (ripgrep when installed), "rg", "builtin".
	SearchBackend string `yaml:"search_backend,omitempty"`
}

// MaxParallelJobs is how many operations may run at once.
func (c Config) MaxParallelJobs() int {
	if c.ParallelJobs <= 0 {
		return 2
	}
	return min(c.ParallelJobs, 8)
}

// ShowsGit reports whether git status is shown.
func (c Config) ShowsGit() bool { return c.Git == nil || *c.Git }

// ReportsCwd reports whether bc tells the terminal its current folder.
func (c Config) ReportsCwd() bool { return c.ReportCwd == nil || *c.ReportCwd }

// GridLayout arranges panes in columns; each column stacks one or more panes, like
// Windows snap layouts. Panes fill the columns left to right, top to bottom.
type GridLayout struct {
	Name    string       `yaml:"name"`
	Columns []GridColumn `yaml:"columns"`
}

// GridColumn is one column of a grid layout.
type GridColumn struct {
	Weight int `yaml:"weight"` // relative width (1-4)
	Rows   int `yaml:"rows"`   // panes stacked in the column (1-4)
}

type ThemeConfig struct {
	Preset string `yaml:"preset,omitempty"`
	// InheritTerminalColors forces the "terminal" preset (RFC §10 example key).
	InheritTerminalColors bool              `yaml:"inherit_terminal_colors,omitempty"`
	Overrides             map[string]string `yaml:"overrides,omitempty"`
}

// OpenerRule describes how files matching a key are opened.
type OpenerRule struct {
	// Terminal runs this command (argv; "{path}" is replaced, or the path is appended)
	// in the terminal, suspending bc while it runs.
	Terminal []string `yaml:"terminal,omitempty"`
	// Command starts this command detached (GUI apps), same placeholder rules.
	Command []string `yaml:"command,omitempty"`
	// FallbackOS opens with the OS default opener when the command is not installed.
	FallbackOS bool `yaml:"fallback_os,omitempty"`
}

// ReaderRule names the programs that show matching text files without editing them. What a
// rule leaves out comes from the next matching rule (name, extension, "*"), then from the
// default, md-reader.
type ReaderRule struct {
	// Preview prints the file for the preview window and the info pane. It gets the text on
	// standard input, or the file with "{path}"; "{width}" and "{style}" (dark or light) say
	// how to render it. ["builtin"] is bc's own rendering.
	Preview []string `yaml:"preview,omitempty"`
	// Terminal opens the file read-only in the terminal ("{path}" is replaced, or the path is
	// appended). ["editor"] is $VISUAL or $EDITOR in its read-only mode.
	Terminal []string `yaml:"terminal,omitempty"`
	// Command opens the file in a program with its own window.
	Command []string `yaml:"command,omitempty"`
}

// UserCommand is a user-defined action (RFC G7).
type UserCommand struct {
	Name string `yaml:"name"`
	// Key binds the command, e.g. "shift+f1".
	Key string `yaml:"key,omitempty"`
	// Run is the argv. Placeholders: {path} cursor item, {paths} all selected items (expands
	// to several arguments), {dir} active folder, {other} other pane folder, {name} item name.
	Run []string `yaml:"run"`
	// Terminal runs the command in the foreground terminal (interactive tools).
	Terminal bool `yaml:"terminal,omitempty"`
	// Confirm asks before running.
	Confirm bool `yaml:"confirm,omitempty"`
	// Timeout stops a background command that runs longer, e.g. "10m" (default: none).
	Timeout string `yaml:"timeout,omitempty"`
	// Plugin and PluginDir name the plugin a command came from ({plugin} is its folder).
	Plugin    string `yaml:"-"`
	PluginDir string `yaml:"-"`
}

// PluginsConfig controls plugins (folders with a plugin.yaml under <config dir>/plugins).
type PluginsConfig struct {
	// Disabled lists plugins (by name or folder) that are not loaded.
	Disabled []string `yaml:"disabled,omitempty"`
}

type MonitorConfig struct {
	GPU bool `yaml:"gpu,omitempty"`
}

// AIConfig configures the AI chat utility tab.
type AIConfig struct {
	// Provider is "anthropic" or "" (placeholder/offline).
	Provider string `yaml:"provider,omitempty"`
	Model    string `yaml:"model,omitempty"`
	// APIKeyEnv names the environment variable holding the API key (never store keys in config).
	APIKeyEnv string `yaml:"api_key_env,omitempty"`
	// ShareFolder sends the active folder's path with each message so answers can refer to
	// it (default true). The chat header always shows what is shared; Ctrl+F toggles it.
	ShareFolder *bool `yaml:"share_folder,omitempty"`
}

// SharesFolder reports whether AI messages include the active folder's path.
func (a AIConfig) SharesFolder() bool { return a.ShareFolder == nil || *a.ShareFolder }

// EffectiveThemePreset resolves the theme preset from the nested and legacy flat keys.
func (c Config) EffectiveThemePreset() string {
	switch {
	case c.Theme.InheritTerminalColors:
		return "terminal"
	case c.Theme.Preset != "":
		return c.Theme.Preset
	}
	return c.ThemePreset
}

// Dir returns the bc configuration directory: $XDG_CONFIG_HOME/bc, else ~/.config/bc.
func Dir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "bc"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "bc"), nil
}

// legacyDir is the configuration directory used before the bm -> bc rename.
func legacyDir(home string) string {
	return filepath.Join(home, ".config", "bm")
}

// upgradeLegacy repairs values written by pre-rename builds: state paths pinned to the old
// bm directory or to the launch directory, and connection key paths saved as "keypath".
func upgradeLegacy(cfg *Config, legacyKeyPaths map[int]string, home, dir string) {
	if cfg.SessionPath == filepath.Join(legacyDir(home), "session.json") {
		cfg.SessionPath = filepath.Join(dir, "session.json")
	}
	if cfg.UserDataPath == ".bc-userdata.json" {
		cfg.UserDataPath = filepath.Join(dir, "userdata.json")
	}
	for i, kp := range legacyKeyPaths {
		if i < len(cfg.Connections) && cfg.Connections[i].KeyPath == "" {
			cfg.Connections[i].KeyPath = kp
		}
	}
}

func anchor(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// migrateLegacy copies state written by older builds into the new config dir once.
func migrateLegacy(home, dir string) {
	copies := [][2]string{
		{filepath.Join(legacyDir(home), "session.json"), filepath.Join(dir, "session.json")},
		{filepath.Join(legacyDir(home), "config.yaml"), filepath.Join(dir, "config.yaml")},
	}
	if wd, err := os.Getwd(); err == nil {
		copies = append(copies, [2]string{filepath.Join(wd, ".bc-userdata.json"), filepath.Join(dir, "userdata.json")})
	}
	for _, c := range copies {
		if _, err := os.Stat(c[1]); err == nil {
			continue
		}
		data, err := os.ReadFile(c[0])
		if err != nil {
			continue
		}
		_ = atomicfile.WriteFile(c[1], data, 0o644)
	}
}
