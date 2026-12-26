package app

import (
	"image/color"
	"maps"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"charm.land/log/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/session"
	"github.com/arashizadi/bc/internal/theme"
	"github.com/arashizadi/bc/internal/userdata"
	"github.com/charmbracelet/x/ansi"
)

// prefItem is a row of a Preferences menu. Its action either changes a setting, after which
// the menu is shown again, or opens another window.
type prefItem struct {
	id, label, value string
	run              func(m *model)
}

// setting is a prefItem that changes a value and saves it.
func setting(id, label, value string, change func(m *model)) prefItem {
	return prefItem{id: id, label: label, value: value, run: func(m *model) {
		change(m)
		m.saveUserData()
		m.status = uiText("st_applied_new_preferences_config", nil, "Applied new Preferences config")
		m.reopenPrefs(id)
	}}
}

func (m *model) prefsRootItems() []prefItem {
	return []prefItem{
		{"mouse", uiText("m_opt_mouse", nil, "Mouse"), onOff(m.enableMouse), func(m *model) {
			m.enableMouse = !m.enableMouse
			m.saveUserData()
			m.status = uiText("m_status_mouse_toggle", nil, "Mouse setting updated")
			m.reopenPrefs("mouse")
		}},
		setting("shadow", uiText("m_opt_shadow", nil, "Dialog shadows"), onOff(m.renderShadows), func(m *model) { m.renderShadows = !m.renderShadows }),
		setting("icons", uiText("m_opt_icons", nil, "File icons"), onOff(m.renderIcons), func(m *model) { m.renderIcons = !m.renderIcons }),
		setting("preview", uiText("m_opt_preview_enter", nil, "Enter previews files"), onOff(m.previewOnEnter), func(m *model) { m.previewOnEnter = !m.previewOnEnter }),
		setting("rename", uiText("m_opt_rename_select", nil, "Rename selects the name without extension"), onOff(m.renameSelectBase), func(m *model) { m.renameSelectBase = !m.renameSelectBase }),
		{"theme", uiText("m_opt_theme", nil, "Theme"), m.themePreset(), func(m *model) { m.cycleTheme(); m.reopenPrefs("theme") }},
		setting("motion", uiText("m_opt_reduced_motion", nil, "Reduced motion (no shadows or animation)"), onOff(m.reducedMotion), func(m *model) { m.reducedMotion = !m.reducedMotion }),
		{"media", uiText("m_opt_media_preview_support", nil, "Media previews"), onOff(m.previewMediaOn) + " ›", func(m *model) { m.openPreviewMediaMenu(0) }},
		{"policy", uiText("m_opt_file_exist_policy", nil, "When a file already exists"), policyName(m.queuePolicy) + " ›", func(m *model) { m.openPolicyMenu(0) }},
		{"caret", uiText("m_opt_caret", nil, "Text cursor"), caretName(m.caretStyle) + " ›", func(m *model) { m.openCaretMenu(0) }},
		{"keymap", uiText("m_opt_keyboard_mapping", nil, "Keyboard mapping"), m.keymapName() + " ›", func(m *model) { m.openKeymapMenu(0) }},
		{"keys", uiText("m_opt_keyboard_diagnostics", nil, "Keyboard diagnostics"), "›", func(m *model) {
			m.openPrompt(prompt.KindHelp, uiText("m_title_keyboard_diagnostics", nil, "Keyboard diagnostics"), "")
			m.status = uiText("st_keyboard_diagnostics_opened", nil, "Keyboard diagnostics opened")
		}},
		{"close", uiText("m_opt_close", nil, "Close"), "", func(m *model) { m.prompts.Close() }},
	}
}

func (m *model) prefsMediaItems() []prefItem {
	toggle := func(id, label string, v func(m *model) *bool) prefItem {
		return setting(id, label, onOff(*v(m)), func(m *model) { *v(m) = !*v(m) })
	}
	return []prefItem{
		toggle("all", uiText("m_opt_media_master", nil, "Media previews"), func(m *model) *bool { return &m.previewMediaOn }),
		toggle("image", uiText("m_opt_media_image", nil, "Images"), func(m *model) *bool { return &m.previewImageOn }),
		toggle("video", uiText("m_opt_media_video", nil, "Video details"), func(m *model) *bool { return &m.previewVideoOn }),
		toggle("audio", uiText("m_opt_media_audio", nil, "Audio details"), func(m *model) *bool { return &m.previewAudioOn }),
		toggle("pdf", uiText("m_opt_media_pdf", nil, "PDF text"), func(m *model) *bool { return &m.previewPDFOn }),
		setting("tools", uiText("m_opt_media_backend", nil, "Tools"), m.previewBackend, func(m *model) {
			if m.previewBackend == mediaBackendFull {
				m.previewBackend = mediaBackendBuiltin
			} else {
				m.previewBackend = mediaBackendFull
			}
		}),
		{"back", uiText("m_opt_back", nil, "Back"), "", func(m *model) { m.openPrefsAt("media") }},
	}
}

func (m *model) showPrefItems(mode, title string, items []prefItem, selected int) {
	m.prefsMode = mode
	opts := make([]string, len(items))
	for i, it := range items {
		opts[i] = it.label
		if it.value != "" {
			opts[i] += "\t" + it.value // menuRow lines the values up
		}
	}
	m.openConfirm(prompt.KindPrefs, title, opts, selected)
}

func (m *model) openPrefsMenuAt(selected int) {
	m.showPrefItems("root", uiText("m_title_preferences", nil, "Preferences"), m.prefsRootItems(), selected)
}

// openPrefsAt opens Preferences with the cursor on the row named id.
func (m *model) openPrefsAt(id string) {
	m.openPrefsMenuAt(max(0, slices.IndexFunc(m.prefsRootItems(), func(it prefItem) bool { return it.id == id })))
}

func (m *model) openPreviewMediaMenu(selected int) {
	m.showPrefItems("preview_media", uiText("m_title_media_preview_support", nil, "Media previews"), m.prefsMediaItems(), selected)
}

// reopenPrefs shows the current menu again after one of its settings changed.
func (m *model) reopenPrefs(id string) {
	if m.prefsMode == "preview_media" {
		m.openPreviewMediaMenu(max(0, slices.IndexFunc(m.prefsMediaItems(), func(it prefItem) bool { return it.id == id })))
		return
	}
	m.openPrefsAt(id)
}

func policyName(p ops.ConflictPolicy) string {
	switch p {
	case ops.ConflictOverwrite:
		return uiText("policy_overwrite", nil, "overwrite")
	case ops.ConflictRename:
		return uiText("policy_rename", nil, "keep both")
	case ops.ConflictAsk:
		return uiText("policy_ask", nil, "ask")
	case ops.ConflictNewer:
		return uiText("policy_newer", nil, "overwrite older")
	}
	return uiText("policy_skip", nil, "skip")
}

func caretName(style string) string {
	switch style {
	case "block":
		return uiText("caret_block", nil, "block")
	case "underline":
		return uiText("caret_underline", nil, "underline")
	case "none":
		return uiText("caret_none", nil, "none")
	}
	return uiText("caret_bar", nil, "bar")
}

// markCurrent shows a check mark in the value column of the option in effect.
func markCurrent(label string, current bool) string {
	if current {
		return label + "\t✓"
	}
	return label
}

func (m *model) openPolicyMenu(selected int) {
	m.prefsMode = "policy"
	at := func(p ops.ConflictPolicy) bool { return m.queuePolicy == p }
	m.openConfirm(prompt.KindPrefs, uiText("m_title_policy", nil, "When a file already exists"), []string{
		markCurrent("Skip: keep existing files; folders still merge in new files", at(ops.ConflictSkip)),
		markCurrent("Overwrite: replace existing files; folders merge, extra files stay", at(ops.ConflictOverwrite)),
		markCurrent("Keep both: rename the incoming item (\"name (1)\")", at(ops.ConflictRename)),
		markCurrent("Ask: decide for each existing file", at(ops.ConflictAsk)),
		markCurrent("Overwrite older: replace a file only when the incoming one is newer", at(ops.ConflictNewer)),
		uiText("m_opt_back", nil, "Back"),
	}, selected)
}

// caretStyles are the text cursor choices in menu order.
var caretStyles = []string{"block", "bar", "underline", "none"}

func (m *model) openCaretMenu(selected int) {
	m.prefsMode = "caret"
	current := m.caretStyle
	if current == "" {
		current = "bar"
	}
	glyphs := []string{" █", " |", " _", ""}
	opts := make([]string, 0, len(caretStyles)+1)
	for i, s := range caretStyles {
		opts = append(opts, markCurrent(caretName(s)+glyphs[i], s == current))
	}
	m.openConfirm(prompt.KindPrefs, uiText("m_title_caret", nil, "Text cursor"), append(opts, uiText("m_opt_back", nil, "Back")), selected)
}

func applyPreference(m *model, input string) {
	i := strings.ToLower(input)
	switch i {
	case "hidden=on":
		m.cfg.ShowHidden = true
		m.refreshAll()
	case "hidden=off":
		m.cfg.ShowHidden = false
		m.refreshAll()
	case "theme=terminal":
		m.setTheme("terminal")
		return
	case "shadow=on":
		m.renderShadows = true
		m.saveUserData()
		m.status = uiText("st_prompt_menu_shadow_enabled", nil, "Prompt/menu shadow enabled")
		return
	case "shadow=off":
		m.renderShadows = false
		m.saveUserData()
		m.status = uiText("st_prompt_menu_shadow_disabled", nil, "Prompt/menu shadow disabled")
		return
	case "shadow=toggle":
		m.renderShadows = !m.renderShadows
		m.saveUserData()
		if m.renderShadows {
			m.status = uiText("st_prompt_menu_shadow_enabled", nil, "Prompt/menu shadow enabled")
		} else {
			m.status = uiText("st_prompt_menu_shadow_disabled", nil, "Prompt/menu shadow disabled")
		}
		return
	case "icons=on":
		m.renderIcons = true
		m.saveUserData()
		m.status = uiText("st_icon_rendering_enabled", nil, "Icon rendering enabled")
		return
	case "icons=off":
		m.renderIcons = false
		m.saveUserData()
		m.status = uiText("st_icon_rendering_disabled", nil, "Icon rendering disabled")
		return
	case "icons=toggle":
		m.renderIcons = !m.renderIcons
		m.saveUserData()
		if m.renderIcons {
			m.status = uiText("st_icon_rendering_enabled", nil, "Icon rendering enabled")
		} else {
			m.status = uiText("st_icon_rendering_disabled", nil, "Icon rendering disabled")
		}
		return
	}
	m.status = uiText("st_preferences_updated", nil, "Preferences updated")
}

func (m *model) saveSession() {
	st := m.sessionState()
	if m.cfg.PersistentGlobalSelection {
		st.GlobalSelection = slices.Sorted(maps.Keys(m.globalSelection))
	}
	_ = session.Save(m.cfg.SessionPath, st)
	m.saveUserData()
	m.writeCwdFile()
}

// saveConfigKeys writes only the named settings (e.g. "connections") into config.yaml; the
// rest of the file, comments included, is left as the user wrote it.
//
// Connections and layouts added to the file since bc read it (in an editor, or by another
// bc) are kept.
func (m *model) saveConfigKeys(keys ...string) {
	if disk, err := config.Load(); err == nil && m.cfg.Source != "" && fileExists(disk.Source) {
		m.cfg.Connections = userdata.MergeList(m.savedConns, m.cfg.Connections, disk.Connections)
		m.cfg.Layouts = userdata.MergeList(m.savedLayouts, m.cfg.Layouts, disk.Layouts)
	}
	if m.configErr = saveConfigKeysFunc(m.cfg, keys...); m.configErr == nil {
		m.rememberConfig()
	}
	m.status = m.savedStatus("")
}

// savedStatus is the message after a change to config.yaml: done, or why it was not saved.
func (m *model) savedStatus(done string) string {
	if err := m.configErr; err != nil {
		return uiText("st_config_save_failed", map[string]any{"Value": err.Error()}, "Config save failed: "+err.Error())
	}
	return done
}

// rememberConfig notes the lists as config.yaml holds them now.
func (m *model) rememberConfig() {
	m.savedConns, m.savedLayouts = slices.Clone(m.cfg.Connections), slices.Clone(m.cfg.Layouts)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// saveConfigKeysFunc is replaced in tests that must not write a config file.
var saveConfigKeysFunc = config.SaveKeys

// saveUserData writes the preferences, bookmarks and visits, keeping what other bc windows
// saved in the meantime.
func (m *model) saveUserData() {
	mine := m.userState()
	st := mine
	if disk, ok, err := userdata.Load(m.cfg.UserDataPath); ok && err == nil {
		st = userdata.Merge(m.savedUser, mine, disk)
	}
	if err := userdata.Save(m.cfg.UserDataPath, st); err != nil {
		log.Warn("user data", "error", err)
		return
	}
	m.bookmarks, m.visits = slices.Clone(st.Bookmarks), maps.Clone(st.Visits)
	mine.Bookmarks, mine.Visits = st.Bookmarks, st.Visits
	m.savedUser = mine
}

// userState is what the user data file keeps.
func (m *model) userState() userdata.State {
	keyOverrides := map[string]string{}
	for a, combo := range m.keyActionToCombo {
		def := m.baseKeyBindings[a]
		if combo != "" && combo != def {
			keyOverrides[actionName(a)] = combo
		}
	}
	return userdata.State{
		RenderShadows:       m.renderShadows,
		RenderIcons:         m.renderIcons,
		PreviewOnEnter:      m.previewOnEnter,
		PreviewMediaOn:      m.previewMediaOn,
		PreviewImageOn:      m.previewImageOn,
		PreviewVideoOn:      m.previewVideoOn,
		PreviewAudioOn:      m.previewAudioOn,
		PreviewPDFOn:        m.previewPDFOn,
		PreviewMediaBackend: m.previewBackend,
		PreviewFlagsVersion: 1,
		ShowMonitorBar:      m.showMonitorBar,
		CaretStyle:          m.caretStyle,
		QueuePolicy:         string(m.queuePolicy),
		RenameSelectBase:    boolPtr(m.renameSelectBase),
		EnableMouse:         boolPtr(m.enableMouse),
		ThemePreset:         m.themeOverride,
		ReducedMotion:       m.reducedMotion,
		KeyOverrides:        keyOverrides,
		KeymapPreset:        m.keymapOverride,
		Bookmarks:           slices.Clone(m.bookmarks),
		Visits:              maps.Clone(m.visits),
	}
}

func (m *model) applyUserData(st userdata.State) {
	m.bookmarks, m.visits = st.Bookmarks, st.Visits
	if p := presetByName(st.KeymapPreset); p != nil && p.name != m.keymapName() {
		m.keymapOverride = p.name
		m.applyConfigKeybindings() // the preset is the base that remaps below are relative to
	}
	m.renderShadows = st.RenderShadows
	m.renderIcons = st.RenderIcons
	m.previewOnEnter = st.PreviewOnEnter
	if st.PreviewFlagsVersion > 0 {
		m.previewMediaOn = st.PreviewMediaOn
		m.previewImageOn = st.PreviewImageOn
		m.previewVideoOn = st.PreviewVideoOn
		m.previewAudioOn = st.PreviewAudioOn
		m.previewPDFOn = st.PreviewPDFOn
		if st.PreviewMediaBackend != "" {
			m.previewBackend = st.PreviewMediaBackend
		}
		if m.previewBackend != mediaBackendFull && m.previewBackend != mediaBackendBuiltin {
			m.previewBackend = mediaBackendFull
		}
	}
	m.showMonitorBar = st.ShowMonitorBar
	if st.CaretStyle != "" {
		m.caretStyle = st.CaretStyle
	}
	m.themeOverride = st.ThemePreset
	if st.ReducedMotion {
		m.reducedMotion = true
	}
	if st.QueuePolicy != "" {
		switch ops.ConflictPolicy(st.QueuePolicy) {
		case ops.ConflictSkip, ops.ConflictOverwrite, ops.ConflictRename, ops.ConflictAsk, ops.ConflictNewer:
			m.queuePolicy = ops.ConflictPolicy(st.QueuePolicy)
		}
	}
	if st.RenameSelectBase != nil {
		m.renameSelectBase = *st.RenameSelectBase
	}
	if st.EnableMouse != nil {
		m.enableMouse = *st.EnableMouse
	}
	if len(st.KeyOverrides) > 0 {
		for n, combo := range st.KeyOverrides {
			if a, ok := actionFromName(n); ok && strings.TrimSpace(combo) != "" {
				m.keyActionToCombo[a] = normalizeKey(combo)
			}
		}
		m.rebuildKeyOverrideIndex()
	}
}

func boolPtr(v bool) *bool {
	b := v
	return &b
}

// rebuildKeyOverrideIndex maps keys to actions. Iteration follows actionSpecs so that if two
// actions ever share a key the outcome is deterministic (the later spec wins).
func (m *model) rebuildKeyOverrideIndex() {
	idx := map[string]KeyAction{}
	for _, a := range remappableActions() {
		if k := normalizeKey(m.keyActionToCombo[a]); k != "" {
			idx[k] = a
		}
	}
	m.keyOverrideByKey = idx
	m.bindGen++
}

func (m model) resolveAction(msg tea.KeyPressMsg) KeyAction {
	if msg.String() == "ctrl+l" {
		return ActionClearLocalSelection
	}
	if kindOf(msg) == kindRunes && msg.Text == "S" {
		return ActionSort
	}
	if kindOf(msg) == kindRunes && msg.Text == "D" {
		return ActionDriveSwitchPrompt
	}
	key := normalizeKey(msg.String())
	if a, ok := m.keyOverrideByKey[key]; ok {
		return a
	}
	if a, ok := m.presetKeys[keyToken(msg)]; ok {
		return a
	}
	a := mapKey(msg)
	// A default key stops working once its action has been rebound elsewhere.
	if spec, ok := specFor(a); ok && spec.key == key && normalizeKey(m.keyActionToCombo[a]) != key {
		return ActionNone
	}
	return a
}

func (m *model) openKeymapMenu(selected int) {
	m.prefsMode = "keymap"
	actions := remappableActions()
	opts := make([]string, 0, len(actions)+3)
	m.keymapOptions = actions
	opts = append(opts, m.keymapPresetLabel())
	for _, a := range actions {
		opts = append(opts, actionDisplayName(a)+"\t"+keyDisplay(m.keyActionToCombo[a]))
	}
	opts = append(opts, uiText("m_opt_reset_keys", nil, "Reset to defaults"))
	opts = append(opts, uiText("m_opt_back", nil, "Back"))
	m.openConfirm(prompt.KindPrefs, uiText("m_opt_keyboard_mapping", nil, "Keyboard mapping"), opts, selected)
}

// captureKeyCombo fills the remap dialog with the combination just pressed, so nobody has
// to know how a key is spelled. Plain characters are still typed, and the keys that edit
// or close the dialog keep doing that.
func (m *model) captureKeyCombo(msg tea.KeyPressMsg) bool {
	if m.prompts.Kind != prompt.KindPrefs || m.prompts.ConfirmMode || m.prefsMode != "keymap_capture" || modifierBit(msg.Code) != 0 {
		return false
	}
	key := normalizeKey(msg.String())
	combo := strings.Contains(key, "ctrl+") || strings.Contains(key, "alt+")
	fkey := msg.Code >= tea.KeyF1 && msg.Code <= tea.KeyF12
	if !combo && !fkey && key != "insert" && key != "pgup" && key != "pgdown" {
		return false
	}
	m.prompts.Input = key
	m.prompts.Cursor = len([]rune(key))
	m.promptSelAnchor = -1
	return true
}

// resetKeyBindingsToDefault drops Preferences remaps, returning to defaults plus config.yaml.
func (m *model) resetKeyBindingsToDefault() {
	m.keyActionToCombo = maps.Clone(m.baseKeyBindings)
	m.rebuildKeyOverrideIndex()
	m.saveUserData()
}

func (m *model) recordKeyEvent(key string) {
	if key == "" {
		return
	}
	m.observedKeys[key]++
	m.lastKeys = append(m.lastKeys, key)
	if len(m.lastKeys) > 12 {
		m.lastKeys = m.lastKeys[len(m.lastKeys)-12:]
	}
}

func (m model) keyboardDiagnosticsText(w int) string {
	checks := []string{
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12",
		"insert", "delete", "home", "end", "pgup", "pgdown", "pause", "printscreen", "screenlock",
		"tab", "shift+tab", "shift+space", "shift+pause", "shift+printscreen",
	}
	const cell = 24
	perRow := max(1, w/cell)
	var b strings.Builder
	b.WriteString(uiText("kbd_intro", nil, "Keys this terminal has delivered so far (✓). Press a key to test it.") + "\n\n")
	for i, k := range checks {
		mark := mutedText("· " + keyDisplay(k))
		if m.observedKeys[k] > 0 {
			mark = lipgloss.NewStyle().Foreground(colSuccess).Render("✓ ") + keyDisplay(k)
		}
		b.WriteString(fitLine(mark, cell))
		if (i+1)%perRow == 0 {
			b.WriteByte('\n')
		}
	}
	if len(m.lastKeys) > 0 {
		b.WriteString("\n\n" + mutedText(uiText("kbd_recent", nil, "Last keys:")) + " " + safeName(strings.Join(m.lastKeys, "  ")))
	}
	b.WriteString("\n\n" + mutedText(uiText("kbd_tip", nil, "A key that stays unmarked is taken by the terminal: remap the action under Keyboard mapping.")))
	return ansi.Wrap(b.String(), w, "")
}

// themePreset is the preset in effect: a Preferences choice wins over config.
func (m model) themePreset() string {
	if m.themeOverride != "" {
		return m.themeOverride
	}
	return m.cfg.EffectiveThemePreset()
}

// applyCurrentTheme rebuilds styles from the active preset and config overrides.
func (m *model) applyCurrentTheme() {
	tokens, errs := theme.Resolve(m.themePreset(), m.cfg.Theme.Overrides)
	for _, err := range errs {
		log.Warn("theme", "error", err)
	}
	applyTheme(tokens)
	richDark.Store(m.themeIsDark())
}

// themeIsDark reports a dark background: from the preset, or for the "terminal" preset
// from the color the terminal reported (dark until it answers).
func (m model) themeIsDark() bool {
	switch m.themePreset() {
	case "minimal-light":
		return false
	case "terminal":
		return m.termBg != "light"
	}
	return true
}

// screenColors returns the background and text colors to give the whole screen while bc
// runs, or nils to keep the terminal's own. They are set only when the theme and the
// terminal disagree (a light theme in a dark terminal, or the reverse); otherwise the theme's
// text colors, meant for its own background, would be unreadable on the terminal's.
func (m model) screenColors() (bg, fg color.Color) {
	if m.themePreset() == "terminal" || colModalBg == nil || colText == nil {
		return nil, nil
	}
	if m.themeIsDark() == (m.termBg != "light") {
		return nil, nil
	}
	return colModalBg, colText
}

func (m *model) setTheme(name string) {
	m.themeOverride = name
	m.applyCurrentTheme()
	m.saveUserData()
	m.status = uiText("m_status_theme_set", map[string]any{"Name": name}, "Theme: "+name)
}

// cycleTheme switches to the next built-in preset.
func (m *model) cycleTheme() {
	cur := m.themePreset()
	next := theme.Names[0]
	for i, n := range theme.Names {
		if n == cur {
			next = theme.Names[(i+1)%len(theme.Names)]
			break
		}
	}
	m.setTheme(next)
}

// shadowsOn reports whether decorative modal shadows are drawn.
func (m model) shadowsOn() bool {
	return m.renderShadows && !m.reducedMotion
}

// applyConfigKeybindings layers config.yaml "keybindings" over the built-in defaults.
// The result is the base that Preferences remaps (saved in user data) are compared to.
func (m *model) applyConfigKeybindings() {
	m.keyActionToCombo = defaultActionBindings()
	m.applyKeymapPreset()
	explicit := map[KeyAction]bool{}
	for _, name := range slices.Sorted(maps.Keys(m.cfg.Keybindings)) {
		combo := m.cfg.Keybindings[name]
		a, ok := actionFromName(name)
		if !ok || strings.TrimSpace(combo) == "" {
			log.Warn("keybindings: ignoring unknown action or empty key", "action", name)
			continue
		}
		m.keyActionToCombo[a] = normalizeKey(combo)
		explicit[a] = true
	}
	// An explicitly configured key takes precedence over a default or preset key it
	// collides with.
	for a := range explicit {
		for b, combo := range m.keyActionToCombo {
			if b != a && !explicit[b] && combo == m.keyActionToCombo[a] {
				m.keyActionToCombo[b] = ""
			}
		}
		delete(m.presetKeys, m.keyActionToCombo[a])
	}
	m.baseKeyBindings = maps.Clone(m.keyActionToCombo)
	m.rebuildKeyOverrideIndex()
}
