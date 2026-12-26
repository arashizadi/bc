package app

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	fsx "github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
)

// Folder sizes are computed on demand (Alt+S) in the background: the selected folders (or
// the one under the cursor) are walked, and the total shows next to the folder and in its
// details line. Links are not followed, so a folder is counted once.

type dirSize struct {
	Bytes, Files int64
	Partial      bool // the walk hit unreadable folders or was stopped
}

type dirSizeMsg struct {
	Path string
	Size dirSize
	Err  error
}

// dirSizeTimeout bounds one folder's walk (a huge network share should not run forever).
var dirSizeTimeout = 10 * time.Minute

func (m *model) calcFolderSizes() tea.Cmd {
	var dirs []string
	p := m.active()
	for _, path := range m.operablePaths() {
		if e, ok := m.entryByPath(path); ok && e.IsDir && e.Name != ".." && !isArcPath(path) {
			dirs = append(dirs, path)
		}
	}
	if len(dirs) == 0 && p.Path != myComputerPath && !strings.HasPrefix(p.Path, kubeScheme) && !isArcPath(p.Path) {
		dirs = []string{p.Path} // no folder selected: the current folder
	}
	if len(dirs) == 0 {
		m.status = uiText("m_status_size_nothing", nil, "Select folders to measure")
		return nil
	}
	if m.dirSizes == nil {
		m.dirSizes = map[string]dirSize{}
	}
	cmds := make([]tea.Cmd, 0, len(dirs))
	for _, d := range dirs {
		d := d
		if strings.HasPrefix(d, "ssh://") {
			c, rp, ok := m.resolveSSHPanePath(d)
			if !ok {
				continue
			}
			pool, ask := m.remotePool, m.prompter()
			cmds = append(cmds, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), dirSizeTimeout)
				defer cancel()
				fsys, err := openRemoteFS(ctx, pool, c, ask)
				if err != nil {
					return dirSizeMsg{Path: d, Err: err}
				}
				return dirSizeMsg{Path: d, Size: dirSize{Bytes: fsys.treeSize(ctx, rp)}}
			})
			continue
		}
		cmds = append(cmds, func() tea.Msg {
			s, err := localDirSize(d, time.Now().Add(dirSizeTimeout))
			return dirSizeMsg{Path: d, Size: s, Err: err}
		})
	}
	m.status = uiText("m_status_size_running", map[string]any{"Count": len(cmds)}, "Measuring...")
	return tea.Batch(cmds...)
}

// localDirSize sums the files under dir.
func localDirSize(dir string, deadline time.Time) (dirSize, error) {
	var s dirSize
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			s.Partial = true
			return nil
		}
		if time.Now().After(deadline) {
			s.Partial = true
			return filepath.SkipAll
		}
		if d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			s.Bytes += fi.Size()
			s.Files++
		}
		return nil
	})
	return s, err
}

// forgetSizes drops the sizes that a change to paths made wrong: those of the paths
// themselves, of what is inside them and of the folders around them.
func (m *model) forgetSizes(paths ...string) {
	for dir := range m.dirSizes {
		if slices.ContainsFunc(paths, func(p string) bool { return pathsOverlap(dir, p) }) {
			delete(m.dirSizes, dir)
		}
	}
}

// changedPaths lists what a set of tasks may have created, replaced or removed.
func changedPaths(tasks []ops.Task) []string {
	var out []string
	for _, t := range tasks {
		if t.Type != ops.TaskCopy {
			out = append(out, t.Sources...)
		}
		switch t.Type {
		case ops.TaskCopy, ops.TaskMove:
			for _, s := range t.Sources {
				out = append(out, strings.TrimRight(t.Target, `/\`)+"/"+baseOfPath(s))
			}
		default:
			if t.Target != "" {
				out = append(out, t.Target)
			}
		}
	}
	return out
}

// baseOfPath is the name at the end of a local or remote path.
func baseOfPath(p string) string {
	return p[strings.LastIndexAny(p, `/\|`)+1:]
}

func (m *model) handleDirSize(msg dirSizeMsg) {
	name := safeName(displayPath(msg.Path))
	if msg.Err != nil {
		m.status = uiText("m_status_size_failed", map[string]any{"Path": name, "Error": msg.Err.Error()}, "Size failed")
		return
	}
	if m.dirSizes == nil {
		m.dirSizes = map[string]dirSize{}
	}
	m.dirSizes[msg.Path] = msg.Size
	if m.sortModes[m.sortIndex] == fsx.SortSize {
		m.resortPanes()
	}
	m.status = uiText("m_status_size_done", map[string]any{
		"Path": name, "Size": humanSize(msg.Size.Bytes), "Files": msg.Size.Files, "Partial": msg.Size.Partial,
	}, fmt.Sprintf("%s: %s", name, humanSize(msg.Size.Bytes)))
}

// dirSizeLabel is the computed size of a folder for its row, or "".
func (m model) dirSizeLabel(path string) string {
	if len(m.dirSizes) == 0 {
		return ""
	}
	s, ok := m.dirSizes[path]
	if !ok {
		return ""
	}
	if s.Partial {
		return "≥" + humanSize(s.Bytes)
	}
	return humanSize(s.Bytes)
}
