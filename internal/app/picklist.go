package app

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/prompt"
)

// A pick list is a choice dialog filtered as the user types (the jump list, the command
// palette). Matches rank prefix first, then substring, then letters in order.

type pickItem struct {
	Label string // shown and matched
	Value string // what the handler receives
}

type pickList struct {
	title  string
	items  []pickItem
	shown  []int // indexes into items, in display order
	filter string
	onPick func(m *model, it pickItem) tea.Cmd
}

// openPick shows items; onPick runs for the chosen one.
func (m *model) openPick(title string, items []pickItem, onPick func(m *model, it pickItem) tea.Cmd) {
	m.pick = &pickList{title: title, items: items, onPick: onPick}
	m.applyPickFilter()
	m.openConfirm(prompt.KindPick, m.pickTitle(), m.prompts.Options, 0)
}

func (m *model) pickTitle() string {
	if m.pick.filter == "" {
		return m.pick.title + " | " + uiText("pick_hint", nil, "type to filter")
	}
	return m.pick.title + " | " + uiText("pick_filter", map[string]any{"Filter": m.pick.filter}, "filter: "+m.pick.filter)
}

// pickScore ranks how well label matches filter (0: no match).
func pickScore(label, filter string) int {
	l := strings.ToLower(label)
	switch {
	case filter == "":
		return 1
	case strings.HasPrefix(l, filter):
		return 4
	case strings.Contains(l, " "+filter) || strings.Contains(l, "/"+filter) || strings.Contains(l, `\`+filter):
		return 3 // the start of a word or path part
	case strings.Contains(l, filter):
		return 2
	}
	i := 0
	for _, r := range l {
		if i < len(filter) && byte(r) == filter[i] {
			i++
		}
	}
	if i == len(filter) {
		return 1
	}
	return 0
}

func (m *model) applyPickFilter() {
	p := m.pick
	f := strings.ToLower(strings.TrimSpace(p.filter))
	type scored struct{ i, s int }
	var hits []scored
	for i, it := range p.items {
		if s := pickScore(it.Label, f); s > 0 {
			hits = append(hits, scored{i, s})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return b.s - a.s })
	p.shown = p.shown[:0]
	opts := make([]string, 0, len(hits))
	for _, h := range hits {
		p.shown = append(p.shown, h.i)
		opts = append(opts, p.items[h.i].Label)
	}
	if len(opts) == 0 {
		opts = []string{uiText("pick_none", nil, "(no matches)")}
	}
	m.prompts.Options = opts
	m.prompts.Selected = 0
	m.prompts.Title = m.pickTitle()
}

// pickType adds typed characters to the filter.
func (m *model) pickType(runes []rune) {
	if m.pick == nil || len(runes) == 0 {
		return
	}
	m.pick.filter += string(runes)
	m.applyPickFilter()
}

// pickBackspace removes the last filter character.
func (m *model) pickBackspace() {
	if m.pick == nil || m.pick.filter == "" {
		return
	}
	r := []rune(m.pick.filter)
	m.pick.filter = string(r[:len(r)-1])
	m.applyPickFilter()
}

// submitPick runs the handler for the selected item.
func (m *model) submitPick() tea.Cmd {
	p, sel := m.pick, m.prompts.Selected
	m.pick = nil
	m.prompts.Close()
	if p == nil || sel < 0 || sel >= len(p.shown) {
		return nil // "(no matches)"
	}
	return p.onPick(m, p.items[p.shown[sel]])
}
