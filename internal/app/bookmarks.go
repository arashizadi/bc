package app

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/safeexec"
	"github.com/arashizadi/bc/internal/userdata"
)

// Bookmarks are folders the user pinned (Alt+B toggles the current one). Visits feed a
// frecency ranking like zoxide's: how often and how recently each folder was opened.
// Alt+J lists bookmarks first, then frecent folders (and zoxide's database when zoxide is
// installed), filtered as the user types.

const (
	maxVisits      = 600
	visitAgingSum  = 9000.0 // when the counts add up to this, all of them shrink by 10%
	jumpListLimit  = 300
	zoxideDeadline = 400 * time.Millisecond
)

// visitable reports whether a pane path is a real folder worth remembering.
func visitable(p string) bool {
	return p != "" && p != myComputerPath && !strings.HasPrefix(p, "remote://") && !strings.HasPrefix(p, kubeScheme)
}

// recordVisit counts a visit to folder p.
func (m *model) recordVisit(p string) {
	if !visitable(p) {
		return
	}
	if m.visits == nil {
		m.visits = map[string]userdata.Visit{}
	}
	v := m.visits[p]
	v.Count++
	v.Last = time.Now()
	m.visits[p] = v
	total := 0.0
	for _, v := range m.visits {
		total += v.Count
	}
	if total > visitAgingSum || len(m.visits) > maxVisits {
		for k, v := range m.visits {
			v.Count *= 0.9
			if v.Count < 1 {
				delete(m.visits, k)
				continue
			}
			m.visits[k] = v
		}
	}
}

// frecency weighs a folder's visit count by how recent the last visit was (zoxide's rule).
func frecency(v userdata.Visit, now time.Time) float64 {
	age := now.Sub(v.Last)
	switch {
	case age < time.Hour:
		return v.Count * 4
	case age < 24*time.Hour:
		return v.Count * 2
	case age < 7*24*time.Hour:
		return v.Count * 0.5
	}
	return v.Count * 0.25
}

// frecentDirs returns visited folders, best first.
func (m *model) frecentDirs(limit int) []string {
	now := time.Now()
	dirs := make([]string, 0, len(m.visits))
	for p := range m.visits {
		dirs = append(dirs, p)
	}
	slices.SortFunc(dirs, func(a, b string) int {
		sa, sb := frecency(m.visits[a], now), frecency(m.visits[b], now)
		if c := -cmpFloat(sa, sb); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if len(dirs) > limit {
		dirs = dirs[:limit]
	}
	return dirs
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// zoxideDirs asks zoxide for its ranked folders (empty when it is not installed).
var zoxideDirs = func() []string {
	bin, err := exec.LookPath("zoxide")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), zoxideDeadline)
	defer cancel()
	out, err := safeexec.CommandContext(ctx, bin, "query", "--list").Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for l := range strings.Lines(string(out)) {
		if l = strings.TrimSpace(l); l != "" {
			dirs = append(dirs, l)
		}
	}
	return dirs
}

// toggleBookmark pins or unpins the active folder.
func (m *model) toggleBookmark() {
	p := m.active().Path
	if !visitable(p) {
		m.status = uiText("m_status_bookmark_here", nil, "This place cannot be bookmarked")
		return
	}
	if i := slices.IndexFunc(m.bookmarks, func(b string) bool { return ops.SamePath(b, p) }); i >= 0 {
		m.bookmarks = slices.Delete(m.bookmarks, i, i+1)
		m.status = uiText("m_status_bookmark_removed", map[string]any{"Path": safeName(displayPath(p))}, "Bookmark removed")
	} else {
		m.bookmarks = append(m.bookmarks, p)
		m.status = uiText("m_status_bookmark_added", map[string]any{"Path": safeName(displayPath(p))}, "Bookmarked")
	}
	m.saveUserData()
}

// openJumpList lists bookmarks, frecent folders and zoxide's folders to jump to.
func (m *model) openJumpList() {
	seen := map[string]bool{}
	var items []pickItem
	add := func(p, mark string) {
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		items = append(items, pickItem{Label: mark + displayPath(p), Value: p})
	}
	for _, b := range m.bookmarks {
		add(b, "★ ")
	}
	for _, d := range m.frecentDirs(jumpListLimit) {
		add(d, "  ")
	}
	for _, d := range zoxideDirs() {
		add(d, "z ")
	}
	if len(items) == 0 {
		m.status = uiText("m_status_jump_empty", nil, "No bookmarks or visited folders yet (Alt+B bookmarks this folder)")
		return
	}
	m.openPick(uiText("m_title_jump", nil, "Jump to folder"), items, func(m *model, it pickItem) tea.Cmd {
		m.navigateTo(m.active(), it.Value, true)
		return nil
	})
}
