package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kut1nashi/agentsync/internal/backup"
	"github.com/Kut1nashi/agentsync/internal/config"
	"github.com/Kut1nashi/agentsync/internal/diff"
	"github.com/Kut1nashi/agentsync/internal/doctor"
	"github.com/Kut1nashi/agentsync/internal/syncer"
)

const Version = "0.1.0"

// Run executes the agentsync CLI and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHelp(stdout)
		return 0
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "init":
		return cmdInit(rest, stdout, stderr)
	case "sync":
		return cmdSync(rest, stdout, stderr)
	case "diff":
		return cmdDiff(rest, stdout, stderr)
	case "doctor":
		return cmdDoctor(rest, stdout, stderr)
	case "rollback":
		return cmdRollback(rest, stdout, stderr)
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "agentsync %s\n", Version)
		return 0
	case "help", "-h", "--help":
		printHelp(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "error: unknown command %q\n\n", cmd)
		printHelp(stderr)
		return 2
	}
}

func printHelp(w io.Writer) {
	fmt.Fprintln(w, `agentsync - Single-source sync, drift doctor & rollback for AI coding agents

Usage:
  agentsync <command> [options]

Commands:
  init       Scaffold agentsync.toml and .agents/ single-source directory
  sync       Sync instructions, skills, and MCP configs to target agents
  diff       Preview pending semantic changes without modifying files
  doctor     Check drift, broken links, missing targets, MCP conflicts & secret leaks
  rollback   Restore target files from a pre-sync backup snapshot
  version    Show version information
  help       Show this help message`)
}

func cmdInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "target workspace directory")
	force := fs.Bool("force", false, "overwrite existing starter files")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	files := []struct {
		rel     string
		content string
	}{
		{config.DefaultConfigFile, config.DefaultConfigTOML},
		{filepath.Join(config.DefaultSourceDir, "instructions.md"), config.DefaultInstructionsMD},
		{filepath.Join(config.DefaultSourceDir, "skills", "example-skill", "SKILL.md"), config.DefaultSkillMD},
		{filepath.Join(config.DefaultSourceDir, "mcp.json"), config.DefaultMCPJSON},
	}

	for _, f := range files {
		full := filepath.Join(absDir, f.rel)
		if !*force {
			if _, err := os.Stat(full); err == nil {
				fmt.Fprintf(stdout, "skip   %s (already exists; use --force to overwrite)\n", f.rel)
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			fmt.Fprintf(stderr, "error creating dir for %s: %v\n", full, err)
			return 1
		}
		if err := os.WriteFile(full, []byte(f.content), 0o644); err != nil {
			fmt.Fprintf(stderr, "error writing %s: %v\n", full, err)
			return 1
		}
		fmt.Fprintf(stdout, "create %s\n", f.rel)
	}
	fmt.Fprintf(stdout, "\nInitialized agentsync in %s\n", absDir)
	return 0
}

func cmdSync(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultConfigFile, "path to agentsync.toml")
	dryRun := fs.Bool("dry-run", false, "preview actions without writing files")
	target := fs.String("target", "", "sync only the named target")
	asJSON := fs.Bool("json", false, "output JSON report")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	report, err := syncer.Sync(cfg, syncer.Options{
		DryRun:       *dryRun,
		TargetFilter: *target,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *asJSON {
		return writeJSON(stdout, stderr, report)
	}

	if report.DryRun {
		fmt.Fprintln(stdout, "[dry-run] No files were modified.")
	}
	for _, t := range report.Targets {
		fmt.Fprintf(stdout, "Target: %s (%s)\n", t.Name, t.Adapter)
		for _, item := range t.Items {
			line := fmt.Sprintf("  - %-12s %-9s [%-8s] %s", item.Kind, item.Status, item.Mode, item.Dest)
			if item.Note != "" {
				line += " (" + item.Note + ")"
			}
			fmt.Fprintln(stdout, line)
			if len(item.Changes) > 0 {
				var parts []string
				for _, ch := range item.Changes {
					parts = append(parts, fmt.Sprintf("%s:%s", ch.Name, ch.Action))
				}
				fmt.Fprintf(stdout, "      mcp: %s\n", strings.Join(parts, ", "))
			}
		}
	}
	if report.SnapshotID != "" {
		fmt.Fprintf(stdout, "Backup snapshot: %s\n", report.SnapshotID)
	}
	return 0
}

func cmdDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultConfigFile, "path to agentsync.toml")
	target := fs.String("target", "", "diff only the named target")
	asJSON := fs.Bool("json", false, "output JSON report")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	report, err := diff.Inspect(cfg, *target)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *asJSON {
		return writeJSON(stdout, stderr, report)
	}

	for _, t := range report.Targets {
		fmt.Fprintf(stdout, "Target: %s (%s)\n", t.Name, t.Adapter)
		for _, item := range t.Items {
			line := fmt.Sprintf("  - %-12s %-9s [%-8s] %s", item.Kind, item.Action, item.Strategy, item.Dest)
			if item.Note != "" {
				line += " (" + item.Note + ")"
			}
			fmt.Fprintln(stdout, line)
			if len(item.MCPChanges) > 0 {
				var parts []string
				for _, ch := range item.MCPChanges {
					parts = append(parts, fmt.Sprintf("%s:%s", ch.Name, ch.Action))
				}
				fmt.Fprintf(stdout, "      mcp: %s\n", strings.Join(parts, ", "))
			}
		}
	}
	return 0
}

func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultConfigFile, "path to agentsync.toml")
	target := fs.String("target", "", "check only the named target")
	strict := fs.Bool("strict", false, "exit with code 1 when any drift or security finding exists")
	asJSON := fs.Bool("json", false, "output JSON report")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	report, err := doctor.Run(cfg, *target)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *asJSON {
		if code := writeJSON(stdout, stderr, report); code != 0 {
			return code
		}
		if *strict && !report.Healthy {
			return 1
		}
		return 0
	}

	if report.Healthy {
		fmt.Fprintln(stdout, "Doctor: OK (no drift, broken links, MCP conflicts, or secret leaks found)")
		return 0
	}

	fmt.Fprintf(stdout, "Doctor: %d finding(s)\n", len(report.Findings))
	for _, f := range report.Findings {
		fmt.Fprintf(stdout, "  [%s] %-12s target=%s path=%s :: %s\n",
			strings.ToUpper(f.Severity), f.Code, f.Target, f.Path, f.Message)
	}
	if *strict {
		return 1
	}
	return 0
}

func cmdRollback(args []string, stdout, stderr io.Writer) int {
	// Allow positional snapshot-id either before or after flags.
	var reordered []string
	var positionals []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--config" || a == "-config" {
			reordered = append(reordered, a)
			if i+1 < len(args) {
				i++
				reordered = append(reordered, args[i])
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			reordered = append(reordered, a)
		} else {
			positionals = append(positionals, a)
		}
	}

	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", config.DefaultConfigFile, "path to agentsync.toml")
	dryRun := fs.Bool("dry-run", false, "preview rollback actions without modifying files")
	listOnly := fs.Bool("list", false, "list available backup snapshots")
	asJSON := fs.Bool("json", false, "output JSON report")
	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *listOnly {
		manifests, err := backup.List(cfg.BackupDirAbs())
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, manifests)
		}
		if len(manifests) == 0 {
			fmt.Fprintln(stdout, "No backup snapshots found.")
			return 0
		}
		for _, m := range manifests {
			fmt.Fprintf(stdout, "%s  (%s, %d entries)\n", m.ID, m.CreatedAt, len(m.Entries))
		}
		return 0
	}

	snapshotID := ""
	if len(positionals) > 0 {
		snapshotID = positionals[0]
	}

	res, err := backup.Restore(cfg.BackupDirAbs(), snapshotID, *dryRun)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *asJSON {
		return writeJSON(stdout, stderr, res)
	}

	if res.DryRun {
		fmt.Fprintf(stdout, "[dry-run] Would restore snapshot %s:\n", res.SnapshotID)
	} else {
		fmt.Fprintf(stdout, "Restored snapshot %s:\n", res.SnapshotID)
	}
	for _, a := range res.Actions {
		fmt.Fprintf(stdout, "  - %-15s %s\n", a.Action, a.Dest)
	}
	return 0
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "error encoding JSON: %v\n", err)
		return 1
	}
	return 0
}
