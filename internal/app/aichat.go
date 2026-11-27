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
	"plain text only, no Markdown tables."

type aiLine struct {
	user bool
	text string
}

type aiDeltaMsg struct{ text string }
type aiDoneMsg struct{ err error }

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
			m.aiLog = append(m.aiLog, aiLine{text: err.Error()})
		} else {
			m.ai = p
			m.aiEvents = make(chan tea.Msg, 64)
		}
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
	m.aiLog = append(m.aiLog, aiLine{user: true, text: text}, aiLine{})
	m.aiBusy = true
	ctx, cancel := context.WithCancel(context.Background())
	m.aiCancel = cancel
	provider, events := m.ai, m.aiEvents
	message := text
	if m.aiShareFolder {
		message += "\n\n(Current folder in bc: " + displayPath(m.active().Path) + ")"
	}
	go func() {
		err := provider.Send(ctx, message, func(s string) {
			select {
			case events <- aiDeltaMsg{s}:
			case <-ctx.Done():
			}
		})
		events <- aiDoneMsg{err}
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
	modalW := max(40, min(m.width-6, 110))
	textW := max(20, modalW-6)
	bodyRows := max(5, m.height-12)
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
	input := "> " + m.promptInputWithCaret()
	if m.aiBusy {
		input = lipgloss.NewStyle().Foreground(colMuted).Render(uiText("m_ai_busy", nil, "Replying… (Esc cancels)"))
	}
	body := strings.Join(lines, "\n") + "\n" + strings.Repeat("─", textW) + "\n" + input
	// Say exactly what leaves the machine with each message.
	shared := uiText("m_ai_shares_messages", nil, "Sends: your messages only · Ctrl+F also sends the folder path")
	if m.aiShareFolder {
		shared = uiText("m_ai_shares_folder", map[string]any{"Path": safeName(displayPath(m.active().Path))},
			"Sends: your messages + the folder path · Ctrl+F stops sharing it")
	}
	rendered := modalStyle().Padding(0, 2).Width(modalW).Render(
		headerStyle.Render(uiText("m_title_ai_chat", nil, "AI chat")) + "\n" +
			lipgloss.NewStyle().Foreground(colMuted).Render(ansi.Truncate(shared, textW, "…")) + "\n\n" + body)
	if m.shadowsOn() {
		rendered = withShadow(rendered)
	}
	return rendered
}
