package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseTOMLAndPresets(t *testing.T) {
	input := `
# Global settings
source_dir = ".agents"
link_strategy = "auto"
normalize_lf = true
add_managed_header = false

[[targets]]
name = "claude"
enabled = true

[[targets]]
name = "copilot"
enabled = true

[[targets]]
name = "custom-ide"
adapter = "custom"
instructions_dest = 'rules\custom.md'
mcp_config_dest = ".custom/mcp.json"
mcp_json_key = "servers"
`
	cfg, err := Parse(input, t.TempDir())
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.NormalizeLF != true || cfg.AddManagedHeader != false {
		t.Fatalf("unexpected bool flags: normalize_lf=%v add_managed_header=%v", cfg.NormalizeLF, cfg.AddManagedHeader)
	}
	if len(cfg.Targets) != 3 {
		t.Fatalf("expected 3 targets, got %d", len(cfg.Targets))
	}
	if cfg.Targets[0].InstructionsDest != "CLAUDE.md" || cfg.Targets[0].MCPJSONKey != "mcpServers" {
		t.Fatalf("claude preset mismatch: %+v", cfg.Targets[0])
	}
	if cfg.Targets[1].MCPJSONKey != "servers" || cfg.Targets[1].MCPConfigDest != ".vscode/mcp.json" {
		t.Fatalf("copilot preset mismatch: %+v", cfg.Targets[1])
	}
	if cfg.Targets[2].InstructionsDest != `rules\custom.md` {
		t.Fatalf("literal string path mismatch: %q", cfg.Targets[2].InstructionsDest)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []string{
		`link_strategy = "invalid"`,
		"[[targets]]\nname = \"a\"\nadapter = \"unknown\"",
		"[[targets]]\nname = \"dup\"\nadapter = \"claude\"\n[[targets]]\nname = \"dup\"\nadapter = \"gemini\"",
	}
	for i, tc := range cases {
		if _, err := Parse(tc, t.TempDir()); err == nil {
			t.Errorf("case %d: expected error, got nil", i)
		}
	}
}

func TestLoadFromDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agentsync.toml")
	if err := os.WriteFile(path, []byte(DefaultConfigTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cfg.Targets) != 6 {
		t.Fatalf("expected 6 starter targets, got %d", len(cfg.Targets))
	}
}
