package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kut1nashi/agentsync/internal/backup"
	"github.com/Kut1nashi/agentsync/internal/config"
	"github.com/Kut1nashi/agentsync/internal/fsutil"
	"github.com/Kut1nashi/agentsync/internal/mcp"
	"github.com/Kut1nashi/agentsync/internal/state"
)

// Options configures a sync run.
type Options struct {
	DryRun       bool
	TargetFilter string
}

// ItemResult records the outcome of synchronizing one resource (instructions / skills / mcp).
type ItemResult struct {
	Kind     string             `json:"kind"` // "instructions", "skills", "mcp"
	Dest     string             `json:"dest"`
	Mode     string             `json:"mode"`   // "symlink", "junction", "copy", "merge"
	Status   string             `json:"status"` // "synced", "unchanged", "skipped", "planned"
	Note     string             `json:"note,omitempty"`
	Changes  []mcp.ServerChange `json:"mcp_changes,omitempty"`
}

// TargetResult aggregates results for a single target agent.
type TargetResult struct {
	Name    string       `json:"name"`
	Adapter string       `json:"adapter"`
	Items   []ItemResult `json:"items"`
}

// Report summarizes an entire sync execution.
type Report struct {
	DryRun     bool           `json:"dry_run"`
	SnapshotID string         `json:"snapshot_id,omitempty"`
	Targets    []TargetResult `json:"targets"`
}

// RenderInstructions builds the expected content for a copied instruction file.
func RenderInstructions(srcData []byte, addHeader bool) []byte {
	if !addHeader {
		return srcData
	}
	text := string(srcData)
	if strings.HasPrefix(text, config.ManagedHeader) {
		return srcData
	}
	return []byte(config.ManagedHeader + "\n" + text)
}

// Sync runs the adaptive synchronization engine according to cfg.
func Sync(cfg *config.Config, opts Options) (*Report, error) {
	targets, err := cfg.ActiveTargets(opts.TargetFilter)
	if err != nil {
		return nil, err
	}

	st, err := state.Load(cfg.StateFileAbs())
	if err != nil {
		return nil, fmt.Errorf("load state: %w", err)
	}

	var snap *backup.Snapshot
	if !opts.DryRun {
		snap = backup.NewSnapshot(cfg.BackupDirAbs())
	}

	report := &Report{DryRun: opts.DryRun}

	srcInstr := cfg.SourceInstructionsPath()
	srcInstrExists := fsutil.Exists(srcInstr)

	srcSkills := cfg.SourceSkillsDir()
	srcSkillsExists := fsutil.Exists(srcSkills)

	srcMCP := cfg.SourceMCPPath()
	srcMCPServers, err := mcp.LoadSourceServers(srcMCP)
	if err != nil {
		return nil, err
	}

	// Track destinations already written in this run so shared destinations
	// (e.g. codex and antigravity both targeting AGENTS.md) aren't double-backed up or conflicted.
	for _, t := range targets {
		tr := TargetResult{
			Name:    t.Name,
			Adapter: t.Adapter,
		}
		ts := st.Targets[t.Name]
		strategy := cfg.EffectiveStrategy(t)

		// 1. Instructions file
		if t.InstructionsDest != "" {
			dest := cfg.ResolvePath(t.InstructionsDest)
			if !srcInstrExists {
				tr.Items = append(tr.Items, ItemResult{
					Kind:   "instructions",
					Dest:   dest,
					Status: "skipped",
					Note:   "source instructions.md not found",
				})
			} else {
				item, rs, err := syncInstructions(srcInstr, dest, strategy, cfg.NormalizeLF, cfg.AddManagedHeader, opts.DryRun, snap)
				if err != nil {
					return nil, fmt.Errorf("target %s instructions: %w", t.Name, err)
				}
				tr.Items = append(tr.Items, item)
				if rs != nil {
					ts.Instructions = rs
				}
			}
		}

		// 2. Skills directory
		if t.SkillsDest != "" {
			dest := cfg.ResolvePath(t.SkillsDest)
			if !srcSkillsExists {
				tr.Items = append(tr.Items, ItemResult{
					Kind:   "skills",
					Dest:   dest,
					Status: "skipped",
					Note:   "source skills/ directory not found",
				})
			} else {
				item, rs, err := syncSkills(srcSkills, dest, strategy, cfg.NormalizeLF, opts.DryRun, snap)
				if err != nil {
					return nil, fmt.Errorf("target %s skills: %w", t.Name, err)
				}
				tr.Items = append(tr.Items, item)
				if rs != nil {
					ts.Skills = rs
				}
			}
		}

		// 3. MCP JSON merge (non-destructive)
		if t.MCPConfigDest != "" {
			dest := cfg.ResolvePath(t.MCPConfigDest)
			if srcMCPServers == nil {
				tr.Items = append(tr.Items, ItemResult{
					Kind:   "mcp",
					Dest:   dest,
					Mode:   "merge",
					Status: "skipped",
					Note:   "source mcp.json not found",
				})
			} else {
				item, rs, managed, err := syncMCP(srcMCPServers, dest, t.MCPJSONKey, cfg.NormalizeLF, opts.DryRun, snap)
				if err != nil {
					return nil, fmt.Errorf("target %s mcp: %w", t.Name, err)
				}
				tr.Items = append(tr.Items, item)
				if rs != nil {
					ts.MCP = rs
					ts.ManagedMCPServers = managed
				}
			}
		}

		if !opts.DryRun {
			st.Targets[t.Name] = ts
		}
		report.Targets = append(report.Targets, tr)
	}

	if !opts.DryRun {
		committed, err := snap.Commit()
		if err != nil {
			return nil, fmt.Errorf("commit backup snapshot: %w", err)
		}
		if committed {
			report.SnapshotID = snap.ID
		}
		if err := st.Save(cfg.StateFileAbs()); err != nil {
			return nil, fmt.Errorf("save state: %w", err)
		}
	}

	return report, nil
}

func syncInstructions(src, dest, strategy string, normalizeLF, addHeader, dryRun bool, snap *backup.Snapshot) (ItemResult, *state.ResourceState, error) {
	srcData, err := os.ReadFile(src)
	if err != nil {
		return ItemResult{}, nil, err
	}

	// If symlink requested explicitly, or auto mode tries symlink first.
	// Note: for instructions files we only use symlink when strategy == "symlink";
	// in "auto" mode we default to controlled copy with SHA-256 verification and
	// optional managed header (better cross-agent and Windows compatibility).
	if strategy == "symlink" {
		if isLink, kind := fsutil.IsLink(dest); isLink && kind == "symlink" {
			if target, err := fsutil.ReadLinkTarget(dest); err == nil && fsutil.SamePath(target, src) {
				hash := fsutil.HashBytes(srcData, normalizeLF)
				return ItemResult{Kind: "instructions", Dest: dest, Mode: "symlink", Status: "unchanged"},
					&state.ResourceState{Dest: dest, Mode: "symlink", SHA256: hash}, nil
			}
		}
		if dryRun {
			return ItemResult{Kind: "instructions", Dest: dest, Mode: "symlink", Status: "planned"}, nil, nil
		}
		if err := snap.Record(dest); err != nil {
			return ItemResult{}, nil, err
		}
		if err := fsutil.SafeRemove(dest); err != nil {
			return ItemResult{}, nil, err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return ItemResult{}, nil, err
		}
		if err := os.Symlink(src, dest); err != nil {
			return ItemResult{}, nil, fmt.Errorf("create symlink %q -> %q: %w", dest, src, err)
		}
		hash := fsutil.HashBytes(srcData, normalizeLF)
		return ItemResult{Kind: "instructions", Dest: dest, Mode: "symlink", Status: "synced"},
			&state.ResourceState{Dest: dest, Mode: "symlink", SHA256: hash}, nil
	}

	rendered := RenderInstructions(srcData, addHeader)
	wantHash := fsutil.HashBytes(rendered, normalizeLF)

	if fsutil.Lexists(dest) {
		if isLink, _ := fsutil.IsLink(dest); !isLink {
			if curHash, err := fsutil.HashFile(dest, normalizeLF); err == nil && curHash == wantHash {
				return ItemResult{Kind: "instructions", Dest: dest, Mode: "copy", Status: "unchanged"},
					&state.ResourceState{Dest: dest, Mode: "copy", SHA256: wantHash}, nil
			}
		}
	}

	if dryRun {
		return ItemResult{Kind: "instructions", Dest: dest, Mode: "copy", Status: "planned"}, nil, nil
	}
	if err := snap.Record(dest); err != nil {
		return ItemResult{}, nil, err
	}
	if err := fsutil.SafeRemove(dest); err != nil {
		return ItemResult{}, nil, err
	}
	if err := fsutil.WriteFile(dest, rendered, 0o644); err != nil {
		return ItemResult{}, nil, err
	}
	return ItemResult{Kind: "instructions", Dest: dest, Mode: "copy", Status: "synced"},
		&state.ResourceState{Dest: dest, Mode: "copy", SHA256: wantHash}, nil
}

func syncSkills(srcDir, destDir, strategy string, normalizeLF, dryRun bool, snap *backup.Snapshot) (ItemResult, *state.ResourceState, error) {
	absSrc, err := filepath.Abs(srcDir)
	if err != nil {
		return ItemResult{}, nil, err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return ItemResult{}, nil, err
	}

	wantHash, err := fsutil.HashDir(absSrc, normalizeLF)
	if err != nil {
		return ItemResult{}, nil, err
	}

	// Check if already synced as a healthy link pointing to srcDir.
	if isLink, kind := fsutil.IsLink(absDest); isLink {
		if target, err := fsutil.ReadLinkTarget(absDest); err == nil && fsutil.SamePath(target, absSrc) && fsutil.Exists(absDest) {
			if strategy == "auto" || strategy == kind {
				return ItemResult{Kind: "skills", Dest: absDest, Mode: kind, Status: "unchanged"},
					&state.ResourceState{Dest: absDest, Mode: kind, SHA256: wantHash}, nil
			}
		}
	}

	// Check if already synced as a copy with matching digest.
	if (strategy == "copy") && fsutil.Exists(absDest) {
		if isLink, _ := fsutil.IsLink(absDest); !isLink {
			if curHash, err := fsutil.HashDir(absDest, normalizeLF); err == nil && curHash == wantHash {
				return ItemResult{Kind: "skills", Dest: absDest, Mode: "copy", Status: "unchanged"},
					&state.ResourceState{Dest: absDest, Mode: "copy", SHA256: wantHash}, nil
			}
		}
	}

	if dryRun {
		return ItemResult{Kind: "skills", Dest: absDest, Mode: strategy, Status: "planned"}, nil, nil
	}

	if err := snap.Record(absDest); err != nil {
		return ItemResult{}, nil, err
	}
	if err := fsutil.SafeRemove(absDest); err != nil {
		return ItemResult{}, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return ItemResult{}, nil, err
	}

	switch strategy {
	case "symlink":
		if err := os.Symlink(absSrc, absDest); err != nil {
			return ItemResult{}, nil, fmt.Errorf("create symlink %q -> %q: %w", absDest, absSrc, err)
		}
		return ItemResult{Kind: "skills", Dest: absDest, Mode: "symlink", Status: "synced"},
			&state.ResourceState{Dest: absDest, Mode: "symlink", SHA256: wantHash}, nil

	case "junction":
		if err := fsutil.CreateJunction(absSrc, absDest); err != nil {
			return ItemResult{}, nil, err
		}
		return ItemResult{Kind: "skills", Dest: absDest, Mode: "junction", Status: "synced"},
			&state.ResourceState{Dest: absDest, Mode: "junction", SHA256: wantHash}, nil

	case "copy":
		if err := fsutil.CopyDir(absSrc, absDest); err != nil {
			return ItemResult{}, nil, err
		}
		return ItemResult{Kind: "skills", Dest: absDest, Mode: "copy", Status: "synced"},
			&state.ResourceState{Dest: absDest, Mode: "copy", SHA256: wantHash}, nil

	case "auto":
		var notes []string
		// Tier 1: symlink
		if err := os.Symlink(absSrc, absDest); err == nil {
			return ItemResult{Kind: "skills", Dest: absDest, Mode: "symlink", Status: "synced"},
				&state.ResourceState{Dest: absDest, Mode: "symlink", SHA256: wantHash}, nil
		} else {
			notes = append(notes, fmt.Sprintf("symlink failed: %v", err))
		}
		// Tier 2: Windows NTFS junction
		if err := fsutil.CreateJunction(absSrc, absDest); err == nil {
			return ItemResult{
				Kind:   "skills",
				Dest:   absDest,
				Mode:   "junction",
				Status: "synced",
				Note:   "auto fallback to NTFS junction",
			}, &state.ResourceState{Dest: absDest, Mode: "junction", SHA256: wantHash}, nil
		} else {
			notes = append(notes, fmt.Sprintf("junction failed: %v", err))
		}
		// Tier 3: SHA-256 copy
		if err := fsutil.CopyDir(absSrc, absDest); err != nil {
			return ItemResult{}, nil, fmt.Errorf("auto fallback copy failed (%s): %w", strings.Join(notes, "; "), err)
		}
		return ItemResult{
			Kind:   "skills",
			Dest:   absDest,
			Mode:   "copy",
			Status: "synced",
			Note:   "auto fallback to SHA-256 copy",
		}, &state.ResourceState{Dest: absDest, Mode: "copy", SHA256: wantHash}, nil

	default:
		return ItemResult{}, nil, fmt.Errorf("unknown link strategy %q", strategy)
	}
}

func syncMCP(sourceServers map[string]any, dest, jsonKey string, normalizeLF, dryRun bool, snap *backup.Snapshot) (ItemResult, *state.ResourceState, []string, error) {
	targetRoot, existed, err := mcp.ReadTargetJSON(dest)
	if err != nil {
		return ItemResult{}, nil, nil, err
	}

	encoded, managed, changes, dirty, err := mcp.Merge(sourceServers, targetRoot, jsonKey)
	if err != nil {
		return ItemResult{}, nil, nil, err
	}

	if existed && !dirty {
		hash, _ := fsutil.HashFile(dest, normalizeLF)
		return ItemResult{
			Kind:    "mcp",
			Dest:    dest,
			Mode:    "merge",
			Status:  "unchanged",
			Changes: changes,
		}, &state.ResourceState{Dest: dest, Mode: "merge", SHA256: hash}, managed, nil
	}

	if dryRun {
		return ItemResult{
			Kind:    "mcp",
			Dest:    dest,
			Mode:    "merge",
			Status:  "planned",
			Changes: changes,
		}, nil, managed, nil
	}

	if err := snap.Record(dest); err != nil {
		return ItemResult{}, nil, nil, err
	}
	if err := fsutil.WriteFile(dest, encoded, 0o644); err != nil {
		return ItemResult{}, nil, nil, err
	}
	hash := fsutil.HashBytes(encoded, normalizeLF)
	return ItemResult{
		Kind:    "mcp",
		Dest:    dest,
		Mode:    "merge",
		Status:  "synced",
		Changes: changes,
	}, &state.ResourceState{Dest: dest, Mode: "merge", SHA256: hash}, managed, nil
}
