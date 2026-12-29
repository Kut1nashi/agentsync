# agentsync

[English](./README.md) | [简体中文](./README_CN.md)

**Single-source sync, drift diagnostics, secret leak auditing, and snapshot rollback for AI coding agents.**

Zero third-party dependencies. Zero CGO. Single static binary for Windows, Linux, and macOS.

---

## Why `agentsync`?

When working with multiple AI coding agents in the same repository (Claude Code, Codex, Cursor, Gemini CLI, Antigravity, GitHub Copilot), instructions (`CLAUDE.md` / `AGENTS.md` / `GEMINI.md`), reusable `skills/` directories, and MCP JSON configs quickly drift out of sync. On Windows, non-admin environments also fail on `os.Symlink` without `SeCreateSymbolicLinkPrivilege`.

`agentsync` solves both pain points with a declarative `agentsync.toml` manifest and a single source of truth under `.agents/`:

- **Adaptive 3-Tier Sync**: For skill directories in `auto` mode, tries `symlink` → **Windows NTFS Directory Junction (`mklink /J`)** → **SHA-256 content-hashed copy**, recording the exact strategy and digest in `.agentsync-state.json`.
- **Non-Destructive MCP JSON Merge**: Merges only managed entries under the target's `mcp_json_key` (e.g. `mcpServers` or `servers`), leaving all other top-level settings and local private MCP servers untouched.
- **LF/CRLF Drift Normalization**: Hashes normalize `\r\n` to `\n` when `normalize_lf = true`, eliminating false cross-platform drift.
- **Drift, Broken-Link & Secret Doctor**: Detects `DRIFT`, `BROKEN_LINK`, `MISSING`, `MCP_CONFLICT`, and hardcoded secrets (`sk-`, `ghp_`, `AKIA`, `AIza`, `Bearer `) while redacting matched values so plaintext is never printed.
- **Automatic Pre-Sync Snapshots & Rollback**: Backs up every modified target into `.agentsync-backup/<timestamp>/` (with `manifest.json`) before writing, enabling full rollback including removing newly created files.

---

## Architecture

```text
  .agents/ (Single Source of Truth)
  ├── instructions.md      ──► copy (+ optional managed header) / symlink
  ├── skills/              ──► symlink → NTFS junction → SHA-256 copy
  └── mcp.json             ──► non-destructive JSON merge (preserves unmanaged keys)
             │
             ▼
       agentsync sync   ──► snapshot to .agentsync-backup/<id>/
             │          ──► update .agentsync-state.json
             │
             ├──► CLAUDE.md, .claude/skills, .mcp.json                 (Claude Code)
             ├──► AGENTS.md, .codex/skills, .codex/mcp.json            (Codex)
             ├──► .cursorrules, .cursor/skills, .cursor/mcp.json       (Cursor)
             ├──► GEMINI.md, .gemini/skills, .gemini/settings.json     (Gemini CLI)
             ├──► AGENTS.md, .antigravity/skills, .antigravity/mcp_config.json (Antigravity)
             └──► .github/copilot-instructions.md, .vscode/mcp.json    (Copilot)
```

---

## Supported Agent Adapters

| Adapter | Instructions Dest | Skills Dest | MCP Config Dest | MCP JSON Key |
| --- | --- | --- | --- | --- |
| `claude` | `CLAUDE.md` | `.claude/skills` | `.mcp.json` | `mcpServers` |
| `codex` | `AGENTS.md` | `.codex/skills` | `.codex/mcp.json` | `mcpServers` |
| `cursor` | `.cursorrules` | `.cursor/skills` | `.cursor/mcp.json` | `mcpServers` |
| `gemini` | `GEMINI.md` | `.gemini/skills` | `.gemini/settings.json` | `mcpServers` |
| `antigravity` | `AGENTS.md` | `.antigravity/skills` | `.antigravity/mcp_config.json` | `mcpServers` |
| `copilot` | `.github/copilot-instructions.md` | — | `.vscode/mcp.json` | `servers` |
| `custom` | user-defined | user-defined | user-defined | `mcpServers` (default) |

---

## Quick Start

### Download Prebuilt Binary

Download zero-dependency binaries for Windows (`amd64`/`arm64`), Linux (`amd64`), and macOS (`arm64`) from [GitHub Releases](https://github.com/Kut1nashi/agentsync/releases).

### Install via `go install` (Go 1.22+)

```bash
go install github.com/Kut1nashi/agentsync/cmd/agentsync@latest
```

### Usage

```bash
# 1. Scaffold agentsync.toml and .agents/
agentsync init

# 2. Preview changes without writing
agentsync diff
agentsync sync --dry-run

# 3. Synchronize enabled targets
agentsync sync

# 4. Run health & secret-leak audit (returns exit code 1 in CI with --strict)
agentsync doctor --strict

# 5. List and restore pre-sync backup snapshots
agentsync rollback --list
agentsync rollback <snapshot-id>
```

---

## CLI Reference

- `agentsync init [--dir <path>] [--force]`
- `agentsync sync [--config agentsync.toml] [--dry-run] [--target <name>] [--json]`
- `agentsync diff [--config agentsync.toml] [--target <name>] [--json]`
- `agentsync doctor [--config agentsync.toml] [--target <name>] [--strict] [--json]`
- `agentsync rollback [snapshot-id] [--config agentsync.toml] [--dry-run] [--list] [--json]`
- `agentsync version` / `agentsync help`

---

## Security & Secret Hygiene

- Never commit hardcoded API keys or tokens into `.agents/mcp.json` or `.agents/instructions.md`.
- Always reference secrets via environment variable placeholders such as `${OPENAI_API_KEY}` or `${GITHUB_TOKEN}`.
- `agentsync doctor` ignores pure `${ENV_VAR}` references and masks every detected secret (e.g. `sk-T****GH`) before emitting text or JSON output.

---

## Build from Source

Requires Go 1.22+ (no external dependencies, `CGO_ENABLED=0`):

```bash
go test -v -count=1 ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o agentsync ./cmd/agentsync
```

---

## License

[MIT License](./LICENSE) — Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi)
