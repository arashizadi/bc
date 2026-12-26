// Package plugin loads bc plugins: folders under <config dir>/plugins, each holding a
// plugin.yaml manifest that adds commands (like config.yaml "commands:"), previewers
// (a command whose output is the preview of matching files) and hooks (commands run
// after an operation finishes).
//
// A plugin is trusted like config.yaml: it runs the programs it names, with the
// permissions of the user. Placeholders such as {path} are passed as separate
// arguments; a plugin must not paste them into a shell command line (sh -c, pwsh
// -Command), where a crafted file name could run code. Scripts read the same values from
// BC_* environment variables instead.
package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/arashizadi/bc/internal/config"
	"go.yaml.in/yaml/v3"
)

// ManifestName is the file that makes a folder a plugin.
const ManifestName = "plugin.yaml"

// Manifest is one plugin.
type Manifest struct {
	Name        string               `yaml:"name"`
	Description string               `yaml:"description,omitempty"`
	Version     string               `yaml:"version,omitempty"`
	Commands    []config.UserCommand `yaml:"commands,omitempty"`
	Previewers  []Previewer          `yaml:"previewers,omitempty"`
	Hooks       []Hook               `yaml:"hooks,omitempty"`
	// Dir is the plugin's folder ({plugin} in commands).
	Dir string `yaml:"-"`
}

// Previewer shows a command's output as the preview of files whose name matches.
type Previewer struct {
	// Match lists file name patterns ("*.json", "Dockerfile"), matched without case.
	Match []string `yaml:"match"`
	Run   []string `yaml:"run"`
	// Timeout bounds the command (default 3s).
	Timeout string `yaml:"timeout,omitempty"`
}

// Hook runs a command after operations finish.
type Hook struct {
	// On lists operation kinds: copy, move, delete, trash, extract, zip, or "*" for all.
	On  []string `yaml:"on"`
	Run []string `yaml:"run"`
	// Timeout bounds the command (default 1m).
	Timeout string `yaml:"timeout,omitempty"`
}

// HookEvents are the operation kinds hooks can name.
var HookEvents = []string{"copy", "move", "delete", "trash", "extract", "zip"}

// Matches reports whether a previewer applies to a file name.
func (p Previewer) Matches(name string) bool {
	name = strings.ToLower(filepath.Base(name))
	for _, pat := range p.Match {
		if ok, err := filepath.Match(strings.ToLower(pat), name); err == nil && ok {
			return true
		}
	}
	return false
}

// TimeoutOr parses a timeout, falling back to def.
func TimeoutOr(s string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil && d > 0 {
		return d
	}
	return def
}

// Fires reports whether the hook runs for an operation kind.
func (h Hook) Fires(kind string) bool {
	return slices.Contains(h.On, "*") || slices.Contains(h.On, kind)
}

// LoadAll reads every plugin under dir, in name order. disabled names are skipped.
// Problems with one plugin are returned without stopping the others.
func LoadAll(dir string, disabled []string) ([]Manifest, []error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{fmt.Errorf("plugins: %w", err)}
	}
	var out []Manifest
	var errs []error
	names := map[string]bool{}
	for _, e := range entries { // ReadDir sorts by name
		if !e.IsDir() {
			continue
		}
		pdir := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(filepath.Join(pdir, ManifestName))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("plugin %s: %w", e.Name(), err))
			continue
		}
		m, err := Parse(b)
		if err != nil {
			errs = append(errs, fmt.Errorf("plugin %s: %w", e.Name(), err))
			continue
		}
		if m.Name == "" {
			m.Name = e.Name()
		}
		if slices.Contains(disabled, m.Name) || slices.Contains(disabled, e.Name()) {
			continue
		}
		if names[m.Name] {
			errs = append(errs, fmt.Errorf("plugin %s: another plugin already uses the name %q", e.Name(), m.Name))
			continue
		}
		names[m.Name] = true
		m.Dir = pdir
		out = append(out, m)
	}
	return out, errs
}

// Parse reads and checks a manifest. Unknown fields are errors, so a typo does not
// silently disable part of a plugin.
func Parse(b []byte) (Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", ManifestName, err)
	}
	var problems []string
	for i, c := range m.Commands {
		if c.Name == "" || len(c.Run) == 0 || c.Run[0] == "" {
			problems = append(problems, fmt.Sprintf("commands[%d] needs a name and run", i))
		}
	}
	for i, p := range m.Previewers {
		if len(p.Match) == 0 || len(p.Run) == 0 || p.Run[0] == "" {
			problems = append(problems, fmt.Sprintf("previewers[%d] needs match and run", i))
		}
		for _, pat := range p.Match {
			if _, err := filepath.Match(pat, ""); err != nil {
				problems = append(problems, fmt.Sprintf("previewers[%d]: bad pattern %q", i, pat))
			}
		}
	}
	for i, h := range m.Hooks {
		if len(h.On) == 0 || len(h.Run) == 0 || h.Run[0] == "" {
			problems = append(problems, fmt.Sprintf("hooks[%d] needs on and run", i))
		}
		for _, ev := range h.On {
			if ev != "*" && !slices.Contains(HookEvents, ev) {
				problems = append(problems, fmt.Sprintf("hooks[%d]: unknown event %q (use %s or *)", i, ev, strings.Join(HookEvents, ", ")))
			}
		}
	}
	if len(problems) > 0 {
		return Manifest{}, errors.New(strings.Join(problems, "; "))
	}
	return m, nil
}
