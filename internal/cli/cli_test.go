package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kut1nashi/agentsync/internal/config"
	"github.com/Kut1nashi/agentsync/internal/doctor"
	"github.com/Kut1nashi/agentsync/internal/fsutil"
	"github.com/Kut1nashi/agentsync/internal/state"
)

// TestEndToEndSandbox exercises init, dry-run, 5-target sync, non-destructive MCP merge,
// drift & masked secret leak detection, re-sync repair, and full rollback entirely in t.TempDir().
func TestEndToEndSandbox(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "agentsync.toml")

	// 1. Run `init`
	var out, errBuf bytes.Buffer
	if code := Run([]string{"init", "--dir", root}, &out, &errBuf); code != 0 {
		t.Fatalf("init failed (%d): %s", code, errBuf.String())
	}

	// Write a 5-target config inside the sandbox (enable antigravity too).
	fiveTargetTOML := `
source_dir = ".agents"
backup_dir = ".agentsync-backup"
state_file = ".agentsync-state.json"
link_strategy = "auto"
normalize_lf = true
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
enabled = true
instructions_dest = "AGY.md"
skills_dest = ".antigravity/skills"
mcp_config_dest = ".antigravity/mcp_config.json"
mcp_json_key = "mcpServers"
`
	if err := os.WriteFile(cfgPath, []byte(fiveTargetTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed pre-existing target files to verify unmanaged JSON preservation & rollback.
	origClaudeMD := "# Old manual Claude instructions\n"
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte(origClaudeMD), 0o644); err != nil {
		t.Fatal(err)
	}
	claudeMCPPath := filepath.Join(root, ".mcp.json")
	origClaudeMCP := `{
  "theme": "dark",
  "customFlag": true,
  "mcpServers": {
    "local-private": {
      "command": "node",
      "args": ["local.js"]
    }
  }
}
`
	if err := os.WriteFile(claudeMCPPath, []byte(origClaudeMCP), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. `sync --dry-run` must make ZERO writes.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"sync", "--config", cfgPath, "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("sync --dry-run failed (%d): %s", code, errBuf.String())
	}
	if fsutil.Exists(filepath.Join(root, "GEMINI.md")) {
		t.Fatalf("dry-run unexpectedly created GEMINI.md")
	}
	if data, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(data) != origClaudeMD {
		t.Fatalf("dry-run modified CLAUDE.md")
	}

	// 3. `diff --json` sanity check.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"diff", "--config", cfgPath, "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("diff failed (%d): %s", code, errBuf.String())
	}

	// 4. Real `sync`
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"sync", "--config", cfgPath}, &out, &errBuf); code != 0 {
		t.Fatalf("sync failed (%d): %s", code, errBuf.String())
	}

	// Verify state records valid mode for all 5 targets.
	st, err := state.Load(filepath.Join(root, ".agentsync-state.json"))
	if err != nil {
		t.Fatalf("load state failed: %v", err)
	}
	for _, name := range []string{"claude", "codex", "cursor", "gemini", "antigravity"} {
		ts, ok := st.Targets[name]
		if !ok || ts.Instructions == nil || ts.Skills == nil || ts.MCP == nil {
			t.Fatalf("target %s missing from state: %+v", name, ts)
		}
		switch ts.Skills.Mode {
		case "symlink", "junction", "copy":
		default:
			t.Fatalf("unexpected skills mode for %s: %q", name, ts.Skills.Mode)
		}
	}

	// Verify non-destructive MCP merge preserved theme, customFlag, and local-private server.
	mergedBytes, err := os.ReadFile(claudeMCPPath)
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(mergedBytes, &merged); err != nil {
		t.Fatal(err)
	}
	if merged["theme"] != "dark" || merged["customFlag"] != true {
		t.Fatalf("unmanaged top-level JSON fields were lost: %v", merged)
	}
	servers := merged["mcpServers"].(map[string]any)
	if _, ok := servers["local-private"]; !ok {
		t.Fatalf("unmanaged local-private MCP server was lost")
	}
	if _, ok := servers["filesystem"]; !ok {
		t.Fatalf("managed filesystem MCP server was not merged")
	}

	// Verify doctor is clean right after sync.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--config", cfgPath, "--strict"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected healthy doctor after sync, got code %d: %s %s", code, out.String(), errBuf.String())
	}

	// 5. Dirty one target file + inject a fake secret in source mcp.json.
	geminiMD := filepath.Join(root, "GEMINI.md")
	if err := os.WriteFile(geminiMD, []byte("# Dirty manual edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeSecret := "sk-TESTFAKE1234567890ABCDEFGH"
	srcMCPPath := filepath.Join(root, ".agents", "mcp.json")
	origSrcMCP, err := os.ReadFile(srcMCPPath)
	if err != nil {
		t.Fatal(err)
	}
	dirtySrcMCP := `{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."],
      "env": {
        "OPENAI_API_KEY": "` + fakeSecret + `"
      }
    }
  }
}
`
	if err := os.WriteFile(srcMCPPath, []byte(dirtySrcMCP), 0o644); err != nil {
		t.Fatal(err)
	}

	// `doctor --strict --json` must detect DRIFT and SECRET_LEAK (masked!) and return exit code 1.
	out.Reset()
	errBuf.Reset()
	code := Run([]string{"doctor", "--config", cfgPath, "--strict", "--json"}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit code 1 from doctor --strict, got %d", code)
	}
	if strings.Contains(out.String(), fakeSecret) {
		t.Fatalf("SECURITY FAILURE: doctor leaked plaintext secret in output!")
	}
	var docRep doctor.Report
	if err := json.Unmarshal(out.Bytes(), &docRep); err != nil {
		t.Fatalf("failed to parse doctor JSON: %v\n%s", err, out.String())
	}
	hasDrift := false
	hasSecret := false
	for _, f := range docRep.Findings {
		if f.Code == "DRIFT" {
			hasDrift = true
		}
		if f.Code == "SECRET_LEAK" {
			hasSecret = true
		}
	}
	if !hasDrift || !hasSecret {
		t.Fatalf("expected both DRIFT and SECRET_LEAK findings, got: %+v", docRep.Findings)
	}

	// Restore clean source mcp.json and re-sync to repair drift.
	if err := os.WriteFile(srcMCPPath, origSrcMCP, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"sync", "--config", cfgPath}, &out, &errBuf); code != 0 {
		t.Fatalf("re-sync failed (%d): %s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--config", cfgPath, "--strict"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected doctor OK after re-sync repair, got %d: %s", code, out.String())
	}

	// 6. Rollback to the FIRST snapshot (list is newest-first, so oldest is last).
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"rollback", "--list", "--config", cfgPath, "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("rollback --list failed (%d): %s", code, errBuf.String())
	}
	var snaps []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out.Bytes(), &snaps); err != nil {
		t.Fatalf("parse snapshots JSON: %v", err)
	}
	if len(snaps) < 1 {
		t.Fatalf("expected at least 1 snapshot")
	}
	firstSnap := snaps[len(snaps)-1].ID

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"rollback", firstSnap, "--config", cfgPath}, &out, &errBuf); code != 0 {
		t.Fatalf("rollback failed (%d): %s", code, errBuf.String())
	}

	// Verify CLAUDE.md and .mcp.json were restored 100% identically to pre-sync originals.
	gotClaudeMD, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotClaudeMD) != origClaudeMD {
		t.Fatalf("CLAUDE.md rollback mismatch:\ngot:  %q\nwant: %q", string(gotClaudeMD), origClaudeMD)
	}
	gotClaudeMCP, err := os.ReadFile(claudeMCPPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotClaudeMCP) != origClaudeMCP {
		t.Fatalf(".mcp.json rollback mismatch:\ngot:  %s\nwant: %s", string(gotClaudeMCP), origClaudeMCP)
	}
	if fsutil.Exists(filepath.Join(root, "GEMINI.md")) {
		t.Fatalf("expected newly created GEMINI.md to be removed on rollback to initial snapshot")
	}
}

func TestCRLFNormalizationNoFalseDrift(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "agentsync.toml")

	var out, errBuf bytes.Buffer
	if code := Run([]string{"init", "--dir", root}, &out, &errBuf); code != 0 {
		t.Fatalf("init failed: %s", errBuf.String())
	}
	if code := Run([]string{"sync", "--config", cfgPath, "--target", "claude"}, &out, &errBuf); code != 0 {
		t.Fatalf("sync failed: %s", errBuf.String())
	}

	// Convert CLAUDE.md to CRLF.
	claudePath := filepath.Join(root, "CLAUDE.md")
	data, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	crlf := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", "\r\n")
	if err := os.WriteFile(claudePath, []byte(crlf), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--config", cfgPath, "--target", "claude", "--strict"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected no drift on CRLF-only change when normalize_lf=true, got %d: %s", code, out.String())
	}

	// Confirm managed header exists.
	if !strings.HasPrefix(string(data), config.ManagedHeader) {
		t.Fatalf("expected managed header prefix in CLAUDE.md")
	}
}

func TestEnvVarPlaceholderNotFlaggedAsSecret(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "agentsync.toml")

	var out, errBuf bytes.Buffer
	if code := Run([]string{"init", "--dir", root}, &out, &errBuf); code != 0 {
		t.Fatalf("init failed: %s", errBuf.String())
	}
	safeMCP := `{
  "mcpServers": {
    "github": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-github"],
      "env": {
        "GITHUB_TOKEN": "${GITHUB_TOKEN}",
        "AUTH_HEADER": "Bearer ${API_TOKEN}"
      }
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(root, ".agents", "mcp.json"), []byte(safeMCP), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := Run([]string{"sync", "--config", cfgPath, "--target", "claude"}, &out, &errBuf); code != 0 {
		t.Fatalf("sync failed: %s", errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--config", cfgPath, "--target", "claude", "--strict"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected ${ENV_VAR} placeholders not to trigger SECRET_LEAK, got %d: %s", code, out.String())
	}
}
