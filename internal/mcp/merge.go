package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
)

// ServerChange describes the sync action for one MCP server entry.
type ServerChange struct {
	Name   string `json:"name"`
	Action string `json:"action"` // "add", "update", "unchanged"
}

// LoadSourceServers reads the canonical .agents/mcp.json and extracts the server map.
// It looks up "mcpServers", falling back to "servers" if present.
func LoadSourceServers(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse source MCP JSON %q: %w", path, err)
	}
	for _, key := range []string{"mcpServers", "servers"} {
		if raw, ok := root[key]; ok {
			m, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("source MCP %q key %q must be a JSON object", path, key)
			}
			return m, nil
		}
	}
	return map[string]any{}, nil
}

// ReadTargetJSON reads an existing target MCP JSON file into a generic map.
// Returns an empty map if the file does not exist.
func ReadTargetJSON(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, false, nil
		}
		return nil, false, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true, nil
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, true, fmt.Errorf("parse target MCP JSON %q: %w", path, err)
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, true, nil
}

// ComputeChanges compares canonical managed servers against the target JSON's server map.
func ComputeChanges(sourceServers map[string]any, targetRoot map[string]any, jsonKey string) ([]ServerChange, error) {
	existing := extractServerMap(targetRoot, jsonKey)

	names := make([]string, 0, len(sourceServers))
	for k := range sourceServers {
		names = append(names, k)
	}
	sort.Strings(names)

	var changes []ServerChange
	for _, name := range names {
		srcVal := sourceServers[name]
		curVal, ok := existing[name]
		if !ok {
			changes = append(changes, ServerChange{Name: name, Action: "add"})
			continue
		}
		if jsonEqual(srcVal, curVal) {
			changes = append(changes, ServerChange{Name: name, Action: "unchanged"})
		} else {
			changes = append(changes, ServerChange{Name: name, Action: "update"})
		}
	}
	return changes, nil
}

// Merge merges sourceServers into targetRoot[jsonKey] non-destructively.
// All unrelated top-level keys and unmanaged MCP servers in targetRoot are preserved intact.
func Merge(sourceServers map[string]any, targetRoot map[string]any, jsonKey string) ([]byte, []string, []ServerChange, bool, error) {
	changes, err := ComputeChanges(sourceServers, targetRoot, jsonKey)
	if err != nil {
		return nil, nil, nil, false, err
	}

	dirty := false
	for _, ch := range changes {
		if ch.Action != "unchanged" {
			dirty = true
			break
		}
	}

	merged := deepCopyMap(targetRoot)
	targetServers := extractServerMap(merged, jsonKey)
	if targetServers == nil {
		targetServers = map[string]any{}
	}

	managedNames := make([]string, 0, len(sourceServers))
	for name, val := range sourceServers {
		targetServers[name] = val
		managedNames = append(managedNames, name)
	}
	sort.Strings(managedNames)
	merged[jsonKey] = targetServers

	encoded, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return nil, nil, nil, false, err
	}
	encoded = append(encoded, '\n')
	return encoded, managedNames, changes, dirty, nil
}

func extractServerMap(root map[string]any, jsonKey string) map[string]any {
	if root == nil {
		return map[string]any{}
	}
	raw, ok := root[jsonKey]
	if !ok {
		return map[string]any{}
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return m
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func jsonEqual(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ja, jb)
}
