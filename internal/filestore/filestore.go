// Package filestore copies Odoo filestores with rsync-like semantics.
package filestore

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ydrsoluciones/soit/internal/runner"
)

type Stats struct {
	Files   int   `json:"files"`
	Bytes   int64 `json:"bytes"`
	Removed int   `json:"removed"`
}

// Sync copies src into dst. With prune, files that no longer exist in src are
// removed from dst. Existing files are overwritten atomically.
func Sync(ctx context.Context, src, dst string, prune bool) (Stats, error) {
	var stats Stats
	if _, err := os.Stat(src); err != nil {
		return stats, err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return stats, err
	}

	seen := map[string]bool{}
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		seen[rel] = true
		if err := copyFile(path, target, info.Mode().Perm()); err != nil {
			return err
		}
		stats.Files++
		stats.Bytes += info.Size()
		_ = os.Chtimes(target, info.ModTime(), info.ModTime())
		return nil
	})
	if err != nil {
		return stats, err
	}

	if prune {
		removed, err := pruneExtra(dst, seen)
		if err != nil {
			return stats, err
		}
		stats.Removed = removed
	}
	return stats, nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".soit-fs-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

func pruneExtra(dst string, keep map[string]bool) (int, error) {
	var dirs []string
	removed := 0
	err := filepath.WalkDir(dst, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(dst, path)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		if keep[rel] {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		removed++
		return nil
	})
	if err != nil {
		return removed, err
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err == nil && len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}
	return removed, nil
}

// Count returns the number of regular files below root.
func Count(root string) (int, error) {
	count := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return count, err
}

// DetectUIDGID asks the Odoo image for its runtime uid/gid.
func DetectUIDGID(ctx context.Context, r runner.Runner, image string) (uid, gid int, err error) {
	uid, err = runID(ctx, r, image, "-u")
	if err != nil {
		return 0, 0, err
	}
	gid, err = runID(ctx, r, image, "-g")
	if err != nil {
		return 0, 0, err
	}
	return uid, gid, nil
}

func runID(ctx context.Context, r runner.Runner, image, flag string) (int, error) {
	res, err := r.Run(ctx, runner.Command{
		Name: "docker",
		Args: []string{"run", "--rm", "--entrypoint", "id", image, flag, "odoo"},
	})
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil {
		return 0, fmt.Errorf("parse id output %q: %w", res.Stdout, err)
	}
	return n, nil
}

// ChownTree changes ownership recursively. It requires root; callers should
// treat failure as a warning with the exact command to run.
func ChownTree(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, uid, gid)
	})
}
