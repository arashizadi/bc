package session

import (
	"fmt"

	"github.com/arashizadi/bc/internal/statefile"
	"github.com/arashizadi/bc/internal/tabs"
)

type State struct {
	LeftPath   string `json:"left_path"`
	RightPath  string `json:"right_path"`
	ActivePane int    `json:"active_pane"`
	ShowHidden bool   `json:"show_hidden"`

	Tabs            []tabs.NavTab `json:"tabs,omitzero"`
	ActiveTab       int           `json:"active_tab,omitzero"`
	Layout          string        `json:"layout,omitzero"`
	GlobalSelection []string      `json:"global_selection,omitzero"`

	// Multi-pane window state. LeftPath/RightPath mirror the first two panes.
	Panes          []string `json:"panes,omitzero"`
	PaneModes      []string `json:"pane_modes,omitzero"`
	PrevPane       int      `json:"prev_pane,omitzero"`
	PanesPerScreen int      `json:"panes_per_screen,omitzero"`
	Grid           [][2]int `json:"grid,omitzero"` // grid layout columns as [weight, rows]
}

// Save writes session state to disk in JSON format.
func Save(path string, state State) error {
	if err := statefile.Save(path, state); err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	return nil
}

// Load reads session state from disk and returns (state, found, error).
func Load(path string) (State, bool, error) {
	var state State
	found, err := statefile.Load(path, &state)
	if !found {
		return State{}, false, err
	}
	return state, true, nil
}
