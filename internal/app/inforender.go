package app

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
)

// The info pane shows text through its reader too (Markdown is rendered). That means
// running a program, so it happens in the background, and only once the cursor rests.

// infoRenderDelay is how long the cursor rests on a file before a reader is started.
const infoRenderDelay = 120 * time.Millisecond

// infoRenderKey names one rendering of one version of a file.
type infoRenderKey struct {
	path  string
	stamp entryStamp
	width int
	dark  bool
}

type infoRenderDueMsg struct{ key infoRenderKey }

type infoRenderedMsg struct {
	key   infoRenderKey
	lines []string // nil when the file is shown as it is
}

// infoTextWidth is the width of the text in the first visible info pane, or 0.
func (m model) infoTextWidth() int {
	if m.width == 0 {
		return 0
	}
	for _, r := range m.paneRects() {
		if m.panes[r.idx].isInfo() {
			return max(1, max(r.w, minPaneWidth)-4)
		}
	}
	return 0
}

// syncInfoRender shows the rendered form of the file in the info pane if it is known;
// otherwise it schedules the rendering and reports true.
func (m *model) syncInfoRender(e fs.Entry) bool {
	v := &m.infoCache
	if v.text == nil {
		return false
	}
	key := infoRenderKey{path: e.Path, stamp: v.stamp, width: m.infoTextWidth(), dark: richDark.Load()}
	if key.width == 0 || v.asked == key {
		return false
	}
	v.asked = key
	if lines, ok := m.infoRenders[key]; ok {
		m.showInfoRender(lines)
		return false
	}
	if m.rendererFor(filepath.Base(e.Path), e.Path) == nil {
		return false
	}
	m.pendingCmds = append(m.pendingCmds, tea.Tick(infoRenderDelay, func(time.Time) tea.Msg { return infoRenderDueMsg{key} }))
	return true
}

// startInfoRender runs the reader if the pane still wants this rendering.
func (m *model) startInfoRender(key infoRenderKey) tea.Cmd {
	name := filepath.Base(key.path)
	render := m.rendererFor(name, key.path)
	if m.infoCache.asked != key || render == nil {
		return nil
	}
	text := strings.Join(m.infoCache.text, "\n")
	return func() tea.Msg {
		lines, _, _ := render(text, key.width, key.dark) // a failure is reported in the preview window
		return infoRenderedMsg{key: key, lines: lines}
	}
}

func (m *model) applyInfoRender(msg infoRenderedMsg) {
	if m.infoRenders == nil || len(m.infoRenders) >= 32 {
		m.infoRenders = map[infoRenderKey][]string{}
	}
	m.infoRenders[msg.key] = msg.lines
	if m.infoCache.asked == msg.key {
		m.showInfoRender(msg.lines)
	}
}

func (m *model) showInfoRender(lines []string) {
	if lines == nil {
		if lines = highlightLines(filepath.Base(m.infoCache.Path), m.infoCache.text, richDark.Load()); lines == nil {
			lines = m.infoCache.text
		}
	}
	m.infoCache.Body = lines
}
