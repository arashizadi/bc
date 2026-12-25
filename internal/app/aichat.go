package app

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arash/bc/internal/aichat"
	"github.com/arash/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// aiSystemPrompt is kept constant for the whole conversation so it stays cacheable;
// per-message context (the current folder) travels with each user message instead.
const aiSystemPrompt = "You are a concise assistant inside bc (Bold Commander), a keyboard-driven terminal file manager. " +
	"Help with files, shell commands, and the user's questions. Prefer short answers with commands the user can copy; " +
	"plain text only, no Markdown tables. " +
	"You see only what the user sends: their messages, items they attached (in <attached> tags: a file's text or a folder's " +
	"listing) and, if they allow it, their current folder. You cannot read other files. " +
	"To change files, call propose_plan: bc shows the plan to the user, who applies or rejects it. Never say a change was made " +
	"unless you were told the plan was applied."

type aiLine struct {
	user bool
	text string
}

type aiDeltaMsg struct{ text string }
type aiDoneMsg struct {
	err  error
	plan *aichat.Plan
}

// openAIChat shows the chat panel (RFC K5), creating the provider on first use.
func (m *model) openAIChat() {
	if m.ai == nil && m.aiLog == nil {
		m.aiShareFolder = m.cfg.AI.SharesFolder()
	}
	if m.ai == nil {
		p, err := aichat.New(aichat.Config{
			Provider: m.cfg.AI.Provider, Model: m.cfg.AI.Model, APIKeyEnv: m.cfg.AI.APIKeyEnv, System: aiSystemPrompt,
		})
		if err != nil {
			if n := len(m.aiLog); n == 0 || m.aiLog[n-1].text != err.Error() {
				m.aiLog = append(m.aiLog, aiLine{text: err.Error()})
			}
		} else {
			m.ai = p
			m.aiEvents = make(chan tea.Msg, 64)
		}
	}
	if m.aiPlan != nil && !m.aiBusy {
		m.openPlanReview(m.aiPlan)
		return
	}
	m.openPrompt(prompt.KindAIChat, uiText("m_title_ai_chat", nil, "AI chat"), "")
}

// sendAI streams a reply for the prompt input in the background.
func (m *model) sendAI() tea.Cmd {
	text := strings.TrimSpace(m.prompts.Input)
	if text == "" || m.aiBusy || m.ai == nil {
		return nil
	}
	m.setPromptInput("")
	atts, notes := m.buildAttachments()
	m.aiAttach = nil
	m.aiLog = append(m.aiLog, aiLine{user: true, text: text})
	for _, a := range atts {
		m.aiLog = append(m.aiLog, aiLine{user: true, text: uiText("m_ai_sent_attachment", map[string]any{"Name": a.Name, "Size": humanSize(int64(len(a.Content)))}, "📎 "+a.Name)})
	}
	for _, n := range notes {
		m.aiLog = append(m.aiLog, aiLine{user: true, text: "⚠ " + n})
	}
	m.aiLog = append(m.aiLog, aiLine{})
	m.aiBusy = true
	m.aiBase = m.active().Path
	ctx, cancel := context.WithCancel(context.Background())
	m.aiCancel = cancel
	provider, events := m.ai, m.aiEvents
	message := text
	if m.aiShareFolder {
		message += "\n\n(Current folder in bc: " + displayPath(m.active().Path) + ")"
	}
	req := aichat.Request{Text: message, Attachments: atts}
	go func() {
		plan, err := provider.Send(ctx, req, func(s string) {
			select {
			case events <- aiDeltaMsg{s}:
			case <-ctx.Done():
			}
		})
		events <- aiDoneMsg{err: err, plan: plan}
	}()
	return waitAI(events)
}

func waitAI(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

func (m *model) handleAIMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case aiDeltaMsg:
		if n := len(m.aiLog); n > 0 {
			m.aiLog[n-1].text += msg.text
		}
		return waitAI(m.aiEvents), true
	case aiDoneMsg:
		m.aiBusy = false
		m.aiCancel = nil
		if msg.err != nil {
			text := msg.err.Error()
			if errors.Is(msg.err, context.Canceled) {
				text = uiText("m_ai_canceled", nil, "(canceled)")
			}
			if n := len(m.aiLog); n > 0 && m.aiLog[n-1].text == "" {
				m.aiLog[n-1].text = "⚠ " + text
			} else {
				m.aiLog = append(m.aiLog, aiLine{text: "⚠ " + text})
			}
		}
		if msg.plan != nil {
			m.aiLog = append(m.aiLog, aiLine{text: uiText("m_ai_plan_proposed", map[string]any{"Summary": msg.plan.Summary, "Count": len(msg.plan.Operations)}, "▸ Proposed a plan")})
			if m.prompts.Kind == prompt.KindAIChat {
				m.openPlanReview(msg.plan)
			} else {
				m.aiPlan = msg.plan // reviewed when the chat opens again
			}
		}
		return nil, true
	}
	return nil, false
}

// closeAIChat hides the panel and stops any reply still streaming.
func (m *model) closeAIChat() {
	if m.aiCancel != nil {
		m.aiCancel()
	}
	m.prompts.Close()
}

func (m model) renderAIChatModal() string {
	modalW := m.modalWidth(40, 6, 110)
	textW := max(20, modalW-6)
	// Title (2), sharing notes, blank line, rule, and input.
	bodyRows := m.dialogRoom(6+min(1, len(m.aiAttach)), 200)
	var lines []string
	name := "AI"
	if m.ai != nil {
		name = m.ai.Name()
	}
	for _, l := range m.aiLog {
		who, style := name+":", lipgloss.NewStyle().Foreground(colAccent)
		if l.user {
			who, style = "You:", lipgloss.NewStyle().Foreground(colSuccess)
		}
		text := l.text
		if !l.user && text == "" && m.aiBusy {
			text = "…"
		}
		lines = append(lines, style.Bold(true).Render(who))
		for _, para := range strings.Split(text, "\n") {
			lines = append(lines, strings.Split(ansi.Wordwrap(safeLine(para), textW, ""), "\n")...)
		}
		lines = append(lines, "")
	}
	if len(lines) == 0 {
		lines = []string{lipgloss.NewStyle().Foreground(colMuted).Render(uiText("m_ai_empty", nil, "Ask anything. Enter sends, Esc closes."))}
	}
	if len(lines) > bodyRows {
		lines = lines[len(lines)-bodyRows:]
	}
	for len(lines) < min(bodyRows, 8) {
		lines = append(lines, "") // the window does not jump while the chat is short
	}
	input := "> " + m.promptInputWithCaret()
	if m.aiBusy {
		input = lipgloss.NewStyle().Foreground(colMuted).Render(uiText("m_ai_busy", nil, "Replying… (Esc cancels)"))
	}
	body := strings.Join(lines, "\n") + "\n" + lipgloss.NewStyle().Foreground(colBorderUnfocused).Render(strings.Repeat("─", textW)) + "\n" + input
	// Say exactly what leaves the machine with each message.
	shared := uiText("m_ai_shares_messages", nil, "Sends: your messages only · Ctrl+F also sends the folder path")
	if m.aiShareFolder {
		shared = uiText("m_ai_shares_folder", map[string]any{"Path": safeName(displayPath(m.active().Path))},
			"Sends: your messages + the folder path · Ctrl+F stops sharing it")
	}
	if len(m.aiAttach) > 0 {
		names := make([]string, len(m.aiAttach))
		for i, a := range m.aiAttach {
			names[i] = safeName(m.aiAttachName(a.path))
			if a.isDir {
				names[i] += "/"
			}
		}
		shared += "\n" + uiText("m_ai_attachments", map[string]any{"Names": strings.Join(names, ", ")}, "Attached (sent with your next message): "+strings.Join(names, ", "))
	}
	head := modalTitle(uiText("m_title_ai_chat", nil, "AI chat"), textW)
	return m.dialogFrame(modalW).Render(head + "\n" + mutedText(truncateLines(shared, textW)) + "\n\n" + body)
}

// truncateLines truncates each line of s to w cells.
func truncateLines(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, w, "…")
	}
	return strings.Join(lines, "\n")
}
