// Package theme defines bc's color tokens (RFC §11) and built-in presets.
//
// A token value is a color spec understood by Lip Gloss: an ANSI index ("12"), an
// ANSI-256 index ("238"), or a hex color ("#7aa2f7"). An empty value means "no color",
// which lets the terminal's own palette show through.
package theme

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Tokens are the semantic colors the UI renders with.
type Tokens struct {
	Background      string // modal/panel background
	Text            string // primary text
	Muted           string // secondary text, hints, unfocused borders
	Accent          string // headers, modal borders
	Warning         string
	Error           string
	Success         string
	SelectionLocal  string // background of locally selected rows
	SelectionLocalF string // foreground of locally selected rows
	SelectionGlobal string // background of globally selected rows
	SelectionGlobF  string // foreground of globally selected rows
	BorderFocused   string
	BorderUnfocused string
	Progress        string
	Directory       string
	Queued          string
	ShadowHighlight string // no longer drawn; still accepted in theme files
	ShadowEdge      string // no longer drawn; still accepted in theme files
	ShadowDepth     string
	Series          [4]string // chart series colors

	// Controls: anything that can be clicked or pressed is drawn on a filled background so
	// it reads as a button, unlike plain informational text.
	Button        string // button background
	ButtonText    string // button label
	KeyCap        string // key-cap background (the "F5" part of a function-key button)
	KeyCapText    string
	Highlight     string // selected row/option background in menus
	HighlightText string
	ModifierHeld  string // footer ⇧/^ marks while Shift/Ctrl is held
}

// Names lists the built-in presets in display order.
var Names = []string{"minimal-dark", "minimal-light", "high-contrast", "terminal"}

var presets = map[string]Tokens{
	"minimal-dark": {
		Background: "0", Text: "7", Muted: "8", Accent: "14", Warning: "11", Error: "9", Success: "10",
		SelectionLocal: "238", SelectionLocalF: "11", SelectionGlobal: "236", SelectionGlobF: "13",
		BorderFocused: "12", BorderUnfocused: "8", Progress: "11", Directory: "10", Queued: "9",
		ShadowHighlight: "254", ShadowEdge: "252", ShadowDepth: "235",
		Series: [4]string{"10", "11", "12", "13"},
		Button: "237", ButtonText: "252", KeyCap: "14", KeyCapText: "16", Highlight: "24", HighlightText: "15", ModifierHeld: "15",
	},
	"minimal-light": {
		Background: "255", Text: "235", Muted: "244", Accent: "25", Warning: "130", Error: "160", Success: "28",
		SelectionLocal: "229", SelectionLocalF: "94", SelectionGlobal: "225", SelectionGlobF: "53",
		BorderFocused: "25", BorderUnfocused: "248", Progress: "130", Directory: "28", Queued: "160",
		ShadowHighlight: "255", ShadowEdge: "250", ShadowDepth: "250",
		Series: [4]string{"28", "130", "25", "90"},
		Button: "252", ButtonText: "235", KeyCap: "25", KeyCapText: "255", Highlight: "153", HighlightText: "17", ModifierHeld: "16",
	},
	"high-contrast": {
		Background: "16", Text: "15", Muted: "250", Accent: "51", Warning: "226", Error: "196", Success: "46",
		SelectionLocal: "226", SelectionLocalF: "16", SelectionGlobal: "90", SelectionGlobF: "15",
		BorderFocused: "15", BorderUnfocused: "250", Progress: "226", Directory: "46", Queued: "196",
		ShadowHighlight: "15", ShadowEdge: "250", ShadowDepth: "238",
		Series: [4]string{"46", "226", "51", "201"},
		Button: "238", ButtonText: "15", KeyCap: "51", KeyCapText: "16", Highlight: "21", HighlightText: "15", ModifierHeld: "15",
	},
	// terminal inherits the terminal's palette: only the 16 themeable ANSI colors and no
	// forced backgrounds, so the user's terminal color scheme decides the actual look.
	"terminal": {
		Background: "", Text: "", Muted: "8", Accent: "6", Warning: "3", Error: "1", Success: "2",
		SelectionLocal: "3", SelectionLocalF: "0", SelectionGlobal: "5", SelectionGlobF: "15",
		BorderFocused: "4", BorderUnfocused: "8", Progress: "3", Directory: "2", Queued: "1",
		ShadowHighlight: "7", ShadowEdge: "7", ShadowDepth: "8",
		Series: [4]string{"2", "3", "4", "5"},
		Button: "8", ButtonText: "15", KeyCap: "6", KeyCapText: "0", Highlight: "4", HighlightText: "15", ModifierHeld: "15",
	},
}

// Default is the preset used when none (or an unknown one) is configured.
const Default = "minimal-dark"

var colorSpec = regexp.MustCompile(`^(#[0-9a-fA-F]{6}|#[0-9a-fA-F]{3}|[0-9]{1,3})?$`)

// Resolve returns the tokens of preset with overrides applied. Override keys are token
// names in snake_case (e.g. "border_focused", "series_1"); invalid entries are reported
// and skipped so a typo never leaves the UI unusable.
func Resolve(preset string, overrides map[string]string) (Tokens, []error) {
	t, ok := presets[preset]
	if !ok {
		t = presets[Default]
	}
	var errs []error
	if !ok && preset != "" {
		errs = append(errs, fmt.Errorf("unknown theme preset %q, using %s", preset, Default))
	}
	fields := t.fieldMap()
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		v := strings.TrimSpace(overrides[k])
		ptr, ok := fields[strings.ToLower(k)]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("unknown theme token %q", k))
		case !colorSpec.MatchString(v):
			errs = append(errs, fmt.Errorf("invalid color %q for theme token %q", v, k))
		default:
			*ptr = v
		}
	}
	return t, errs
}

// TokenNames lists the override keys accepted by Resolve.
func TokenNames() []string {
	var t Tokens
	return slices.Sorted(maps.Keys(t.fieldMap()))
}

func (t *Tokens) fieldMap() map[string]*string {
	return map[string]*string{
		"background": &t.Background, "text": &t.Text, "muted": &t.Muted, "accent": &t.Accent,
		"warning": &t.Warning, "error": &t.Error, "success": &t.Success,
		"selection_local": &t.SelectionLocal, "selection_local_fg": &t.SelectionLocalF,
		"selection_global": &t.SelectionGlobal, "selection_global_fg": &t.SelectionGlobF,
		"border_focused": &t.BorderFocused, "border_unfocused": &t.BorderUnfocused,
		"progress": &t.Progress, "directory": &t.Directory, "queued": &t.Queued,
		"shadow_highlight": &t.ShadowHighlight, "shadow_edge": &t.ShadowEdge, "shadow_depth": &t.ShadowDepth,
		"series_1": &t.Series[0], "series_2": &t.Series[1], "series_3": &t.Series[2], "series_4": &t.Series[3],
		"button": &t.Button, "button_text": &t.ButtonText, "key_cap": &t.KeyCap, "key_cap_text": &t.KeyCapText,
		"highlight": &t.Highlight, "highlight_text": &t.HighlightText, "modifier_held": &t.ModifierHeld,
	}
}
