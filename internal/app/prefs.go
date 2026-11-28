package app

import (
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/session"
	"github.com/arash/bc/internal/theme"
	"github.com/arash/bc/internal/userdata"
)

func (m *model) openPrefsMenuAt(selected int) {
	m.prefsMode = "root"
	m.openConfirm(prompt.KindPrefs, uiText("m_title_preferences", nil, "Preferences"), []string{
		m.prefToggleMouseLabel(),
		m.prefToggleShadowLabel(),
		m.prefToggleIconsLabel(),
		m.prefTogglePreviewLabel(),
		m.prefToggleRenameSelectLabel(),
		m.prefThemeLabel(),
		m.prefReducedMotionLabel(),
		uiText("m_opt_media_preview_support", nil, "Media Preview Support"),
		uiText("m_opt_file_exist_policy", nil, "File Already Exist Policy"),
		uiText("m_opt_caret", nil, "Caret"),
		uiText("m_opt_keyboard_mapping", nil, "Keyboard Mapping"),
		uiText("m_opt_keyboard_diagnostics", nil, "Keyboard diagnostics"),
		uiText("m_opt_close", nil, "Close"),
	}, selected)
}

func (m *model) prefToggleMouseLabel() string {
	if m.enableMouse {
		return uiText("m_opt_toggle_mouse_on", nil, "Enable mouse: [ON]")
	}
	return uiText("m_opt_toggle_mouse_off", nil, "Enable mouse: [OFF]")
}

func (m *model) prefToggleShadowLabel() string {
	if m.renderShadows {
		return uiText("m_opt_toggle_shadow_on", nil, "Render shadow: [ON]")
	}
	return uiText("m_opt_toggle_shadow_off", nil, "Render shadow: [OFF]")
}

func (m *model) prefToggleIconsLabel() string {
	if m.renderIcons {
		return uiText("m_opt_toggle_icons_on", nil, "Render icons: [ON]")
	}
	return uiText("m_opt_toggle_icons_off", nil, "Render icons: [OFF]")
}

func (m *model) prefTogglePreviewLabel() string {
	if m.previewOnEnter {
		return uiText("m_opt_toggle_preview_on", nil, "Preview on Enter: [ON]")
	}
	return uiText("m_opt_toggle_preview_off", nil, "Preview on Enter: [OFF]")
}

func (m *model) prefToggleRenameSelectLabel() string {
	if m.renameSelectBase {
		return uiText("m_opt_toggle_rename_select_on", nil, "Rename select name-only: [ON]")
	}
	return uiText("m_opt_toggle_rename_select_off", nil, "Rename select name-only: [OFF]")
}

func (m *model) prefMediaMasterLabel() string {
	if m.previewMediaOn {
		return uiText("m_opt_media_master_on", nil, "Media support: [ON]")
	}
	return uiText("m_opt_media_master_off", nil, "Media support: [OFF]")
}

func (m *model) prefMediaImageLabel() string {
	if m.previewImageOn {
		return uiText("m_opt_media_image_on", nil, "Image preview: [ON]")
	}
	return uiText("m_opt_media_image_off", nil, "Image preview: [OFF]")
}

func (m *model) prefMediaVideoLabel() string {
	if m.previewVideoOn {
		return uiText("m_opt_media_video_on", nil, "Video metadata: [ON]")
	}
	return uiText("m_opt_media_video_off", nil, "Video metadata: [OFF]")
}

func (m *model) prefMediaAudioLabel() string {
	if m.previewAudioOn {
		return uiText("m_opt_media_audio_on", nil, "Audio metadata: [ON]")
	}
	return uiText("m_opt_media_audio_off", nil, "Audio metadata: [OFF]")
}

func (m *model) prefMediaPDFLabel() string {
	if m.previewPDFOn {
		return uiText("m_opt_media_pdf_on", nil, "PDF preview: [ON]")
	}
	return uiText("m_opt_media_pdf_off", nil, "PDF preview: [OFF]")
}

func (m *model) prefMediaBackendLabel() string {
	return uiText("m_opt_media_backend", map[string]any{"Value": m.previewBackend}, "Media backend: "+m.previewBackend)
}

func (m *model) openPreviewMediaMenu(selected int) {
	m.prefsMode = "preview_media"
	m.openConfirm(prompt.KindPrefs, uiText("m_title_media_preview_support", nil, "Media Preview Support"), []string{
		m.prefMediaMasterLabel(),
		m.prefMediaImageLabel(),
		m.prefMediaVideoLabel(),
		m.prefMediaAudioLabel(),
		m.prefMediaPDFLabel(),
		m.prefMediaBackendLabel(),
		uiText("m_opt_back", nil, "Back"),
	}, selected)
}

func (m *model) openPolicyMenu(selected int) {
	m.prefsMode = "policy"
	current := "Skip"
	switch m.queuePolicy {
	case ops.ConflictOverwrite:
		current = "Overwrite"
	case ops.ConflictRename:
		current = "Keep Both"
	case ops.ConflictAsk:
		current = "Ask Me Anytime"
	case ops.ConflictNewer:
		current = "Overwrite Older"
	}
	m.openConfirm(prompt.KindPrefs, "File Already Exist Policy (Current: "+current+")", []string{
		"Skip - Keep existing files; folders still merge in new files",
		"Overwrite - Replace existing files; folders merge, extra files stay",
		"Keep Both - Rename the incoming item (\"name (1)\")",
		"Ask Me Anytime - Ask for each existing file",
		"Overwrite Older - Replace existing files only when the incoming one is newer",
		"Back",
	}, selected)
}

func (m *model) openCaretMenu(selected int) {
	m.prefsMode = "caret"
	current := "Bar"
	switch m.caretStyle {
	case "block":
		current = "Block"
	case "underline":
		current = "Underline"
	case "none":
		current = "None"
	}
	m.openConfirm(prompt.KindPrefs, "Caret Style (Current: "+current+")", []string{
		"Block  █  (filled block)",
		"Bar    |  (vertical bar)",
		"Underline  _  (underscore)",
		"None   (no caret)",
		"Back",
	}, selected)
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
func (m *model) saveConfigKeys(keys ...string) {
	if err := saveConfigKeysFunc(m.cfg, keys...); err != nil {
		m.status = uiText("st_config_save_failed", map[string]any{"Value": err.Error()}, "Config save failed: "+err.Error())
	}
}

// saveConfigKeysFunc is replaced in tests that must not write a config file.
var saveConfigKeysFunc = config.SaveKeys

func (m *model) saveUserData() {
	keyOverrides := map[string]string{}
	for a, combo := range m.keyActionToCombo {
		def := m.baseKeyBindings[a]
		if combo != "" && combo != def {
			keyOverrides[actionName(a)] = combo
		}
	}
	_ = userdata.Save(m.cfg.UserDataPath, userdata.State{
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
		Bookmarks:           m.bookmarks,
		Visits:              m.visits,
	})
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
		opts = append(opts, actionDisplayName(a)+" => "+m.keyActionToCombo[a])
	}
	opts = append(opts, "Reset to Defaults")
	opts = append(opts, "Back")
	m.openConfirm(prompt.KindPrefs, "Keyboard Mapping", opts, selected)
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

func (m model) keyboardDiagnosticsText() string {
	checks := []string{
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12",
		"insert", "delete", "home", "end", "pgup", "pgdown", "pause", "printscreen", "screenlock",
		"tab", "shift+tab", "shift+space", "shift+pause", "shift+printscreen",
	}
	var b strings.Builder
	b.WriteString("Keyboard Diagnostics\n\n")
	b.WriteString("Observed key sequences in this session:\n")
	for _, k := range checks {
		status := "missing"
		if m.observedKeys[k] > 0 {
			status = "ok"
		}
		b.WriteString(fmt.Sprintf("- %s: %s\n", k, status))
	}
	if len(m.lastKeys) > 0 {
		b.WriteString("\nRecent raw key strings:\n")
		for _, k := range m.lastKeys {
			b.WriteString("- " + k + "\n")
		}
	}
	b.WriteString("\nTip: If a key remains missing, map an alternate binding in your terminal or use a fallback key.")
	return b.String()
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

func (m model) prefThemeLabel() string {
	return uiText("m_opt_theme", map[string]any{"Name": m.themePreset()}, "Theme: "+m.themePreset())
}

func (m model) prefReducedMotionLabel() string {
	return uiText("m_opt_reduced_motion", map[string]any{"On": m.reducedMotion}, "Reduced motion")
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
