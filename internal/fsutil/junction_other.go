//go:build !windows

package fsutil

import (
	"fmt"
	"os"
)

// CreateJunction is only supported on Windows.
func CreateJunction(target, link string) error {
	return fmt.Errorf("NTFS directory junction is only supported on Windows")
}

// IsLink reports whether path is a symlink.
func IsLink(path string) (bool, string) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, ""
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true, "symlink"
	}
	return false, ""
}

// ReadLinkTarget returns the destination path of a symlink.
func ReadLinkTarget(path string) (string, error) {
	return os.Readlink(path)
}
