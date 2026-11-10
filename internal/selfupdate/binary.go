package selfupdate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const BinaryName = "soit"

// InstalledBinaryName returns the executable file name for the current OS.
func InstalledBinaryName() string {
	if runtime.GOOS == "windows" {
		return BinaryName + ".exe"
	}
	return BinaryName
}

// ResolveExecutable returns the real path of the running binary, following
// symlinks so an upgrade replaces the file instead of the link.
func ResolveExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate the running binary: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", exe, err)
	}
	return resolved, nil
}

// IsGoRunBinary reports whether path belongs to the temporary tree created by
// "go run". Those binaries disappear when the process exits, so installing or
// upgrading them would leave a broken target.
func IsGoRunBinary(path string) bool {
	return strings.Contains(filepath.ToSlash(path), "/go-build")
}

// Replace writes data to target atomically: a temporary file in the same
// directory is fsynced, chmodded and renamed over the target. If target is a
// symlink, its destination is replaced and the returned path is the resolved
// file.
func Replace(target string, data []byte, mode os.FileMode) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", errors.New("empty target path")
	}
	if mode == 0 {
		mode = 0o755
	}

	if linkInfo, err := os.Lstat(target); err == nil && linkInfo.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(target)
		if err != nil {
			return "", fmt.Errorf("resolve symlink %s: %w", target, err)
		}
		target = resolved
	}

	dir := filepath.Dir(target)
	var current os.FileInfo
	info, err := os.Stat(target)
	switch {
	case err == nil:
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", target)
		}
		current = info
		mode = info.Mode().Perm()
	case errors.Is(err, os.ErrNotExist):
		// New file: keep the requested mode.
	default:
		return "", fmt.Errorf("inspect %s: %w", target, err)
	}

	tmp, err := os.CreateTemp(dir, ".soit-upgrade-*")
	if err != nil {
		return "", fmt.Errorf("create temporary file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("fsync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", tmpName, err)
	}
	if current != nil {
		// Best effort: preserve ownership when root replaces a user's binary.
		_ = preserveOwner(tmpName, current)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", fmt.Errorf("replace %s: %w", target, err)
	}
	// Best effort: make the rename durable.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return target, nil
}

// InstallOptions controls Install.
type InstallOptions struct {
	Source string
	Dir    string
	Force  bool
	DryRun bool
}

// InstallResult describes what Install did or would do.
type InstallResult struct {
	Source           string `json:"source"`
	Dir              string `json:"dir"`
	Path             string `json:"path"`
	InPath           bool   `json:"in_path"`
	Changed          bool   `json:"changed"`
	AlreadyInstalled bool   `json:"already_installed"`
	DryRun           bool   `json:"dry_run"`
}

// Install copies the running binary into a directory on PATH. It never uses
// the network and never invokes sudo. An existing regular file is replaced
// idempotently; symlinks and non-regular files require Force.
func Install(opts InstallOptions) (InstallResult, error) {
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		var err error
		source, err = ResolveExecutable()
		if err != nil {
			return InstallResult{}, err
		}
	}
	absSource, err := filepath.Abs(source)
	if err != nil {
		return InstallResult{}, fmt.Errorf("resolve source %s: %w", source, err)
	}
	source = absSource
	if resolved, err := filepath.EvalSymlinks(source); err == nil {
		source = resolved
	}
	if IsGoRunBinary(source) && !opts.DryRun {
		return InstallResult{}, fmt.Errorf("refusing to install a temporary 'go run' binary (%s)", source)
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir, err = DefaultInstallDir()
		if err != nil {
			return InstallResult{}, err
		}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return InstallResult{}, fmt.Errorf("resolve target directory %s: %w", dir, err)
	}
	target := filepath.Join(dir, InstalledBinaryName())
	result := InstallResult{
		Source: source,
		Dir:    dir,
		Path:   target,
		InPath: isInPATH(dir),
		DryRun: opts.DryRun,
	}

	if sameFile(source, target) {
		result.AlreadyInstalled = true
		return result, nil
	}

	srcInfo, err := os.Stat(source)
	if err != nil {
		return InstallResult{}, fmt.Errorf("inspect %s: %w", source, err)
	}
	if !srcInfo.Mode().IsRegular() {
		return InstallResult{}, fmt.Errorf("%s is not a regular file", source)
	}

	targetInfo, targetErr := os.Lstat(target)
	if targetErr == nil {
		switch {
		case targetInfo.Mode()&os.ModeSymlink != 0:
			if !opts.Force {
				return InstallResult{}, fmt.Errorf("%s is a symlink; use --force to replace it", target)
			}
		case !targetInfo.Mode().IsRegular():
			return InstallResult{}, fmt.Errorf("%s is not a regular file; remove it first", target)
		}
	} else if !errors.Is(targetErr, os.ErrNotExist) {
		return InstallResult{}, fmt.Errorf("inspect %s: %w", target, targetErr)
	}

	srcData, err := os.ReadFile(source)
	if err != nil {
		return InstallResult{}, fmt.Errorf("read %s: %w", source, err)
	}
	if targetErr == nil && targetInfo.Mode().IsRegular() {
		if targetData, err := os.ReadFile(target); err == nil && bytes.Equal(srcData, targetData) {
			result.AlreadyInstalled = true
			return result, nil
		}
	}

	result.Changed = true
	if opts.DryRun {
		return result, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("create %s: %w", dir, err)
	}
	if targetErr == nil && targetInfo.Mode()&os.ModeSymlink != 0 && opts.Force {
		if err := os.Remove(target); err != nil {
			return InstallResult{}, fmt.Errorf("remove %s: %w", target, err)
		}
	}
	written, err := Replace(target, srcData, 0o755)
	if err != nil {
		return InstallResult{}, err
	}
	result.Path = written
	return result, nil
}

// DefaultInstallDir picks a writable directory that is likely on PATH.
func DefaultInstallDir() (string, error) {
	if runtime.GOOS == "windows" {
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			return filepath.Join(localAppData, "Programs", "soit"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("determine home directory: %w", err)
		}
		return filepath.Join(home, "bin"), nil
	}

	if os.Geteuid() == 0 && canWriteDir("/usr/local/bin") {
		return "/usr/local/bin", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	localBin := filepath.Join(home, ".local", "bin")
	userBin := filepath.Join(home, "bin")
	if os.Geteuid() == 0 {
		return localBin, nil
	}
	if isInPATH(localBin) {
		return localBin, nil
	}
	if isInPATH(userBin) {
		return userBin, nil
	}
	return localBin, nil
}

// PATHHint returns a command or shell line that adds dir to PATH.
func PATHHint(dir string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`PowerShell: $p=[Environment]::GetEnvironmentVariable('Path','User'); if($p -notlike '*%s*'){[Environment]::SetEnvironmentVariable('Path',"$p;%s",'User')}`, dir, dir)
	}
	return fmt.Sprintf("export PATH=%q:$PATH", dir)
}

func canWriteDir(dir string) bool {
	info, err := os.Stat(dir)
	if err == nil {
		if !info.IsDir() {
			return false
		}
		f, err := os.CreateTemp(dir, ".soit-write-test-*")
		if err != nil {
			return false
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		return true
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		return false
	}
	return canWriteDir(parent)
}

func isInPATH(dir string) bool {
	dir = filepath.Clean(dir)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry == "" {
			entry = "."
		}
		entry = filepath.Clean(entry)
		if abs, err := filepath.Abs(entry); err == nil {
			entry = abs
		}
		if entry == dir {
			return true
		}
		if resolved, err := filepath.EvalSymlinks(entry); err == nil && resolved == dir {
			return true
		}
	}
	return false
}

func sameFile(a, b string) bool {
	aInfo, err := os.Stat(a)
	if err != nil {
		return false
	}
	bInfo, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(aInfo, bInfo)
}
