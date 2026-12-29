package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Kut1nashi/agentsync/internal/config"
	"github.com/Kut1nashi/agentsync/internal/fsutil"
	"github.com/Kut1nashi/agentsync/internal/mcp"
	"github.com/Kut1nashi/agentsync/internal/syncer"
)

// Finding describes a single diagnostic issue reported by `agentsync doctor`.
type Finding struct {
	Code     string `json:"code"`     // DRIFT, BROKEN_LINK, MISSING, MCP_CONFLICT, SECRET_LEAK
	Severity string `json:"severity"` // error, warning
	Target   string `json:"target"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

// Report aggregates all doctor findings.
type Report struct {
	Healthy  bool      `json:"healthy"`
	Findings []Finding `json:"findings"`
}

type secretPattern struct {
	Label string
	Re    *regexp.Regexp
}

var secretPatterns = []secretPattern{
	{Label: "API key (sk-)", Re: regexp.MustCompile(`sk-[A-Za-z0-9_-]{12,}`)},
	{Label: "GitHub token (ghp_)", Re: regexp.MustCompile(`ghp_[A-Za-z0-9]{16,}`)},
	{Label: "AWS access key (AKIA)", Re: regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{Label: "Google API key (AIza)", Re: regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`)},
	{Label: "Bearer token", Re: regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._-]{16,}`)},
}

// MaskSecret redacts a detected secret so plaintext is never leaked in reports or logs.
func MaskSecret(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= 8 {
		return "****"
	}
	return trimmed[:4] + "****" + trimmed[len(trimmed)-2:]
}

// Run performs drift, broken-link, missing-target, MCP conflict, and secret-leak checks.
func Run(cfg *config.Config, targetFilter string) (*Report, error) {
	report := &Report{
		Healthy:  true,
		Findings: []Finding{},
	}

	targets, err := cfg.ActiveTargets(targetFilter)
	if err != nil {
		return nil, err
	}

	srcInstr := cfg.SourceInstructionsPath()
	srcInstrExists := fsutil.Exists(srcInstr)
	var srcInstrData []byte
	if srcInstrExists {
		srcInstrData, err = os.ReadFile(srcInstr)
		if err != nil {
			return nil, err
		}
		scanSecrets(srcInstr, "source", string(srcInstrData), report)
	}

	srcSkills := cfg.SourceSkillsDir()
	srcSkillsExists := fsutil.Exists(srcSkills)
	var srcSkillsHash string
	if srcSkillsExists {
		srcSkillsHash, err = fsutil.HashDir(srcSkills, cfg.NormalizeLF)
		if err != nil {
			return nil, err
		}
	}

	srcMCP := cfg.SourceMCPPath()
	var srcMCPServers map[string]any
	if fsutil.Exists(srcMCP) {
		rawMCP, err := os.ReadFile(srcMCP)
		if err != nil {
			return nil, err
		}
		scanSecrets(srcMCP, "source", string(rawMCP), report)
		srcMCPServers, err = mcp.LoadSourceServers(srcMCP)
		if err != nil {
			report.Findings = append(report.Findings, Finding{
				Code:     "MCP_CONFLICT",
				Severity: "error",
				Target:   "source",
				Path:     srcMCP,
				Message:  err.Error(),
			})
		} else {
			checkSourceMCPHealth(srcMCP, srcMCPServers, report)
		}
	}

	// Check each target
	for _, t := range targets {
		strategy := cfg.EffectiveStrategy(t)

		// 1. Instructions
		if t.InstructionsDest != "" && srcInstrExists {
			dest := cfg.ResolvePath(t.InstructionsDest)
			checkInstructions(t.Name, srcInstr, srcInstrData, dest, strategy, cfg.NormalizeLF, cfg.AddManagedHeader, report)
		}

		// 2. Skills
		if t.SkillsDest != "" && srcSkillsExists {
			dest := cfg.ResolvePath(t.SkillsDest)
			checkSkills(t.Name, srcSkills, srcSkillsHash, dest, cfg.NormalizeLF, report)
		}

		// 3. MCP
		if t.MCPConfigDest != "" && srcMCPServers != nil {
			dest := cfg.ResolvePath(t.MCPConfigDest)
			checkTargetMCP(t.Name, srcMCPServers, dest, t.MCPJSONKey, report)
		}
	}

	report.Healthy = len(report.Findings) == 0
	return report, nil
}

func checkInstructions(targetName, src string, srcData []byte, dest, strategy string, normalizeLF, addHeader bool, report *Report) {
	if !fsutil.Lexists(dest) {
		report.Findings = append(report.Findings, Finding{
			Code:     "MISSING",
			Severity: "warning",
			Target:   targetName,
			Path:     dest,
			Message:  "instruction file has not been synced yet",
		})
		return
	}

	if isLink, _ := fsutil.IsLink(dest); isLink {
		if !fsutil.Exists(dest) {
			report.Findings = append(report.Findings, Finding{
				Code:     "BROKEN_LINK",
				Severity: "error",
				Target:   targetName,
				Path:     dest,
				Message:  "instruction symlink points to a missing path",
			})
			return
		}
		if t, err := fsutil.ReadLinkTarget(dest); err == nil && !fsutil.SamePath(t, src) {
			report.Findings = append(report.Findings, Finding{
				Code:     "DRIFT",
				Severity: "warning",
				Target:   targetName,
				Path:     dest,
				Message:  "instruction symlink target does not match source",
			})
		}
		return
	}

	rendered := syncer.RenderInstructions(srcData, addHeader)
	wantHash := fsutil.HashBytes(rendered, normalizeLF)
	curHash, err := fsutil.HashFile(dest, normalizeLF)
	if err != nil {
		report.Findings = append(report.Findings, Finding{
			Code:     "DRIFT",
			Severity: "error",
			Target:   targetName,
			Path:     dest,
			Message:  fmt.Sprintf("failed to read instruction file: %v", err),
		})
		return
	}
	if curHash != wantHash {
		report.Findings = append(report.Findings, Finding{
			Code:     "DRIFT",
			Severity: "warning",
			Target:   targetName,
			Path:     dest,
			Message:  fmt.Sprintf("content drift detected (target=%s source=%s)", curHash[:8], wantHash[:8]),
		})
	}
	// Also scan target instructions for accidental secret leaks.
	if data, err := os.ReadFile(dest); err == nil && strategy != "symlink" {
		scanSecrets(dest, targetName, string(data), report)
	}
}

func checkSkills(targetName, srcDir, srcHash, destDir string, normalizeLF bool, report *Report) {
	if !fsutil.Lexists(destDir) {
		report.Findings = append(report.Findings, Finding{
			Code:     "MISSING",
			Severity: "warning",
			Target:   targetName,
			Path:     destDir,
			Message:  "skills directory has not been synced yet",
		})
		return
	}

	if isLink, kind := fsutil.IsLink(destDir); isLink {
		if !fsutil.Exists(destDir) {
			report.Findings = append(report.Findings, Finding{
				Code:     "BROKEN_LINK",
				Severity: "error",
				Target:   targetName,
				Path:     destDir,
				Message:  fmt.Sprintf("skills %s points to a missing path", kind),
			})
			return
		}
		absSrc, _ := filepath.Abs(srcDir)
		if t, err := fsutil.ReadLinkTarget(destDir); err == nil && !fsutil.SamePath(t, absSrc) {
			report.Findings = append(report.Findings, Finding{
				Code:     "DRIFT",
				Severity: "warning",
				Target:   targetName,
				Path:     destDir,
				Message:  fmt.Sprintf("skills %s target does not match source directory", kind),
			})
		}
		return
	}

	curHash, err := fsutil.HashDir(destDir, normalizeLF)
	if err != nil {
		report.Findings = append(report.Findings, Finding{
			Code:     "DRIFT",
			Severity: "error",
			Target:   targetName,
			Path:     destDir,
			Message:  fmt.Sprintf("failed to hash skills directory: %v", err),
		})
		return
	}
	if curHash != srcHash {
		report.Findings = append(report.Findings, Finding{
			Code:     "DRIFT",
			Severity: "warning",
			Target:   targetName,
			Path:     destDir,
			Message:  fmt.Sprintf("skills directory drift detected (target=%s source=%s)", curHash[:8], srcHash[:8]),
		})
	}
}

func checkSourceMCPHealth(srcPath string, servers map[string]any, report *Report) {
	names := make([]string, 0, len(servers))
	for k := range servers {
		names = append(names, k)
	}
	sort.Strings(names)

	for _, name := range names {
		entry, ok := servers[name].(map[string]any)
		if !ok {
			report.Findings = append(report.Findings, Finding{
				Code:     "MCP_CONFLICT",
				Severity: "error",
				Target:   "source",
				Path:     srcPath,
				Message:  fmt.Sprintf("MCP server %q must be a JSON object", name),
			})
			continue
		}
		cmd, hasCmd := entry["command"].(string)
		urlStr, hasURL := entry["url"].(string)
		if (!hasCmd || strings.TrimSpace(cmd) == "") && (!hasURL || strings.TrimSpace(urlStr) == "") {
			report.Findings = append(report.Findings, Finding{
				Code:     "MCP_CONFLICT",
				Severity: "warning",
				Target:   "source",
				Path:     srcPath,
				Message:  fmt.Sprintf("MCP server %q has neither command nor url configured", name),
			})
		}
	}
}

func checkTargetMCP(targetName string, srcServers map[string]any, dest, jsonKey string, report *Report) {
	if !fsutil.Exists(dest) {
		report.Findings = append(report.Findings, Finding{
			Code:     "MISSING",
			Severity: "warning",
			Target:   targetName,
			Path:     dest,
			Message:  "MCP config file has not been synced yet",
		})
		return
	}

	targetRoot, _, err := mcp.ReadTargetJSON(dest)
	if err != nil {
		report.Findings = append(report.Findings, Finding{
			Code:     "MCP_CONFLICT",
			Severity: "error",
			Target:   targetName,
			Path:     dest,
			Message:  err.Error(),
		})
		return
	}

	changes, err := mcp.ComputeChanges(srcServers, targetRoot, jsonKey)
	if err != nil {
		report.Findings = append(report.Findings, Finding{
			Code:     "MCP_CONFLICT",
			Severity: "error",
			Target:   targetName,
			Path:     dest,
			Message:  err.Error(),
		})
		return
	}
	var drifted []string
	for _, ch := range changes {
		if ch.Action != "unchanged" {
			drifted = append(drifted, fmt.Sprintf("%s(%s)", ch.Name, ch.Action))
		}
	}
	if len(drifted) > 0 {
		report.Findings = append(report.Findings, Finding{
			Code:     "DRIFT",
			Severity: "warning",
			Target:   targetName,
			Path:     dest,
			Message:  "managed MCP entries out of sync: " + strings.Join(drifted, ", "),
		})
	}

	// Scan target MCP config for accidental hardcoded secrets.
	if raw, err := os.ReadFile(dest); err == nil {
		scanSecrets(dest, targetName, string(raw), report)
	}

	// Ensure valid JSON structure for managed key if present.
	if rawKey, ok := targetRoot[jsonKey]; ok {
		if _, isObj := rawKey.(map[string]any); !isObj {
			report.Findings = append(report.Findings, Finding{
				Code:     "MCP_CONFLICT",
				Severity: "error",
				Target:   targetName,
				Path:     dest,
				Message:  fmt.Sprintf("key %q must be a JSON object", jsonKey),
			})
		}
	}
}

func scanSecrets(path, target, content string, report *Report) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for idx, line := range lines {
		// Skip lines that only use environment variable placeholders like ${API_KEY}.
		if strings.Contains(line, "${") && !hasLiteralSecretOutsidePlaceholder(line) {
			continue
		}
		for _, sp := range secretPatterns {
			matches := sp.Re.FindAllString(line, -1)
			for _, m := range matches {
				// Avoid flagging placeholder examples like sk-your-key-here if wrapped in ${...}.
				if strings.Contains(m, "${") {
					continue
				}
				report.Findings = append(report.Findings, Finding{
					Code:     "SECRET_LEAK",
					Severity: "error",
					Target:   target,
					Path:     path,
					Message:  fmt.Sprintf("line %d: possible hardcoded %s detected (%s); use ${ENV_VAR} instead", idx+1, sp.Label, MaskSecret(m)),
				})
			}
		}
	}
}

var envPlaceholderRe = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

func hasLiteralSecretOutsidePlaceholder(line string) bool {
	stripped := envPlaceholderRe.ReplaceAllString(line, "")
	for _, sp := range secretPatterns {
		if sp.Re.MatchString(stripped) {
			return true
		}
	}
	return false
}
