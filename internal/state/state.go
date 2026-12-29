package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// State tracks the last applied sync mode and hashes for every target.
type State struct {
	Version   int                    `json:"version"`
	UpdatedAt string                 `json:"updated_at"`
	Targets   map[string]TargetState `json:"targets"`
}

// TargetState records synchronized artifacts for a single coding agent target.
type TargetState struct {
	Instructions       *ResourceState `json:"instructions,omitempty"`
	Skills             *ResourceState `json:"skills,omitempty"`
	MCP                *ResourceState `json:"mcp,omitempty"`
	ManagedMCPServers  []string       `json:"managed_mcp_servers,omitempty"`
}

// ResourceState stores the concrete sync mode and content hash.
type ResourceState struct {
	Dest   string `json:"dest"`
	Mode   string `json:"mode"` // "symlink", "junction", "copy", "merge"
	SHA256 string `json:"sha256"`
}

// New creates an empty State instance.
func New() *State {
	return &State{
		Version: 1,
		Targets: make(map[string]TargetState),
	}
}

// Load reads state JSON from path; returns an empty State if the file does not exist.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return New(), nil
		}
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Targets == nil {
		s.Targets = make(map[string]TargetState)
	}
	if s.Version == 0 {
		s.Version = 1
	}
	return &s, nil
}

// Save writes state JSON to path atomically.
func (s *State) Save(path string) error {
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
