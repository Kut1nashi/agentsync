package diff

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Kut1nashi/agentsync/internal/config"
	"github.com/Kut1nashi/agentsync/internal/fsutil"
	"github.com/Kut1nashi/agentsync/internal/mcp"
	"github.com/Kut1nashi/agentsync/internal/syncer"
)

// ItemDiff describes pending changes for one resource.
type ItemDiff struct {
	Kind       string             `json:"kind"`
	Dest       string             `json:"dest"`
	Strategy   string             `json:"strategy"`
	Action     string             `json:"action"` // "create", "update", "unchanged", "skip"
	Note       string             `json:"note,omitempty"`
	MCPChanges []mcp.ServerChange `json:"mcp_changes,omitempty"`
}

// TargetDiff groups diffs for a single coding agent target.
type TargetDiff struct {
	Name    string     `json:"name"`
	Adapter string     `json:"adapter"`
	Items   []ItemDiff `json:"items"`
}

// Report is the full diff preview across all active targets.
type Report struct {
	Targets []TargetDiff `json:"targets"`
}

// Inspect computes a non-destructive semantic diff without touching disk.
func Inspect(cfg *config.Config, targetFilter string) (*Report, error) {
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

	srcMCPServers, err := mcp.LoadSourceServers(cfg.SourceMCPPath())
	if err != nil {
		return nil, err
	}

	report := &Report{}
	for _, t := range targets {
		td := TargetDiff{
			Name:    t.Name,
			Adapter: t.Adapter,
		}
		strategy := cfg.EffectiveStrategy(t)

		if t.InstructionsDest != "" {
			dest := cfg.ResolvePath(t.InstructionsDest)
			td.Items = append(td.Items, diffInstructions(srcInstr, srcInstrData, srcInstrExists, dest, strategy, cfg.NormalizeLF, cfg.AddManagedHeader))
		}
		if t.SkillsDest != "" {
			dest := cfg.ResolvePath(t.SkillsDest)
			td.Items = append(td.Items, diffSkills(srcSkills, srcSkillsHash, srcSkillsExists, dest, strategy, cfg.NormalizeLF))
		}
		if t.MCPConfigDest != "" {
			dest := cfg.ResolvePath(t.MCPConfigDest)
			item, err := diffMCP(srcMCPServers, dest, t.MCPJSONKey)
			if err != nil {
				return nil, fmt.Errorf("target %s mcp diff: %w", t.Name, err)
			}
			td.Items = append(td.Items, item)
		}

		report.Targets = append(report.Targets, td)
	}
	return report, nil
}

func diffInstructions(src string, srcData []byte, srcExists bool, dest, strategy string, normalizeLF, addHeader bool) ItemDiff {
	if !srcExists {
		return ItemDiff{Kind: "instructions", Dest: dest, Strategy: strategy, Action: "skip", Note: "source missing"}
	}
	if !fsutil.Lexists(dest) {
		mode := "copy"
		if strategy == "symlink" {
			mode = "symlink"
		}
		return ItemDiff{Kind: "instructions", Dest: dest, Strategy: mode, Action: "create"}
	}
	if strategy == "symlink" {
		if isLink, kind := fsutil.IsLink(dest); isLink && kind == "symlink" {
			if target, err := fsutil.ReadLinkTarget(dest); err == nil && fsutil.SamePath(target, src) {
				return ItemDiff{Kind: "instructions", Dest: dest, Strategy: "symlink", Action: "unchanged"}
			}
		}
		return ItemDiff{Kind: "instructions", Dest: dest, Strategy: "symlink", Action: "update"}
	}
	rendered := syncer.RenderInstructions(srcData, addHeader)
	wantHash := fsutil.HashBytes(rendered, normalizeLF)
	if isLink, _ := fsutil.IsLink(dest); !isLink {
		if curHash, err := fsutil.HashFile(dest, normalizeLF); err == nil && curHash == wantHash {
			return ItemDiff{Kind: "instructions", Dest: dest, Strategy: "copy", Action: "unchanged"}
		}
	}
	return ItemDiff{Kind: "instructions", Dest: dest, Strategy: "copy", Action: "update"}
}

func diffSkills(srcDir, srcHash string, srcExists bool, destDir, strategy string, normalizeLF bool) ItemDiff {
	if !srcExists {
		return ItemDiff{Kind: "skills", Dest: destDir, Strategy: strategy, Action: "skip", Note: "source missing"}
	}
	absSrc, _ := filepath.Abs(srcDir)
	if !fsutil.Lexists(destDir) {
		return ItemDiff{Kind: "skills", Dest: destDir, Strategy: strategy, Action: "create"}
	}
	if isLink, kind := fsutil.IsLink(destDir); isLink {
		target, err := fsutil.ReadLinkTarget(destDir)
		if err == nil && fsutil.SamePath(target, absSrc) && fsutil.Exists(destDir) {
			return ItemDiff{Kind: "skills", Dest: destDir, Strategy: kind, Action: "unchanged"}
		}
		return ItemDiff{Kind: "skills", Dest: destDir, Strategy: strategy, Action: "update", Note: "link target mismatch or broken"}
	}
	if curHash, err := fsutil.HashDir(destDir, normalizeLF); err == nil && curHash == srcHash && strategy == "copy" {
		return ItemDiff{Kind: "skills", Dest: destDir, Strategy: "copy", Action: "unchanged"}
	}
	return ItemDiff{Kind: "skills", Dest: destDir, Strategy: strategy, Action: "update"}
}

func diffMCP(srcServers map[string]any, dest, jsonKey string) (ItemDiff, error) {
	if srcServers == nil {
		return ItemDiff{Kind: "mcp", Dest: dest, Strategy: "merge", Action: "skip", Note: "source mcp.json missing"}, nil
	}
	targetRoot, existed, err := mcp.ReadTargetJSON(dest)
	if err != nil {
		return ItemDiff{}, err
	}
	changes, err := mcp.ComputeChanges(srcServers, targetRoot, jsonKey)
	if err != nil {
		return ItemDiff{}, err
	}
	action := "unchanged"
	if !existed {
		action = "create"
	} else {
		for _, ch := range changes {
			if ch.Action != "unchanged" {
				action = "update"
				break
			}
		}
	}
	return ItemDiff{
		Kind:       "mcp",
		Dest:       dest,
		Strategy:   "merge",
		Action:     action,
		MCPChanges: changes,
	}, nil
}
