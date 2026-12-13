package cache

import (
	"encoding/json"
	"errors"
	"os"
)

// View is the last map view.
type View struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Zoom float64 `json:"zoom"`
}

// State persists the last atlas and map view across launches.
type State struct {
	Schema     string `json:"schema"`
	LastAtlas  string `json:"last_atlas,omitempty"`
	LastPoints string `json:"last_points,omitempty"`
	LastArea   string `json:"last_area,omitempty"`
	View       *View  `json:"view,omitempty"`
}

// LoadState reads state.json, returning an empty state when it is missing.
func (c *Cache) LoadState() *State {
	state := &State{Schema: StateSchema}
	data, err := os.ReadFile(c.StatePath())
	if err != nil {
		return state
	}
	if err := json.Unmarshal(data, state); err != nil {
		return &State{Schema: StateSchema}
	}
	if state.Schema == "" {
		state.Schema = StateSchema
	}
	return state
}

// SaveState writes state.json atomically with private permissions.
func (c *Cache) SaveState(state *State) error {
	if state == nil {
		return errors.New("cache: nil state")
	}
	if state.Schema == "" {
		state.Schema = StateSchema
	}
	if err := c.EnsureDirs(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := c.StatePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.StatePath())
}
