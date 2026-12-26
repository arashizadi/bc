package app

import (
	"strings"
	"time"

	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
)

// Folder compare (Alt+=) compares the two navigators by name, like other commanders: in
// each pane it selects what is missing on the other side or newer there, so F8 copies
// exactly the differences. Sync (Alt+Shift+=) copies from the active pane to the other one
// everything that is missing or newer there, subfolders included (existing folders merge,
// older files are replaced, newer files on the target are kept); nothing is deleted.

// timeSlack absorbs file systems that store times coarsely (FAT: 2 s).
const timeSlack = 2 * time.Second

type compareStats struct {
	onlyA, newerA, onlyB, newerB, same, differ int
}

func compareKey(name string) string {
	if ops.CaseInsensitiveFS() {
		return strings.ToLower(name)
	}
	return name
}

func (m *model) compareFolders() {
	a := m.active()
	bi := m.otherNavIndex()
	if bi < 0 {
		m.status = uiText("m_status_compare_two", nil, "Compare needs two folders side by side")
		return
	}
	b := &m.panes[bi]
	index := func(p *pane) map[string]fs.Entry {
		out := map[string]fs.Entry{}
		for _, e := range p.Entries {
			if e.Name != ".." {
				out[compareKey(e.Name)] = e
			}
		}
		return out
	}
	ia, ib := index(a), index(b)
	clear(a.LocalSelection)
	clear(b.LocalSelection)
	var st compareStats
	for k, ea := range ia {
		eb, ok := ib[k]
		switch {
		case !ok:
			st.onlyA++
			a.LocalSelection[ea.Path] = struct{}{}
		case ea.IsDir != eb.IsDir:
			st.differ++ // a file and a folder of the same name
			a.LocalSelection[ea.Path] = struct{}{}
			b.LocalSelection[eb.Path] = struct{}{}
		case ea.IsDir:
			st.same++ // folders: their contents are handled by sync
		case ea.ModTime.Sub(eb.ModTime) > timeSlack:
			st.newerA++
			a.LocalSelection[ea.Path] = struct{}{}
		case eb.ModTime.Sub(ea.ModTime) > timeSlack:
			st.newerB++
			b.LocalSelection[eb.Path] = struct{}{}
		case ea.Size != eb.Size:
			st.differ++ // same time, different size: show both
			a.LocalSelection[ea.Path] = struct{}{}
			b.LocalSelection[eb.Path] = struct{}{}
		default:
			st.same++
		}
	}
	for k, eb := range ib {
		if _, ok := ia[k]; !ok {
			st.onlyB++
			b.LocalSelection[eb.Path] = struct{}{}
		}
	}
	m.status = uiText("m_status_compared", map[string]any{
		"OnlyA": st.onlyA, "NewerA": st.newerA, "OnlyB": st.onlyB, "NewerB": st.newerB, "Same": st.same, "Differ": st.differ,
	}, "Compared")
}

// otherNavIndex is the navigator opposite the active one (-1 with a single navigator).
func (m *model) otherNavIndex() int {
	other := m.otherPane()
	for i := range m.panes {
		if &m.panes[i] == other && i != m.activeNavIndex() {
			return i
		}
	}
	return -1
}

// requestSync asks before copying the active folder's differences to the other one.
func (m *model) requestSync() {
	src, dst := m.active(), m.otherPane()
	if dst == src || m.otherNavIndex() < 0 {
		m.status = uiText("m_status_compare_two", nil, "Compare needs two folders side by side")
		return
	}
	var sources []string
	for _, e := range src.Entries {
		if e.Name != ".." && m.isOperableEntry(src, e) {
			sources = append(sources, e.Path)
		}
	}
	if len(sources) == 0 {
		m.status = uiText("m_status_nothing_to_queue", nil, "Nothing to sync")
		return
	}
	if err := m.validateOpTarget(dst.Path); err != nil {
		m.status = err.Error()
		return
	}
	m.syncPlan = &ops.Task{ID: newTaskID(), Type: ops.TaskCopy, Sources: sources, Target: dst.Path, ConflictPolicy: ops.ConflictNewer}
	m.openConfirm(prompt.KindSync, uiText("m_title_sync", map[string]any{
		"From": safeName(displayPath(src.Path)), "To": safeName(displayPath(dst.Path)), "Count": len(sources),
	}, "Sync?"), []string{uiText("m_opt_no", nil, "No"), uiText("m_opt_sync", nil, "Copy missing and newer items")}, 0)
}

func (m *model) submitSync(choice int) {
	t := m.syncPlan
	m.syncPlan = nil
	m.prompts.Close()
	if t == nil || choice != 1 {
		m.status = uiText("m_status_canceled", nil, "Canceled")
		return
	}
	m.startJob("direct", []ops.Task{*t})
}
