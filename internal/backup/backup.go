package backup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Kut1nashi/agentsync/internal/fsutil"
)

const ManifestFile = "manifest.json"

// Manifest describes a single backup snapshot.
type Manifest struct {
	ID        string  `json:"id"`
	CreatedAt string  `json:"created_at"`
	Entries   []Entry `json:"entries"`
}

// Entry records the pre-sync state of one target file or directory.
type Entry struct {
	Dest       string `json:"dest"`        // absolute destination path
	BackupRel  string `json:"backup_rel"`  // relative path inside snapshot directory
	Existed    bool   `json:"existed"`     // false if destination did not exist before sync
	Kind       string `json:"kind"`        // "file", "dir", "symlink", "junction"
	LinkTarget string `json:"link_target,omitempty"`
}

// Snapshot collects pre-overwrite backups of target files/directories during a sync run.
type Snapshot struct {
	ID       string
	Dir      string
	Manifest Manifest
	seen     map[string]bool
}

// NewSnapshot prepares a new timestamped snapshot inside backupRoot (directory created lazily).
func NewSnapshot(backupRoot string) *Snapshot {
	now := time.Now().UTC()
	id := now.Format("20060102-150405.000")
	return &Snapshot{
		ID:  id,
		Dir: filepath.Join(backupRoot, id),
		Manifest: Manifest{
			ID:        id,
			CreatedAt: now.Format(time.RFC3339),
			Entries:   []Entry{},
		},
		seen: make(map[string]bool),
	}
}

// Record backs up dest before it is modified or created.
// Recording the same destination twice within a single snapshot is a no-op.
func (s *Snapshot) Record(dest string) error {
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if s.seen[absDest] {
		return nil
	}
	s.seen[absDest] = true

	entry := Entry{
		Dest: absDest,
	}

	if !fsutil.Lexists(absDest) {
		entry.Existed = false
		entry.Kind = "missing"
		s.Manifest.Entries = append(s.Manifest.Entries, entry)
		return nil
	}

	entry.Existed = true
	if isLink, linkKind := fsutil.IsLink(absDest); isLink {
		entry.Kind = linkKind
		target, err := fsutil.ReadLinkTarget(absDest)
		if err != nil {
			return fmt.Errorf("read link %q: %w", absDest, err)
		}
		entry.LinkTarget = target
		s.Manifest.Entries = append(s.Manifest.Entries, entry)
		return nil
	}

	info, err := os.Stat(absDest)
	if err != nil {
		return err
	}

	relName := fmt.Sprintf("items/%03d_%s", len(s.Manifest.Entries), filepath.Base(absDest))
	backupPath := filepath.Join(s.Dir, filepath.FromSlash(relName))
	entry.BackupRel = relName

	if info.IsDir() {
		entry.Kind = "dir"
		if err := fsutil.CopyDir(absDest, backupPath); err != nil {
			return fmt.Errorf("backup dir %q: %w", absDest, err)
		}
	} else {
		entry.Kind = "file"
		if err := fsutil.CopyFile(absDest, backupPath); err != nil {
			return fmt.Errorf("backup file %q: %w", absDest, err)
		}
	}

	s.Manifest.Entries = append(s.Manifest.Entries, entry)
	return nil
}

// Commit writes manifest.json if at least one entry was recorded.
func (s *Snapshot) Commit() (bool, error) {
	if len(s.Manifest.Entries) == 0 {
		return false, nil
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return false, err
	}
	data, err := json.MarshalIndent(s.Manifest, "", "  ")
	if err != nil {
		return false, err
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(s.Dir, ManifestFile), data, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// List returns all backup manifests sorted newest-first.
func List(backupRoot string) ([]Manifest, error) {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Manifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		mPath := filepath.Join(backupRoot, e.Name(), ManifestFile)
		data, err := os.ReadFile(mPath)
		if err != nil {
			continue
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// RestoreAction describes one operation performed (or planned) during rollback.
type RestoreAction struct {
	Dest   string `json:"dest"`
	Action string `json:"action"` // "restore_file", "restore_dir", "restore_link", "remove_created"
}

// RestoreResult summarizes a rollback operation.
type RestoreResult struct {
	SnapshotID string          `json:"snapshot_id"`
	DryRun     bool            `json:"dry_run"`
	Actions    []RestoreAction `json:"actions"`
}

// Restore rolls back files to the specified snapshot ID (or latest if empty).
func Restore(backupRoot, snapshotID string, dryRun bool) (*RestoreResult, error) {
	manifests, err := List(backupRoot)
	if err != nil {
		return nil, err
	}
	if len(manifests) == 0 {
		return nil, fmt.Errorf("no backup snapshots found in %q", backupRoot)
	}

	var chosen *Manifest
	if snapshotID == "" {
		chosen = &manifests[0]
	} else {
		for i := range manifests {
			if manifests[i].ID == snapshotID {
				chosen = &manifests[i]
				break
			}
		}
		if chosen == nil {
			return nil, fmt.Errorf("snapshot %q not found in %q", snapshotID, backupRoot)
		}
	}

	snapDir := filepath.Join(backupRoot, chosen.ID)
	res := &RestoreResult{
		SnapshotID: chosen.ID,
		DryRun:     dryRun,
	}

	for _, entry := range chosen.Entries {
		if !entry.Existed {
			res.Actions = append(res.Actions, RestoreAction{Dest: entry.Dest, Action: "remove_created"})
			if !dryRun {
				if err := fsutil.SafeRemove(entry.Dest); err != nil {
					return nil, fmt.Errorf("remove %q: %w", entry.Dest, err)
				}
			}
			continue
		}

		switch entry.Kind {
		case "file":
			res.Actions = append(res.Actions, RestoreAction{Dest: entry.Dest, Action: "restore_file"})
			if !dryRun {
				if err := fsutil.SafeRemove(entry.Dest); err != nil {
					return nil, err
				}
				src := filepath.Join(snapDir, filepath.FromSlash(entry.BackupRel))
				if err := fsutil.CopyFile(src, entry.Dest); err != nil {
					return nil, fmt.Errorf("restore file %q: %w", entry.Dest, err)
				}
			}
		case "dir":
			res.Actions = append(res.Actions, RestoreAction{Dest: entry.Dest, Action: "restore_dir"})
			if !dryRun {
				if err := fsutil.SafeRemove(entry.Dest); err != nil {
					return nil, err
				}
				src := filepath.Join(snapDir, filepath.FromSlash(entry.BackupRel))
				if err := fsutil.CopyDir(src, entry.Dest); err != nil {
					return nil, fmt.Errorf("restore dir %q: %w", entry.Dest, err)
				}
			}
		case "symlink":
			res.Actions = append(res.Actions, RestoreAction{Dest: entry.Dest, Action: "restore_link"})
			if !dryRun {
				if err := fsutil.SafeRemove(entry.Dest); err != nil {
					return nil, err
				}
				if err := os.MkdirAll(filepath.Dir(entry.Dest), 0o755); err != nil {
					return nil, err
				}
				if err := os.Symlink(entry.LinkTarget, entry.Dest); err != nil {
					return nil, fmt.Errorf("restore symlink %q: %w", entry.Dest, err)
				}
			}
		case "junction":
			res.Actions = append(res.Actions, RestoreAction{Dest: entry.Dest, Action: "restore_link"})
			if !dryRun {
				if err := fsutil.SafeRemove(entry.Dest); err != nil {
					return nil, err
				}
				if err := fsutil.CreateJunction(entry.LinkTarget, entry.Dest); err != nil {
					return nil, fmt.Errorf("restore junction %q: %w", entry.Dest, err)
				}
			}
		}
	}

	return res, nil
}
