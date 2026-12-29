//go:build windows

package fsutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const fileAttributeReparsePoint = 0x0400

// CreateJunction creates a Windows NTFS Directory Junction (mklink /J).
// Unlike symlinks, junctions do not require administrator privileges or Developer Mode.
func CreateJunction(target, link string) error {
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	absLink, err := filepath.Abs(link)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absLink), 0o755); err != nil {
		return err
	}
	cmd := exec.Command("cmd", "/c", "mklink", "/J", absLink, absTarget)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mklink /J failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// IsLink reports whether path is a symlink or NTFS reparse point (junction).
func IsLink(path string) (bool, string) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, ""
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true, "symlink"
	}
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		if data.FileAttributes&fileAttributeReparsePoint != 0 {
			return true, "junction"
		}
	}
	return false, ""
}

// ReadLinkTarget returns the destination path of a symlink or junction.
func ReadLinkTarget(path string) (string, error) {
	return os.Readlink(path)
}
