package integration

import (
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/safeexec"
)

// ErrToolMissing is returned when a rule's command is not installed and no fallback applies.
var ErrToolMissing = errors.New("opener command not found")

// Plan is the resolved way to open a file.
type Plan struct {
	Cmd      *exec.Cmd // nil means "use the OS default opener"
	Terminal bool      // run in the foreground terminal (tea.ExecProcess)
	Rule     string    // the matching rule key, for status messages
}

// ResolveOpener picks how to open path from the configured rules (RFC H9/H11).
// Matching order: exact file name (case-insensitive), then extension, then "*".
func ResolveOpener(rules map[string]config.OpenerRule, path string) (Plan, error) {
	key, rule, ok := matchRule(rules, path)
	if !ok {
		return Plan{}, nil
	}
	if argv, found := lookup(rule.Terminal, path); found {
		return Plan{Cmd: safeexec.Command(argv[0], argv[1:]...), Terminal: true, Rule: key}, nil
	}
	if argv, found := lookup(rule.Command, path); found {
		return Plan{Cmd: safeexec.Command(argv[0], argv[1:]...), Rule: key}, nil
	}
	if rule.FallbackOS || (len(rule.Terminal) == 0 && len(rule.Command) == 0) {
		return Plan{Rule: key}, nil
	}
	return Plan{Rule: key}, ErrToolMissing
}

func matchRule(rules map[string]config.OpenerRule, path string) (string, config.OpenerRule, bool) {
	if keys := matchKeys(rules, path); len(keys) > 0 {
		return keys[0], rules[keys[0]], true
	}
	return "", config.OpenerRule{}, false
}

// matchKeys returns the rules that apply to path, the most specific first: its exact name
// (without case), its extension, then "*".
func matchKeys[R any](rules map[string]R, path string) []string {
	base := strings.ToLower(filepath.Base(path))
	ext := strings.ToLower(filepath.Ext(path))
	var name, byExt, star []string
	for _, k := range slices.Sorted(maps.Keys(rules)) {
		lk := strings.ToLower(k)
		switch {
		case lk == base:
			name = append(name, k)
		case ext != "" && (lk == ext || lk == strings.TrimPrefix(ext, ".")):
			byExt = append(byExt, k)
		case lk == "*":
			star = append(star, k)
		}
	}
	return slices.Concat(name, byExt, star)
}

// lookup expands placeholders and verifies the program exists on PATH.
func lookup(argv []string, path string) ([]string, bool) {
	if len(argv) == 0 {
		return nil, false
	}
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, false
	}
	return append([]string{bin}, ExpandArgs(argv[1:], map[string][]string{"path": {path}}, true)...), true
}

// ExpandArgs replaces "{name}" placeholders in args. A placeholder that is an entire argument
// expands to all its values (so "{paths}" becomes several arguments); embedded placeholders
// use the first value. When appendPath is true and no placeholder was used, vars["path"] is
// appended. Arguments are never passed through a shell.
func ExpandArgs(args []string, vars map[string][]string, appendPath bool) []string {
	out := make([]string, 0, len(args)+1)
	used := false
	// All placeholders of an argument are replaced in one pass, so a file whose name looks
	// like a placeholder stays as it is.
	var pairs []string
	for name, vals := range vars {
		if len(vals) > 0 {
			pairs = append(pairs, "{"+name+"}", vals[0])
		}
	}
	embedded := strings.NewReplacer(pairs...)
	for _, a := range args {
		if name, ok := strings.CutPrefix(a, "{"); ok {
			if name, ok = strings.CutSuffix(name, "}"); ok {
				if vals, ok := vars[name]; ok {
					out = append(out, vals...)
					used = true
					continue
				}
			}
		}
		for i := 0; i < len(pairs); i += 2 {
			used = used || strings.Contains(a, pairs[i])
		}
		out = append(out, embedded.Replace(a))
	}
	if appendPath && !used {
		out = append(out, vars["path"]...)
	}
	return out
}
