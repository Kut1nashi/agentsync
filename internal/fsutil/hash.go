package fsutil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// NormalizeBytes replaces CRLF with LF when normalizeLF is true.
func NormalizeBytes(data []byte, normalizeLF bool) []byte {
	if !normalizeLF {
		return data
	}
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
}

// HashBytes returns the lowercase hex SHA-256 hash of data (optionally LF-normalized).
func HashBytes(data []byte, normalizeLF bool) string {
	sum := sha256.Sum256(NormalizeBytes(data, normalizeLF))
	return hex.EncodeToString(sum[:])
}

// HashFile returns the SHA-256 hash of a file on disk.
func HashFile(path string, normalizeLF bool) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return HashBytes(data, normalizeLF), nil
}

// HashDir computes a deterministic SHA-256 digest over all files in a directory tree
// (paths sorted in slash form, contents optionally LF-normalized).
func HashDir(root string, normalizeLF bool) (string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", root)
	}

	var relPaths []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		relPaths = append(relPaths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(relPaths)

	h := sha256.New()
	for _, rel := range relPaths {
		full := filepath.Join(root, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			return "", err
		}
		norm := NormalizeBytes(data, normalizeLF)
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(norm)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Exists reports whether path exists (following symlinks/junctions).
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Lexists reports whether a directory entry exists at path without following links.
func Lexists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// CopyFile copies a single file atomically creating parent directories if needed.
func CopyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	return WriteFile(dst, data, info.Mode().Perm())
}

// WriteFile creates parent directories and writes data to dst.
func WriteFile(dst string, data []byte, perm fs.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, perm)
}

// CopyDir recursively copies src directory to dst directory (replacing any existing files in dst).
func CopyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("source %q is not a directory", src)
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyStream(p, target)
	})
}

func copyStream(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// SamePath reports whether two paths refer to the same absolute cleaned location.
func SamePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	// Try resolving symlinks when both exist.
	if rA, err := filepath.EvalSymlinks(absA); err == nil {
		absA = rA
	}
	if rB, err := filepath.EvalSymlinks(absB); err == nil {
		absB = rB
	}
	return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
}

// SafeRemove removes a symlink/junction safely without deleting its target contents,
// or removes a regular file/directory tree.
func SafeRemove(path string) error {
	if !Lexists(path) {
		return nil
	}
	isLink, _ := IsLink(path)
	if isLink {
		return os.Remove(path)
	}
	return os.RemoveAll(path)
}
