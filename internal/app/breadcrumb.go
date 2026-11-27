package app

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const crumbSep = " › "

type crumb struct {
	label string
	path  string // pane path to navigate to
}

// breadcrumbs splits a pane path into navigable segments (RFC B5).
func (m model) breadcrumbs(p string) []crumb {
	switch {
	case p == myComputerPath:
		return []crumb{{label: uiText("my_computer", nil, "My Computer"), path: myComputerPath}}
	case strings.HasPrefix(p, kubeScheme):
		return kubeCrumbs(p)
	case isArcPath(p):
		a, inner, _ := parseArcPath(p)
		out := m.breadcrumbs(filepath.Dir(a))
		out = append(out, crumb{label: filepath.Base(a), path: arcPath(a, "")})
		acc := ""
		for part := range strings.SplitSeq(inner, "/") {
			if part == "" {
				continue
			}
			acc = path.Join(acc, part)
			out = append(out, crumb{label: part, path: arcPath(a, acc)})
		}
		return out
	case strings.HasPrefix(p, "ssh://"):
		c, rp, ok := m.resolveSSHPanePath(p)
		if !ok {
			return []crumb{{label: p, path: p}}
		}
		key := connectionKey(c)
		out := []crumb{{label: sshTarget(c) + ":", path: buildSSHPanePath(key, "/")}}
		acc := "/"
		for part := range strings.SplitSeq(strings.Trim(rp, "/"), "/") {
			if part == "" {
				continue
			}
			acc = path.Join(acc, part)
			out = append(out, crumb{label: part, path: buildSSHPanePath(key, acc)})
		}
		return out
	}
	clean := filepath.Clean(p)
	vol := filepath.VolumeName(clean)
	rootPath := vol + string(filepath.Separator)
	label := vol
	if label == "" {
		label = string(filepath.Separator)
	}
	out := []crumb{{label: label, path: rootPath}}
	acc := rootPath
	for part := range strings.SplitSeq(strings.TrimPrefix(clean, rootPath), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		acc = filepath.Join(acc, part)
		out = append(out, crumb{label: part, path: acc})
	}
	return out
}

// breadcrumbLine renders crumbs within w cells and returns, for each crumb, the [start,end)
// cell range it occupies in the rendered line (-1 when truncated away).
func breadcrumbLine(crumbs []crumb, w int) (string, [][2]int) {
	var b strings.Builder
	spans := make([][2]int, len(crumbs))
	for i, c := range crumbs {
		if i > 0 {
			b.WriteString(crumbSep)
		}
		start := ansi.StringWidth(b.String())
		b.WriteString(safeName(c.label))
		spans[i] = [2]int{start, ansi.StringWidth(b.String())}
	}
	full := b.String()
	over := ansi.StringWidth(full) - w
	if over <= 0 {
		return full, spans
	}
	// Keep the tail (the most specific folders) and shift spans by what was cut.
	cut := over + 1
	for i := range spans {
		spans[i][0] -= cut - 1
		spans[i][1] -= cut - 1
		if spans[i][1] <= 1 {
			spans[i] = [2]int{-1, -1}
		} else if spans[i][0] < 1 {
			spans[i][0] = 1
		}
	}
	return ansi.TruncateLeft(full, cut, "…"), spans
}

// crumbAt returns the crumb path at cell x of the pane's path line.
func (m model) crumbAt(p pane, x, textW int) (string, bool) {
	crumbs := m.breadcrumbs(p.Path)
	_, spans := breadcrumbLine(crumbs, textW)
	for i, s := range spans {
		if s[0] >= 0 && x >= s[0] && x < s[1] {
			return crumbs[i].path, true
		}
	}
	return "", false
}
