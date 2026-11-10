package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// UpgradeOptions controls Upgrade.
type UpgradeOptions struct {
	Current    string
	Version    string
	Prerelease bool
	Force      bool
	DryRun     bool
	Check      bool
	Target     string
	GOOS       string
	GOARCH     string
}

// UpgradeResult describes the release that was found and whether the binary
// was replaced.
type UpgradeResult struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	Updated         bool   `json:"updated"`
	Asset           string `json:"asset,omitempty"`
	Path            string `json:"path,omitempty"`
	Prerelease      bool   `json:"prerelease,omitempty"`
}

// Upgrade resolves a release, verifies its checksum, extracts the binary and
// replaces the running executable atomically. Check and DryRun never write.
func Upgrade(ctx context.Context, client *Client, opts UpgradeOptions) (UpgradeResult, error) {
	if client == nil {
		client = NewClient("", "")
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	if opts.GOARCH == "" {
		opts.GOARCH = runtime.GOARCH
	}

	result := UpgradeResult{Current: NormalizeVersion(opts.Current)}
	var (
		rel Release
		err error
	)
	if opts.Version != "" {
		rel, err = client.ReleaseByTag(ctx, opts.Version)
	} else {
		rel, err = client.Latest(ctx, opts.Prerelease)
	}
	if err != nil {
		return result, err
	}
	if rel.Draft {
		return result, fmt.Errorf("release %s is a draft", rel.TagName)
	}
	result.Latest = NormalizeVersion(rel.TagName)
	result.Prerelease = rel.Prerelease

	asset, err := SelectAsset(rel, opts.GOOS, opts.GOARCH)
	if err != nil {
		return result, err
	}
	result.Asset = asset.Name

	cmp, err := Compare(opts.Current, rel.TagName)
	if err != nil {
		return result, err
	}
	result.UpdateAvailable = cmp < 0
	if opts.Check {
		return result, nil
	}
	if !result.UpdateAvailable && !opts.Force {
		return result, nil
	}

	target := opts.Target
	if target == "" {
		target, err = ResolveExecutable()
		if err != nil {
			return result, err
		}
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return result, fmt.Errorf("resolve target %s: %w", target, err)
	}
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	result.Path = target
	if IsGoRunBinary(target) && !opts.DryRun {
		return result, fmt.Errorf("refusing to replace a temporary 'go run' binary (%s)", target)
	}
	if opts.DryRun {
		return result, nil
	}

	archive, err := client.DownloadVerified(ctx, rel, asset)
	if err != nil {
		return result, err
	}
	binary, err := ExtractBinary(archive)
	if err != nil {
		return result, err
	}
	written, err := Replace(target, binary, 0o755)
	if err != nil {
		return result, err
	}
	result.Path = written
	result.Updated = true
	return result, nil
}

// IsPermissionError reports whether err was caused by a read-only target.
func IsPermissionError(err error) bool {
	return errors.Is(err, os.ErrPermission)
}
