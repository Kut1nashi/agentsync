package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultConfigFile   = "agentsync.toml"
	DefaultSourceDir    = ".agents"
	DefaultBackupDir    = ".agentsync-backup"
	DefaultStateFile    = ".agentsync-state.json"
	DefaultLinkStrategy = "auto"
	DefaultMCPKey       = "mcpServers"
	ManagedHeader       = "<!-- managed by agentsync -->"
)

// Config represents a parsed agentsync.toml configuration.
type Config struct {
	BaseDir          string   `json:"-"`
	ConfigPath       string   `json:"config_path,omitempty"`
	SourceDir        string   `json:"source_dir"`
	BackupDir        string   `json:"backup_dir"`
	StateFile        string   `json:"state_file"`
	LinkStrategy     string   `json:"link_strategy"`
	NormalizeLF      bool     `json:"normalize_lf"`
	AddManagedHeader bool     `json:"add_managed_header"`
	Targets          []Target `json:"targets"`
}

// Target defines one AI coding agent destination.
type Target struct {
	Name             string `json:"name"`
	Adapter          string `json:"adapter"`
	Enabled          bool   `json:"enabled"`
	InstructionsDest string `json:"instructions_dest,omitempty"`
	SkillsDest       string `json:"skills_dest,omitempty"`
	MCPConfigDest    string `json:"mcp_config_dest,omitempty"`
	MCPJSONKey       string `json:"mcp_json_key,omitempty"`
	LinkStrategy     string `json:"link_strategy,omitempty"`
}

// Preset describes default paths and JSON keys for a known coding agent.
type Preset struct {
	InstructionsDest string
	SkillsDest       string
	MCPConfigDest    string
	MCPJSONKey       string
}

// BuiltinPresets returns project-relative defaults for supported AI coding agents.
var BuiltinPresets = map[string]Preset{
	"claude": {
		InstructionsDest: "CLAUDE.md",
		SkillsDest:       ".claude/skills",
		MCPConfigDest:    ".mcp.json",
		MCPJSONKey:       "mcpServers",
	},
	"codex": {
		InstructionsDest: "AGENTS.md",
		SkillsDest:       ".codex/skills",
		MCPConfigDest:    ".codex/mcp.json",
		MCPJSONKey:       "mcpServers",
	},
	"cursor": {
		InstructionsDest: ".cursorrules",
		SkillsDest:       ".cursor/skills",
		MCPConfigDest:    ".cursor/mcp.json",
		MCPJSONKey:       "mcpServers",
	},
	"gemini": {
		InstructionsDest: "GEMINI.md",
		SkillsDest:       ".gemini/skills",
		MCPConfigDest:    ".gemini/settings.json",
		MCPJSONKey:       "mcpServers",
	},
	"antigravity": {
		InstructionsDest: "AGENTS.md",
		SkillsDest:       ".antigravity/skills",
		MCPConfigDest:    ".antigravity/mcp_config.json",
		MCPJSONKey:       "mcpServers",
	},
	"copilot": {
		InstructionsDest: ".github/copilot-instructions.md",
		SkillsDest:       "",
		MCPConfigDest:    ".vscode/mcp.json",
		MCPJSONKey:       "servers",
	},
	"custom": {
		MCPJSONKey: "mcpServers",
	},
}

// Load reads, parses, applies defaults/presets, and validates an agentsync.toml file.
func Load(path string) (*Config, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve config path %q: %w", path, err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", absPath, err)
	}
	cfg, err := Parse(string(data), filepath.Dir(absPath))
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", absPath, err)
	}
	cfg.ConfigPath = absPath
	return cfg, nil
}

// Parse parses TOML config content with baseDir as the root for relative paths.
func Parse(content string, baseDir string) (*Config, error) {
	doc, err := parseTOML(content)
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		BaseDir:          baseDir,
		SourceDir:        DefaultSourceDir,
		BackupDir:        DefaultBackupDir,
		StateFile:        DefaultStateFile,
		LinkStrategy:     DefaultLinkStrategy,
		NormalizeLF:      true,
		AddManagedHeader: true,
	}

	if v, ok := doc.Root["source_dir"]; ok {
		s, err := asString("source_dir", v)
		if err != nil {
			return nil, err
		}
		cfg.SourceDir = s
	}
	if v, ok := doc.Root["backup_dir"]; ok {
		s, err := asString("backup_dir", v)
		if err != nil {
			return nil, err
		}
		cfg.BackupDir = s
	}
	if v, ok := doc.Root["state_file"]; ok {
		s, err := asString("state_file", v)
		if err != nil {
			return nil, err
		}
		cfg.StateFile = s
	}
	if v, ok := doc.Root["link_strategy"]; ok {
		s, err := asString("link_strategy", v)
		if err != nil {
			return nil, err
		}
		cfg.LinkStrategy = strings.ToLower(s)
	}
	if v, ok := doc.Root["normalize_lf"]; ok {
		b, err := asBool("normalize_lf", v)
		if err != nil {
			return nil, err
		}
		cfg.NormalizeLF = b
	}
	if v, ok := doc.Root["add_managed_header"]; ok {
		b, err := asBool("add_managed_header", v)
		if err != nil {
			return nil, err
		}
		cfg.AddManagedHeader = b
	}

	rawTargets := doc.ArrayTables["targets"]
	for i, rt := range rawTargets {
		t := Target{
			Enabled: true,
		}
		if v, ok := rt["name"]; ok {
			s, err := asString("targets.name", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.Name = s
		}
		if v, ok := rt["adapter"]; ok {
			s, err := asString("targets.adapter", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.Adapter = strings.ToLower(s)
		}
		if v, ok := rt["enabled"]; ok {
			b, err := asBool("targets.enabled", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.Enabled = b
		}
		if v, ok := rt["instructions_dest"]; ok {
			s, err := asString("targets.instructions_dest", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.InstructionsDest = s
		}
		if v, ok := rt["skills_dest"]; ok {
			s, err := asString("targets.skills_dest", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.SkillsDest = s
		}
		if v, ok := rt["mcp_config_dest"]; ok {
			s, err := asString("targets.mcp_config_dest", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.MCPConfigDest = s
		}
		if v, ok := rt["mcp_json_key"]; ok {
			s, err := asString("targets.mcp_json_key", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.MCPJSONKey = s
		}
		if v, ok := rt["link_strategy"]; ok {
			s, err := asString("targets.link_strategy", v)
			if err != nil {
				return nil, fmt.Errorf("targets[%d]: %w", i, err)
			}
			t.LinkStrategy = strings.ToLower(s)
		}

		// Infer adapter from name if omitted.
		if t.Adapter == "" {
			if _, ok := BuiltinPresets[strings.ToLower(t.Name)]; ok {
				t.Adapter = strings.ToLower(t.Name)
			} else {
				t.Adapter = "custom"
			}
		}
		if t.Name == "" {
			t.Name = t.Adapter
		}

		// Apply preset defaults for fields not explicitly specified.
		if preset, ok := BuiltinPresets[t.Adapter]; ok {
			if _, set := rt["instructions_dest"]; !set && t.InstructionsDest == "" {
				t.InstructionsDest = preset.InstructionsDest
			}
			if _, set := rt["skills_dest"]; !set && t.SkillsDest == "" {
				t.SkillsDest = preset.SkillsDest
			}
			if _, set := rt["mcp_config_dest"]; !set && t.MCPConfigDest == "" {
				t.MCPConfigDest = preset.MCPConfigDest
			}
			if _, set := rt["mcp_json_key"]; !set && t.MCPJSONKey == "" {
				t.MCPJSONKey = preset.MCPJSONKey
			}
		}
		if t.MCPJSONKey == "" {
			t.MCPJSONKey = DefaultMCPKey
		}

		cfg.Targets = append(cfg.Targets, t)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks configuration values for obvious errors.
func (c *Config) Validate() error {
	if !isValidStrategy(c.LinkStrategy) {
		return fmt.Errorf("invalid link_strategy %q (must be auto, symlink, junction, or copy)", c.LinkStrategy)
	}
	seen := make(map[string]bool)
	for i, t := range c.Targets {
		if t.Name == "" {
			return fmt.Errorf("targets[%d]: name cannot be empty", i)
		}
		if seen[t.Name] {
			return fmt.Errorf("duplicate target name %q", t.Name)
		}
		seen[t.Name] = true
		if _, ok := BuiltinPresets[t.Adapter]; !ok {
			return fmt.Errorf("target %q: unknown adapter %q", t.Name, t.Adapter)
		}
		if t.LinkStrategy != "" && !isValidStrategy(t.LinkStrategy) {
			return fmt.Errorf("target %q: invalid link_strategy %q", t.Name, t.LinkStrategy)
		}
	}
	return nil
}

func isValidStrategy(s string) bool {
	switch s {
	case "auto", "symlink", "junction", "copy":
		return true
	default:
		return false
	}
}

// ResolvePath resolves a config-relative path against BaseDir, leaving absolute paths intact.
// It also expands a leading "~/" to the user home directory when present.
func (c *Config) ResolvePath(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(c.BaseDir, p))
}

func (c *Config) SourceInstructionsPath() string {
	return filepath.Join(c.ResolvePath(c.SourceDir), "instructions.md")
}

func (c *Config) SourceSkillsDir() string {
	return filepath.Join(c.ResolvePath(c.SourceDir), "skills")
}

func (c *Config) SourceMCPPath() string {
	return filepath.Join(c.ResolvePath(c.SourceDir), "mcp.json")
}

func (c *Config) BackupDirAbs() string {
	return c.ResolvePath(c.BackupDir)
}

func (c *Config) StateFileAbs() string {
	return c.ResolvePath(c.StateFile)
}

// EffectiveStrategy returns the link strategy for a specific target.
func (c *Config) EffectiveStrategy(t Target) string {
	if t.LinkStrategy != "" {
		return t.LinkStrategy
	}
	return c.LinkStrategy
}

// ActiveTargets returns enabled targets, optionally filtered to a single target name.
func (c *Config) ActiveTargets(filterName string) ([]Target, error) {
	var out []Target
	found := false
	for _, t := range c.Targets {
		if filterName != "" {
			if t.Name == filterName {
				found = true
				out = append(out, t)
			}
			continue
		}
		if t.Enabled {
			out = append(out, t)
		}
	}
	if filterName != "" && !found {
		return nil, fmt.Errorf("target %q not found in config", filterName)
	}
	return out, nil
}

func asString(field string, v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string, got %T", field, v)
	}
	return s, nil
}

func asBool(field string, v any) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be a boolean, got %T", field, v)
	}
	return b, nil
}

// DefaultConfigTOML returns the annotated starter agentsync.toml created by `agentsync init`.
const DefaultConfigTOML = `# agentsync configuration
# Single source of truth for AI coding agent instructions, skills, and MCP configs.

source_dir = ".agents"
backup_dir = ".agentsync-backup"
state_file = ".agentsync-state.json"

# Link strategy for skill directories: auto | symlink | junction | copy
# In "auto" mode: tries symlink -> Windows NTFS junction -> SHA-256 copy.
link_strategy = "auto"

# Normalize CRLF/LF line endings when computing content hashes (avoids Windows/Linux false drift).
normalize_lf = true

# Prepend <!-- managed by agentsync --> header to copied instruction files.
add_managed_header = true

[[targets]]
name = "claude"
adapter = "claude"
enabled = true
instructions_dest = "CLAUDE.md"
skills_dest = ".claude/skills"
mcp_config_dest = ".mcp.json"
mcp_json_key = "mcpServers"

[[targets]]
name = "codex"
adapter = "codex"
enabled = true
instructions_dest = "AGENTS.md"
skills_dest = ".codex/skills"
mcp_config_dest = ".codex/mcp.json"
mcp_json_key = "mcpServers"

[[targets]]
name = "cursor"
adapter = "cursor"
enabled = true
instructions_dest = ".cursorrules"
skills_dest = ".cursor/skills"
mcp_config_dest = ".cursor/mcp.json"
mcp_json_key = "mcpServers"

[[targets]]
name = "gemini"
adapter = "gemini"
enabled = true
instructions_dest = "GEMINI.md"
skills_dest = ".gemini/skills"
mcp_config_dest = ".gemini/settings.json"
mcp_json_key = "mcpServers"

[[targets]]
name = "antigravity"
adapter = "antigravity"
enabled = false
instructions_dest = "AGENTS.md"
skills_dest = ".antigravity/skills"
mcp_config_dest = ".antigravity/mcp_config.json"
mcp_json_key = "mcpServers"

[[targets]]
name = "copilot"
adapter = "copilot"
enabled = false
instructions_dest = ".github/copilot-instructions.md"
mcp_config_dest = ".vscode/mcp.json"
mcp_json_key = "servers"
`

// DefaultInstructionsMD is the starter .agents/instructions.md content.
const DefaultInstructionsMD = `# Project Agent Instructions

Keep changes minimal, well-tested, and grounded in verified repository facts.

## Engineering Rules
- Follow existing code style, directory layout, and dependency constraints.
- Never hardcode API keys or secrets; use environment variables instead.
- Run relevant tests before completing a task.
`

// DefaultSkillMD is the starter .agents/skills/example-skill/SKILL.md content.
const DefaultSkillMD = `---
name: example-skill
description: Sample shared skill synchronized across coding agents by agentsync.
---

# Example Skill

Replace this file with reusable workflows, checklists, or domain guidance.
`

// DefaultMCPJSON is the starter .agents/mcp.json content.
const DefaultMCPJSON = `{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]
    }
  }
}
`
