package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Load reads bc configuration: built-in defaults, then config.yaml (from the bc config
// directory, else the legacy bm directory), then BC_<KEY> environment variables (BM_<KEY>
// as a fallback). Values of the wrong type are reported in Warnings and ignored, so a
// typo in config.yaml never prevents bc from starting.
func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("resolve home dir: %w", err)
	}
	dir, err := Dir()
	if err != nil {
		return Config{}, err
	}
	migrateLegacy(home, dir)

	cfg := defaults(home, dir)
	cfg.Source = "defaults+env"
	var legacyKeyPaths map[int]string
	for _, candidate := range []string{filepath.Join(dir, "config.yaml"), filepath.Join(legacyDir(home), "config.yaml")} {
		b, err := os.ReadFile(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Config{}, fmt.Errorf("read config: %w", err)
		}
		warnings, keyPaths, err := decodeYAML(b, &cfg)
		if err != nil {
			return Config{}, fmt.Errorf("read config %s: %w", candidate, err)
		}
		cfg.Warnings = append(cfg.Warnings, warnings...)
		cfg.Source = candidate
		legacyKeyPaths = keyPaths
		break
	}
	applyEnv(&cfg)
	upgradeLegacy(&cfg, legacyKeyPaths, home, dir)
	// Relative state paths are anchored to the config dir, never to the launch directory.
	cfg.SessionPath = anchor(dir, cfg.SessionPath)
	cfg.UserDataPath = anchor(dir, cfg.UserDataPath)
	return cfg, nil
}

func defaults(home, dir string) Config {
	return Config{
		StartPath:                 home,
		SortBy:                    "name",
		SortAsc:                   true,
		Language:                  "en",
		LogLevel:                  "info",
		SessionPath:               filepath.Join(dir, "session.json"),
		UserDataPath:              filepath.Join(dir, "userdata.json"),
		ThemePreset:               "minimal-dark",
		PersistentGlobalSelection: true,
		Layout:                    "dual",
	}
}

// decodeYAML decodes b over cfg (keys that are absent keep their defaults). It returns
// warnings for values that could not be used, and connection key paths stored under the
// pre-rename "keypath" key.
func decodeYAML(b []byte, cfg *Config) (warnings []string, keyPaths map[int]string, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Content) == 0 {
		return nil, nil, nil // empty file
	}
	root := doc.Content[0]
	relaxScalars(root, reflect.TypeOf(*cfg))
	if err := root.Decode(cfg); err != nil {
		var te *yaml.TypeError
		if !errors.As(err, &te) {
			return nil, nil, err
		}
		// yaml decodes every field it can and reports the rest.
		warnings = append(warnings, te.Errors...)
	}
	return warnings, legacyKeyPathsOf(root), nil
}

// relaxScalars lets quoted values stand in for booleans and numbers (`show_hidden: "true"`,
// `port: "22"`), as hand-written YAML often has them. It walks the document alongside the
// Go type and retags such scalars.
func relaxScalars(n *yaml.Node, t reflect.Type) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch n.Kind {
	case yaml.MappingNode:
		switch t.Kind() {
		case reflect.Struct:
			for i := 0; i+1 < len(n.Content); i += 2 {
				if f, ok := fieldByYAMLName(t, n.Content[i].Value); ok {
					relaxScalars(n.Content[i+1], f.Type)
				}
			}
		case reflect.Map:
			for i := 0; i+1 < len(n.Content); i += 2 {
				relaxScalars(n.Content[i+1], t.Elem())
			}
		}
	case yaml.SequenceNode:
		if t.Kind() == reflect.Slice {
			for _, c := range n.Content {
				relaxScalars(c, t.Elem())
			}
		}
	case yaml.ScalarNode:
		if n.Tag != "!!str" {
			return
		}
		v := strings.TrimSpace(n.Value)
		switch t.Kind() {
		case reflect.Bool:
			if b, err := strconv.ParseBool(v); err == nil {
				n.Tag, n.Value, n.Style = "!!bool", strconv.FormatBool(b), 0
			}
		case reflect.Int, reflect.Int64, reflect.Int32:
			if _, err := strconv.Atoi(v); err == nil {
				n.Tag, n.Value, n.Style = "!!int", v, 0
			}
		}
	}
}

func fieldByYAMLName(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag == name || (tag == "" && strings.EqualFold(f.Name, name)) {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// legacyKeyPathsOf finds connections that still use the pre-rename "keypath" key.
func legacyKeyPathsOf(root *yaml.Node) map[int]string {
	if root.Kind != yaml.MappingNode {
		return nil
	}
	var out map[int]string
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "connections" || root.Content[i+1].Kind != yaml.SequenceNode {
			continue
		}
		for idx, item := range root.Content[i+1].Content {
			for j := 0; j+1 < len(item.Content); j += 2 {
				if item.Content[j].Value == "keypath" {
					if out == nil {
						out = map[int]string{}
					}
					out[idx] = item.Content[j+1].Value
				}
			}
		}
	}
	return out
}

// envKeys can be set as BC_<KEY>, with the pre-rename BM_<KEY> honored as a fallback.
// Empty variables are treated as unset.
var envKeys = []string{
	"start_path", "show_hidden", "sort_by", "sort_asc", "language", "log_level",
	"session_path", "user_data_path", "theme_preset", "persistent_global_selection",
	"layout", "reduced_motion",
}

func applyEnv(cfg *Config) {
	strs := map[string]*string{
		"start_path": &cfg.StartPath, "sort_by": &cfg.SortBy, "language": &cfg.Language,
		"log_level": &cfg.LogLevel, "session_path": &cfg.SessionPath, "user_data_path": &cfg.UserDataPath,
		"theme_preset": &cfg.ThemePreset, "layout": &cfg.Layout,
	}
	bools := map[string]*bool{
		"show_hidden": &cfg.ShowHidden, "sort_asc": &cfg.SortAsc,
		"persistent_global_selection": &cfg.PersistentGlobalSelection, "reduced_motion": &cfg.ReducedMotion,
	}
	lookup := func(key string) (string, bool) {
		up := strings.ToUpper(key)
		for _, name := range []string{"BC_" + up, "BM_" + up} {
			if v := os.Getenv(name); v != "" {
				return v, true
			}
		}
		return "", false
	}
	for _, k := range envKeys {
		v, ok := lookup(k)
		if !ok {
			continue
		}
		if p, isStr := strs[k]; isStr {
			*p = v
			continue
		}
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("BC_%s: %q is not a boolean", strings.ToUpper(k), v))
			continue
		}
		*bools[k] = b
	}
}
