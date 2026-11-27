package app

import (
	"strings"

	"github.com/arash/bc/internal/prompt"
)

type helpTopic struct {
	ID      string
	Title   string
	Content string
}

func (m model) helpText() string {
	return uiText("help_topic_overview_content", nil, "")
}

func helpTopics() []helpTopic {
	return []helpTopic{
		{ID: "overview", Title: uiText("help_topic_overview_title", nil, "Overview"), Content: uiText("help_topic_overview_content", nil, "")},
		{ID: "help_window", Title: uiText("help_topic_help_window_title", nil, "Help Window"), Content: uiText("help_topic_help_window_content", nil, "")},
		{ID: "navigation", Title: uiText("help_topic_navigation_title", nil, "Navigation"), Content: uiText("help_topic_navigation_content", nil, "")},
		{ID: "selection", Title: uiText("help_topic_selection_title", nil, "Selections"), Content: uiText("help_topic_selection_content", nil, "")},
		{ID: "operations", Title: uiText("help_topic_operations_title", nil, "Operations"), Content: uiText("help_topic_operations_content", nil, "")},
		{ID: "search", Title: uiText("help_topic_search_title", nil, "Search / Replace"), Content: uiText("help_topic_search_content", nil, "")},
		{ID: "filters", Title: uiText("help_topic_filters_title", nil, "Filters"), Content: uiText("help_topic_filters_content", nil, "")},
		{ID: "connections", Title: uiText("help_topic_connections_title", nil, "Connections"), Content: uiText("help_topic_connections_content", nil, "")},
		{ID: "monitor", Title: uiText("help_topic_monitor_title", nil, "Monitor"), Content: uiText("help_topic_monitor_content", nil, "")},
		{ID: "tabs", Title: uiText("help_topic_tabs_title", nil, "Tabs & Layout"), Content: uiText("help_topic_tabs_content", nil, "")},
		{ID: "preview", Title: uiText("help_topic_preview_title", nil, "File Preview"), Content: uiText("help_topic_preview_content", nil, "")},
		{ID: "preferences", Title: uiText("help_topic_preferences_title", nil, "Preferences"), Content: uiText("help_topic_preferences_content", nil, "")},
		{ID: "panes", Title: uiText("help_topic_panes_title", nil, "Panes, Layouts & Function Keys"), Content: uiText("help_topic_panes_content", nil, "")},
		{ID: "tools", Title: uiText("help_topic_tools_title", nil, "Tools & Utilities"), Content: uiText("help_topic_tools_content", nil, "")},
		{ID: "config", Title: uiText("help_topic_config_title", nil, "Configuration"), Content: uiText("help_topic_config_content", nil, "")},
	}
}

func (m *model) openHelpOverlay() {
	m.helpVisible = true
	m.helpQuery = ""
	m.helpCursor = 0
	m.helpSelAnchor = -1
	m.helpSelected = 0
	m.helpContext = m.currentHelpContext()
	m.helpSelectContext()
}

func (m *model) currentHelpContext() string {
	if m.prompts.Active() {
		switch m.prompts.Kind {
		case prompt.KindSearch:
			return "search"
		case prompt.KindConnections:
			return "connections"
		case prompt.KindMonitors:
			return "monitor"
		case prompt.KindTabs:
			return "tabs"
		case prompt.KindPrefs:
			return "preferences"
		case prompt.KindFilter, prompt.KindExtFilter:
			return "filters"
		case prompt.KindMove, prompt.KindCopy, prompt.KindPaste, prompt.KindDelete, prompt.KindRename, prompt.KindCreate:
			return "operations"
		case prompt.KindQuickCD, prompt.KindCmdHistory, prompt.KindQuickFinder:
			return "navigation"
		}
	}
	return "overview"
}

func (m *model) closeHelpOverlay() {
	m.helpVisible = false
	m.helpQuery = ""
	m.helpCursor = 0
	m.helpSelAnchor = -1
	m.helpSelected = 0
	m.helpContext = ""
}

func (m model) filteredHelpTopics() []helpTopic {
	all := helpTopics()
	q := strings.ToLower(strings.TrimSpace(m.helpQuery))
	if q == "" {
		return all
	}
	out := make([]helpTopic, 0, len(all))
	for _, t := range all {
		if strings.Contains(strings.ToLower(t.Title), q) || strings.Contains(strings.ToLower(t.Content), q) {
			out = append(out, t)
		}
	}
	return out
}

func (m *model) clampHelpSelection() {
	topics := m.filteredHelpTopics()
	if len(topics) == 0 {
		m.helpSelected = 0
		return
	}
	if m.helpSelected < 0 {
		m.helpSelected = 0
	}
	if m.helpSelected >= len(topics) {
		m.helpSelected = len(topics) - 1
	}
}

func (m *model) helpSelectContext() {
	topics := m.filteredHelpTopics()
	for i, t := range topics {
		if t.ID == m.helpContext {
			m.helpSelected = i
			return
		}
	}
	m.helpSelected = 0
}
