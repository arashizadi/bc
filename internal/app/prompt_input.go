package app

import (
	"strings"
	"unicode"

	"github.com/arashizadi/bc/internal/prompt"
)

func (m *model) openPrompt(kind prompt.Kind, title string, initial string) {
	m.prompts.Open(kind, title, initial)
	m.promptUndo = []string{initial}
	m.promptRedo = nil
	m.promptSelAnchor = -1
	if kind != prompt.KindCmdHistory {
		m.cmdHistFilter = ""
	}
	if kind == prompt.KindQuickCD {
		m.quickCDMatches = nil
		m.quickCDIndex = 0
		m.quickCDSeed = ""
	} else {
		m.quickCDMatches = nil
		m.quickCDIndex = 0
		m.quickCDSeed = ""
	}
	if kind != prompt.KindSearch {
		m.searchFocus = 0
	}
}

func (m *model) openConfirm(kind prompt.Kind, title string, options []string, selected int) {
	m.prompts.OpenConfirm(kind, title, options, selected)
	m.promptUndo = nil
	m.promptRedo = nil
	m.promptSelAnchor = -1
}

func (m *model) setPromptInput(v string) {
	m.setPromptInputWithCursor(v, len([]rune(v)))
}

func (m *model) setPromptInputWithCursor(v string, cursor int) {
	if m.prompts.Input == v {
		m.prompts.Cursor = cursor
		m.clampPromptCursor()
		return
	}
	m.promptUndo = append(m.promptUndo, m.prompts.Input)
	m.prompts.Input = v
	m.prompts.Cursor = cursor
	m.clampPromptCursor()
	m.promptSelAnchor = -1
	m.promptRedo = nil
}

func (m *model) promptUndoStep() {
	if !m.prompts.Active() || m.prompts.ConfirmMode || len(m.promptUndo) == 0 {
		return
	}
	prev := m.promptUndo[len(m.promptUndo)-1]
	m.promptUndo = m.promptUndo[:len(m.promptUndo)-1]
	m.promptRedo = append(m.promptRedo, m.prompts.Input)
	m.prompts.Input = prev
	m.prompts.Cursor = len([]rune(prev))
}

func (m *model) promptRedoStep() {
	if !m.prompts.Active() || m.prompts.ConfirmMode || len(m.promptRedo) == 0 {
		return
	}
	next := m.promptRedo[len(m.promptRedo)-1]
	m.promptRedo = m.promptRedo[:len(m.promptRedo)-1]
	m.promptUndo = append(m.promptUndo, m.prompts.Input)
	m.prompts.Input = next
	m.prompts.Cursor = len([]rune(next))
}

func (m *model) clampPromptCursor() {
	r := []rune(m.prompts.Input)
	if m.prompts.Cursor < 0 {
		m.prompts.Cursor = 0
	}
	if m.prompts.Cursor > len(r) {
		m.prompts.Cursor = len(r)
	}
}

func (m *model) promptMoveCursor(delta int) {
	m.prompts.Cursor += delta
	m.clampPromptCursor()
	m.promptSelAnchor = -1
}

func (m *model) promptMoveCursorSelecting(delta int) {
	if m.promptSelAnchor < 0 {
		m.promptSelAnchor = m.prompts.Cursor
	}
	m.prompts.Cursor += delta
	m.clampPromptCursor()
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (m *model) promptMoveWordLeft() {
	r := []rune(m.prompts.Input)
	m.clampPromptCursor()
	i := m.prompts.Cursor
	if i <= 0 {
		m.prompts.Cursor = 0
		return
	}
	// Skip separators first.
	for i > 0 && !isWordRune(r[i-1]) {
		i--
	}
	// Then skip the previous word.
	for i > 0 && isWordRune(r[i-1]) {
		i--
	}
	m.prompts.Cursor = i
	m.promptSelAnchor = -1
}

func (m *model) promptMoveWordRight() {
	r := []rune(m.prompts.Input)
	m.clampPromptCursor()
	i := m.prompts.Cursor
	if i >= len(r) {
		m.prompts.Cursor = len(r)
		return
	}
	// Skip current word if in one.
	for i < len(r) && isWordRune(r[i]) {
		i++
	}
	// Skip separators to next word.
	for i < len(r) && !isWordRune(r[i]) {
		i++
	}
	m.prompts.Cursor = i
	m.promptSelAnchor = -1
}

func (m *model) promptMoveWordLeftSelecting() {
	if m.promptSelAnchor < 0 {
		m.promptSelAnchor = m.prompts.Cursor
	}
	r := []rune(m.prompts.Input)
	m.clampPromptCursor()
	i := m.prompts.Cursor
	if i <= 0 {
		m.prompts.Cursor = 0
		return
	}
	for i > 0 && !isWordRune(r[i-1]) {
		i--
	}
	for i > 0 && isWordRune(r[i-1]) {
		i--
	}
	m.prompts.Cursor = i
}

func (m *model) promptMoveWordRightSelecting() {
	if m.promptSelAnchor < 0 {
		m.promptSelAnchor = m.prompts.Cursor
	}
	r := []rune(m.prompts.Input)
	m.clampPromptCursor()
	i := m.prompts.Cursor
	if i >= len(r) {
		m.prompts.Cursor = len(r)
		return
	}
	for i < len(r) && isWordRune(r[i]) {
		i++
	}
	for i < len(r) && !isWordRune(r[i]) {
		i++
	}
	m.prompts.Cursor = i
}

func (m *model) promptMoveHome() {
	m.prompts.Cursor = 0
	m.promptSelAnchor = -1
}

func (m *model) promptMoveEnd() {
	m.prompts.Cursor = len([]rune(m.prompts.Input))
	m.promptSelAnchor = -1
}

func (m *model) promptMoveHomeSelecting() {
	if m.promptSelAnchor < 0 {
		m.promptSelAnchor = m.prompts.Cursor
	}
	m.prompts.Cursor = 0
}

func (m *model) promptMoveEndSelecting() {
	if m.promptSelAnchor < 0 {
		m.promptSelAnchor = m.prompts.Cursor
	}
	m.prompts.Cursor = len([]rune(m.prompts.Input))
}

func (m *model) promptSelectionRange() (int, int, bool) {
	if m.promptSelAnchor < 0 {
		return 0, 0, false
	}
	m.clampPromptCursor()
	anchor := max(m.promptSelAnchor, 0)
	maxLen := len([]rune(m.prompts.Input))
	if anchor > maxLen {
		anchor = maxLen
	}
	start := anchor
	end := m.prompts.Cursor
	if start > end {
		start, end = end, start
	}
	if start == end {
		return 0, 0, false
	}
	return start, end, true
}

func (m *model) promptHasSelection() bool {
	_, _, ok := m.promptSelectionRange()
	return ok
}

func (m *model) promptSelectedText() string {
	start, end, ok := m.promptSelectionRange()
	if !ok {
		return ""
	}
	r := []rune(m.prompts.Input)
	return string(r[start:end])
}

func (m *model) promptCopySelection() bool {
	if m.promptSecret {
		return false // secrets cannot be copied to the clipboard
	}
	s := m.promptSelectedText()
	if s == "" {
		return false
	}
	m.promptClipboard = s
	return true
}

func (m *model) promptDeleteSelection() bool {
	start, end, ok := m.promptSelectionRange()
	if !ok {
		return false
	}
	r := []rune(m.prompts.Input)
	next := string(r[:start]) + string(r[end:])
	m.setPromptInputWithCursor(next, start)
	return true
}

func (m *model) promptCutSelection() bool {
	if m.promptSecret {
		return false // secrets cannot be copied to the clipboard
	}
	if !m.promptCopySelection() {
		return false
	}
	return m.promptDeleteSelection()
}

func (m *model) promptInsertRunes(rs []rune) {
	if len(rs) == 0 {
		return
	}
	if m.promptHasSelection() {
		m.promptDeleteSelection()
	}
	base := []rune(m.prompts.Input)
	m.clampPromptCursor()
	cur := m.prompts.Cursor
	next := string(base[:cur]) + string(rs) + string(base[cur:])
	m.setPromptInputWithCursor(next, cur+len(rs))
}

func (m *model) promptBackspace() {
	if m.promptDeleteSelection() {
		return
	}
	base := []rune(m.prompts.Input)
	m.clampPromptCursor()
	if m.prompts.Cursor == 0 || len(base) == 0 {
		return
	}
	cur := m.prompts.Cursor
	next := string(base[:cur-1]) + string(base[cur:])
	m.setPromptInputWithCursor(next, cur-1)
}

func (m *model) promptDelete() {
	if m.promptDeleteSelection() {
		return
	}
	base := []rune(m.prompts.Input)
	m.clampPromptCursor()
	if len(base) == 0 || m.prompts.Cursor >= len(base) {
		return
	}
	cur := m.prompts.Cursor
	next := string(base[:cur]) + string(base[cur+1:])
	m.setPromptInputWithCursor(next, cur)
}

func (m *model) promptPasteClipboard() bool {
	if m.promptClipboard == "" {
		return false
	}
	m.promptInsertRunes([]rune(m.promptClipboard))
	return true
}

func clampCursor(value string, cursor *int) {
	maxLen := len([]rune(value))
	if *cursor < 0 {
		*cursor = 0
	}
	if *cursor > maxLen {
		*cursor = maxLen
	}
}

func selectionRange(value string, cursor, anchor int) (int, int, bool) {
	if anchor < 0 {
		return 0, 0, false
	}
	maxLen := len([]rune(value))
	if anchor > maxLen {
		anchor = maxLen
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > maxLen {
		cursor = maxLen
	}
	start, end := anchor, cursor
	if start > end {
		start, end = end, start
	}
	return start, end, start < end
}

func textMoveCursor(value string, cursor, anchor *int, delta int, selecting bool) {
	if selecting {
		if *anchor < 0 {
			*anchor = *cursor
		}
	} else {
		*anchor = -1
	}
	*cursor += delta
	clampCursor(value, cursor)
}

func textMoveBoundary(value string, cursor, anchor *int, toEnd, selecting bool) {
	if selecting {
		if *anchor < 0 {
			*anchor = *cursor
		}
	} else {
		*anchor = -1
	}
	if toEnd {
		*cursor = len([]rune(value))
	} else {
		*cursor = 0
	}
}

func textMoveWord(value string, cursor, anchor *int, right, selecting bool) {
	if selecting {
		if *anchor < 0 {
			*anchor = *cursor
		}
	} else {
		*anchor = -1
	}
	r := []rune(value)
	clampCursor(value, cursor)
	i := *cursor
	if right {
		if i >= len(r) {
			*cursor = len(r)
			return
		}
		for i < len(r) && isWordRune(r[i]) {
			i++
		}
		for i < len(r) && !isWordRune(r[i]) {
			i++
		}
		*cursor = i
		return
	}
	if i <= 0 {
		*cursor = 0
		return
	}
	for i > 0 && !isWordRune(r[i-1]) {
		i--
	}
	for i > 0 && isWordRune(r[i-1]) {
		i--
	}
	*cursor = i
}

func textInsert(value *string, cursor, anchor *int, rs []rune) {
	if len(rs) == 0 {
		return
	}
	start, end, ok := selectionRange(*value, *cursor, *anchor)
	r := []rune(*value)
	if ok {
		r = append(r[:start], r[end:]...)
		*cursor = start
		*anchor = -1
	}
	clampCursor(string(r), cursor)
	cur := *cursor
	next := string(r[:cur]) + string(rs) + string(r[cur:])
	*value = next
	*cursor = cur + len(rs)
	*anchor = -1
}

func textBackspace(value *string, cursor, anchor *int) {
	r := []rune(*value)
	start, end, ok := selectionRange(*value, *cursor, *anchor)
	if ok {
		*value = string(append(r[:start], r[end:]...))
		*cursor = start
		*anchor = -1
		return
	}
	clampCursor(*value, cursor)
	if *cursor == 0 || len(r) == 0 {
		return
	}
	cur := *cursor
	*value = string(append(r[:cur-1], r[cur:]...))
	*cursor = cur - 1
	*anchor = -1
}

func textDelete(value *string, cursor, anchor *int) {
	r := []rune(*value)
	start, end, ok := selectionRange(*value, *cursor, *anchor)
	if ok {
		*value = string(append(r[:start], r[end:]...))
		*cursor = start
		*anchor = -1
		return
	}
	clampCursor(*value, cursor)
	if *cursor >= len(r) || len(r) == 0 {
		return
	}
	cur := *cursor
	*value = string(append(r[:cur], r[cur+1:]...))
	*anchor = -1
}

func textCopy(value string, cursor, anchor int) (string, bool) {
	start, end, ok := selectionRange(value, cursor, anchor)
	if !ok {
		return "", false
	}
	r := []rune(value)
	return string(r[start:end]), true
}

func renameBaseEndIndex(name string) int {
	lastDot := strings.LastIndex(name, ".")
	if lastDot > 0 {
		return len([]rune(name[:lastDot]))
	}
	return len([]rune(name))
}

func (m *model) applyRenameSelectionPreset(name string) {
	if !m.renameSelectBase {
		return
	}
	end := renameBaseEndIndex(name)
	if end <= 0 {
		end = len([]rune(name))
	}
	m.promptSelAnchor = 0
	m.prompts.Cursor = end
	m.clampPromptCursor()
}

func (m *model) cancelPrompt() {
	if m.prompts.Active() {
		title, _, _ := strings.Cut(m.prompts.Title, "\n") // the rest is a list or a preview
		m.status = uiText("st_canceled", map[string]any{"Value": title}, "Canceled "+title)
	}
	switch m.prompts.Kind {
	case prompt.KindDelete, prompt.KindTrashFallback, prompt.KindProtected:
		m.cancelDelete() // or the forgotten delete would count as a pending operation
	}
	m.prompts.Close()
}

func (m *model) backFromSubmenu() bool {
	if !m.prompts.Active() || !m.prompts.ConfirmMode {
		return false
	}
	switch m.prompts.Kind {
	case prompt.KindPrefs:
		switch m.prefsMode {
		case "preview_media":
			m.openPrefsAt("media")
			m.status = uiText("st_back_to_preferences", nil, "Back to Preferences")
			return true
		case "policy":
			m.openPrefsAt("policy")
			m.status = uiText("st_back_to_preferences", nil, "Back to Preferences")
			return true
		case "caret":
			m.openPrefsAt("caret")
			m.status = uiText("st_back_to_preferences", nil, "Back to Preferences")
			return true
		case "keymap", "keymap_capture":
			m.openPrefsAt("keymap")
			m.status = uiText("st_back_to_preferences", nil, "Back to Preferences")
			return true
		}
	case prompt.KindConnections:
		if m.connectionMode == "existing" || m.connectionMode == "delete_confirm" {
			m.openConnectionsRoot()
			m.status = uiText("st_back_to_connections", nil, "Back to Connections")
			return true
		}
	}
	return false
}
