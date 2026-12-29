# agentsync

[English](./README.md) | [简体中文](./README_CN.md)

**面向多AI Coding Agent的指令文件、Skill目录与MCP配置单源同步、漂移诊断、密钥体检与快照回滚工具。**

零第三方依赖、零CGO，纯Go标准库实现，支持Windows、Linux、macOS单文件静态分发。

---

## 为什么需要`agentsync`？

在同一仓库里混用多个AI Coding Agent（Claude Code、Codex、Cursor、Gemini CLI、Antigravity、GitHub Copilot）时，指令文件（`CLAUDE.md`/`AGENTS.md`/`GEMINI.md`）、`skills/`目录与MCP JSON配置极易出现漂移。此外，Windows非管理员环境缺少`SeCreateSymbolicLinkPrivilege`权限，直接创建符号链接会失败。

`agentsync`通过声明式配置`agentsync.toml`与`.agents/`单源目录解决上述两类痛点：

- **三层自适应同步**：`auto`模式下对Skill目录依次尝试`symlink` → **Windows NTFS目录联接（`mklink /J`）** → **SHA-256内容哈希同步复制**，并在`.agentsync-state.json`中如实记录实际策略与摘要。
- **MCP JSON非破坏性合并**：仅更新目标文件指定`mcp_json_key`（如`mcpServers`或`servers`）下的受管条目，完整保留其他顶层字段与本地非受管MCP Server。
- **跨平台LF/CRLF归一化**：开启`normalize_lf = true`后，比对哈希时统一将`\r\n`归一化为`\n`，避免Windows/Linux换行差异引发误报。
- **漂移、断链与安全密钥体检**：一次扫描检出`DRIFT`、`BROKEN_LINK`、`MISSING`、`MCP_CONFLICT`与明文硬编码密钥（`sk-`、`ghp_`、`AKIA`、`AIza`、`Bearer `），报告自动打码，绝不回显明文。
- **强制快照备份与无损回滚**：每次非`--dry-run`写入前自动生成`.agentsync-backup/<timestamp>/`快照（含`manifest.json`），支持随时预览或还原修改，并清理同步时新建的文件。

---

## 单源同步架构

```text
  .agents/（单源目录）
  ├── instructions.md      ──► 受控复制（可选标头）/ symlink
  ├── skills/              ──► symlink → NTFS Junction → SHA-256复制
  └── mcp.json             ──► 非破坏性JSON合并（保留非受管键与本地Server）
             │
             ▼
       agentsync sync   ──► 备份至 .agentsync-backup/<id>/
             │          ──► 更新 .agentsync-state.json
             │
             ├──► CLAUDE.md, .claude/skills, .mcp.json                        (Claude Code)
             ├──► AGENTS.md, .codex/skills, .codex/mcp.json                   (Codex)
             ├──► .cursorrules, .cursor/skills, .cursor/mcp.json              (Cursor)
             ├──► GEMINI.md, .gemini/skills, .gemini/settings.json            (Gemini CLI)
             ├──► AGENTS.md, .antigravity/skills, .antigravity/mcp_config.json (Antigravity)
             └──► .github/copilot-instructions.md, .vscode/mcp.json           (Copilot)
```

---

## 内置Agent适配器清单

| 适配器 | 指令目标路径 | Skill目录目标 | MCP配置目标 | MCP JSON键 |
| --- | --- | --- | --- | --- |
| `claude` | `CLAUDE.md` | `.claude/skills` | `.mcp.json` | `mcpServers` |
| `codex` | `AGENTS.md` | `.codex/skills` | `.codex/mcp.json` | `mcpServers` |
| `cursor` | `.cursorrules` | `.cursor/skills` | `.cursor/mcp.json` | `mcpServers` |
| `gemini` | `GEMINI.md` | `.gemini/skills` | `.gemini/settings.json` | `mcpServers` |
| `antigravity` | `AGENTS.md` | `.antigravity/skills` | `.antigravity/mcp_config.json` | `mcpServers` |
| `copilot` | `.github/copilot-instructions.md` | — | `.vscode/mcp.json` | `servers` |
| `custom` | 自定义 | 自定义 | 自定义 | 默认`mcpServers` |

---

## 快速上手

### 下载预编译单文件

前往[GitHub Releases](https://github.com/Kut1nashi/agentsync/releases)下载Windows（`amd64`/`arm64`）、Linux（`amd64`）或macOS（`arm64`）零依赖单文件二进制。

### 通过`go install`安装（Go 1.22+）

```bash
go install github.com/Kut1nashi/agentsync/cmd/agentsync@latest
```

### 基本用法

```bash
# 1. 生成agentsync.toml与.agents/单源骨架
agentsync init

# 2. 差异预览与零写入演练
agentsync diff
agentsync sync --dry-run

# 3. 执行同步
agentsync sync

# 4. 漂移与密钥体检（CI中加--strict可在异常时返回退出码1）
agentsync doctor --strict

# 5. 查看与回滚备份快照
agentsync rollback --list
agentsync rollback <snapshot-id>
```

---

## CLI子命令

- `agentsync init [--dir <path>] [--force]`
- `agentsync sync [--config agentsync.toml] [--dry-run] [--target <name>] [--json]`
- `agentsync diff [--config agentsync.toml] [--target <name>] [--json]`
- `agentsync doctor [--config agentsync.toml] [--target <name>] [--strict] [--json]`
- `agentsync rollback [snapshot-id] [--config agentsync.toml] [--dry-run] [--list] [--json]`
- `agentsync version` / `agentsync help`

---

## 安全规范

- 请勿在`.agents/mcp.json`或`.agents/instructions.md`中写入明文API Key或Token。
- 统一改用`${OPENAI_API_KEY}`、`${GITHUB_TOKEN}`等环境变量占位符。
- `agentsync doctor`会忽略纯`${ENV_VAR}`引用，并在输出文本或JSON报告前自动对疑似明文密钥脱敏（例如`sk-T****GH`）。

---

## 从源码构建

需要Go 1.22+（零外部依赖，`CGO_ENABLED=0`）：

```bash
go test -v -count=1 ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o agentsync ./cmd/agentsync
```

---

## 开源协议

[MIT License](./LICENSE) — Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi)
