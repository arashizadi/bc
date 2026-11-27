package userdata

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"time"

	"github.com/arash/bc/internal/atomicfile"
)

// State stores persisted user preferences/settings.
type State struct {
	RenderShadows       bool              `json:"render_shadows"`
	RenderIcons         bool              `json:"render_icons"`
	PreviewOnEnter      bool              `json:"preview_on_enter"`
	PreviewMediaOn      bool              `json:"preview_media_on"`
	PreviewImageOn      bool              `json:"preview_image_on"`
	PreviewVideoOn      bool              `json:"preview_video_on"`
	PreviewAudioOn      bool              `json:"preview_audio_on"`
	PreviewPDFOn        bool              `json:"preview_pdf_on"`
	PreviewMediaBackend string            `json:"preview_media_backend"`
	PreviewFlagsVersion int               `json:"preview_flags_version"`
	ShowMonitorBar      bool              `json:"show_monitor_bar"`
	CaretStyle          string            `json:"caret_style"`
	QueuePolicy         string            `json:"queue_policy"`
	RenameSelectBase    *bool             `json:"rename_select_base,omitempty"`
	EnableMouse         *bool             `json:"enable_mouse,omitempty"`
	ThemePreset         string            `json:"theme_preset,omitzero"`
	ReducedMotion       bool              `json:"reduced_motion,omitzero"`
	KeyOverrides        map[string]string `json:"key_overrides,omitzero"`
	KeymapPreset        string            `json:"keymap_preset,omitzero"`
	// Bookmarks are pinned folders; Visits counts folder visits for the jump list.
	Bookmarks []string         `json:"bookmarks,omitzero"`
	Visits    map[string]Visit `json:"visits,omitzero"`
}

// Visit records how often and when a folder was last opened.
type Visit struct {
	Count float64   `json:"count"`
	Last  time.Time `json:"last"`
}

// Save writes user state to disk in JSON format.
func Save(path string, state State) error {
	b, err := json.Marshal(state, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write user data: %w", err)
	}
	return nil
}

// Load reads user state from disk and returns (state, found, error).
func Load(path string) (State, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return State{}, false, nil
		}
		return State{}, false, err
	}
	var state State
	if err := json.Unmarshal(b, &state); err != nil {
		return State{}, false, err
	}
	return state, true, nil
}

// Ensure loads user state or creates it using defaults when missing.
func Ensure(path string, defaults State) (State, error) {
	st, found, err := Load(path)
	if err != nil {
		return State{}, err
	}
	if found {
		return st, nil
	}
	if err := Save(path, defaults); err != nil {
		return State{}, err
	}
	return defaults, nil
}
