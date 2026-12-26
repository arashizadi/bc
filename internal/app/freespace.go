package app

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
)

// Panes on local disks show the free space of their drive. It is read in the background
// (a sleeping or unreachable drive can take seconds) and refreshed when listings change.

type freeSpace struct {
	bytes   int64
	known   bool
	checked time.Time
}

type freeSpaceMsg struct {
	volume string
	bytes  int64
	ok     bool
}

const freeSpaceTTL = 5 * time.Second

// diskFree is replaced by tests.
var diskFree = fs.DiskFree

// volumeOf is the key free space is stored under: the drive on Windows; elsewhere any
// folder can be a mount point, so the folder itself.
func volumeOf(path string) string {
	if !filepath.IsAbs(path) || strings.Contains(path, "://") || isArcPath(path) || path == myComputerPath {
		return ""
	}
	if v := filepath.VolumeName(path); v != "" {
		return v + string(filepath.Separator)
	}
	return path
}

func (m model) freeSpaceOf(path string) (int64, bool) {
	if len(m.freeSpaces) == 0 {
		return 0, false
	}
	s := m.freeSpaces[volumeOf(path)]
	return s.bytes, s.known
}

func (m *model) freeSpaceCmds() []tea.Cmd {
	var cmds []tea.Cmd
	for i := range m.panes {
		v := volumeOf(m.panes[i].Path)
		if v == "" || m.panes[i].isInfo() || m.freePending[v] {
			continue
		}
		if s, ok := m.freeSpaces[v]; ok && time.Since(s.checked) < freeSpaceTTL {
			continue
		}
		if m.freePending == nil {
			m.freePending = map[string]bool{}
		}
		m.freePending[v] = true
		cmds = append(cmds, func() tea.Msg {
			n, err := diskFree(v)
			return freeSpaceMsg{volume: v, bytes: n, ok: err == nil}
		})
	}
	return cmds
}

func (m *model) applyFreeSpace(msg freeSpaceMsg) {
	delete(m.freePending, msg.volume)
	if m.freeSpaces == nil || len(m.freeSpaces) > 64 {
		m.freeSpaces = map[string]freeSpace{}
	}
	m.freeSpaces[msg.volume] = freeSpace{bytes: msg.bytes, known: msg.ok, checked: time.Now()}
}
