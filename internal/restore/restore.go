// Package restore restores an Odoo database ZIP (dump + filestore).
package restore

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/database"
	"github.com/ydrsoluciones/soit/internal/filestore"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/instance"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/odoo"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type Deps struct {
	Cfg          *config.Config
	Layout       infra.Layout
	UI           *ui.UI
	Writer       *fileutil.Writer
	Infra        *compose.Client
	StackCompose func(infra.Stack) *compose.Client
	DB           *database.Client
	Runner       runner.Runner
	DryRun       bool
	Yes          bool
}

type Options struct {
	Zip            string
	Database       string
	Stack          string
	// OdooVersion optionally overrides the Odoo image tag used only for
	// filestore UID/GID detection. When empty, the version is inferred
	// from the target stack's docker-compose.yml (its pinned odoo:<ver>
	// image). It is never read from the infra .env.
	OdooVersion    string
	OnExists       string // fail|skip|replace
	Filestore      string // auto|skip
	PruneFilestore bool
	UID            int
	GID            int
	NoChown        bool
}

type Result struct {
	Database     string `json:"database"`
	Stack        string `json:"stack"`
	Dump         string `json:"dump"`
	DumpFormat   string `json:"dump_format"`
	Tables       int    `json:"tables"`
	Files        int    `json:"filestore_files"`
	Removed      int    `json:"filestore_removed"`
	Replaced     bool   `json:"replaced"`
	Skipped      bool   `json:"skipped"`
	LogPath      string `json:"log_path"`
	OdooRestart  bool   `json:"odoo_restarted"`
	Health       string `json:"health"`
	ConfigUpdate bool   `json:"config_updated"`
}

// Restore converges a database from a ZIP. The database is created only when
// missing; an existing database is only replaced with OnExists=replace.
func Restore(ctx context.Context, d Deps, opts Options) (Result, error) {
	if err := naming.DBName(opts.Database); err != nil {
		return Result{}, err
	}
	if opts.OnExists == "" {
		opts.OnExists = "fail"
	}
	switch opts.OnExists {
	case "fail", "skip", "replace":
	default:
		return Result{}, fmt.Errorf("invalid --on-exists %q (fail|skip|replace)", opts.OnExists)
	}
	if opts.Filestore == "" {
		opts.Filestore = "auto"
	}
	switch opts.Filestore {
	case "auto", "skip":
	default:
		return Result{}, fmt.Errorf("invalid --filestore %q (auto|skip)", opts.Filestore)
	}

	info, err := os.Stat(opts.Zip)
	if err != nil {
		return Result{}, fmt.Errorf("cannot read %s: %w", opts.Zip, err)
	}
	if info.IsDir() {
		return Result{}, fmt.Errorf("%s is a directory, expected a .zip", opts.Zip)
	}
	stack, err := d.Layout.Stack(opts.Stack)
	if err != nil {
		return Result{}, err
	}
	if err := d.DB.Health(ctx); err != nil {
		return Result{}, err
	}

	tmpBase := d.Layout.TmpDir
	if d.DryRun {
		// Keep --dry-run free of side effects, including .soit/ creation.
		tmpBase = ""
	}
	tmpDir, err := os.MkdirTemp(tmpBase, "restore-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmpDir)

	d.UI.Step("extract %s", filepath.Base(opts.Zip))
	if err := extractZip(opts.Zip, tmpDir); err != nil {
		return Result{}, err
	}
	dumpPath, custom, err := findDump(tmpDir)
	if err != nil {
		return Result{}, err
	}
	dumpFormat := "plain SQL"
	if custom {
		dumpFormat = "pg_restore custom"
	}
	d.UI.Info("dump: %s (%s)", filepath.Base(dumpPath), dumpFormat)

	fsSrc, fsFiles := findFilestore(tmpDir)
	if fsSrc != "" {
		d.UI.Info("filestore: %s (%d files)", fsSrc, fsFiles)
	} else {
		d.UI.Warn("the ZIP does not contain a filestore; only the database will be restored")
	}

	res := Result{
		Database:   opts.Database,
		Stack:      opts.Stack,
		Dump:       filepath.Base(dumpPath),
		DumpFormat: dumpFormat,
		Files:      fsFiles,
	}

	exists, err := d.DB.Exists(ctx, opts.Database)
	if err != nil {
		return res, err
	}
	switch {
	case exists && opts.OnExists == "skip":
		res.Skipped = true
		d.UI.Info("database %s exists; skipping (--on-exists=skip)", opts.Database)
		return res, nil
	case exists && opts.OnExists == "fail":
		return res, fmt.Errorf("database %s already exists; use --on-exists=replace (destructive) or --on-exists=skip", opts.Database)
	case exists:
		if !d.Yes && !d.DryRun {
			return res, ui.Exitf(ui.ExitUsage, "--on-exists=replace will drop %s; re-run with --yes to confirm", opts.Database)
		}
		res.Replaced = true
		d.UI.Warn("dropping existing database %s", opts.Database)
		if err := d.DB.Drop(ctx, opts.Database, true); err != nil {
			return res, fmt.Errorf("drop %s: %w", opts.Database, err)
		}
	}
	if !exists || res.Replaced {
		if d.DryRun {
			d.UI.Plan("+", "create database %s", opts.Database)
		} else if err := d.DB.Create(ctx, opts.Database); err != nil {
			return res, fmt.Errorf("create %s: %w", opts.Database, err)
		}
	}

	logPath := filepath.Join(d.Layout.LogsDir, fmt.Sprintf("restore-%s-%s.log", opts.Database, time.Now().UTC().Format("20060102T150405")))
	res.LogPath = logPath
	if d.DryRun {
		d.UI.Plan("+", "restore %s into %s (log: %s)", res.Dump, opts.Database, logPath)
		return res, nil
	}
	if err := os.MkdirAll(d.Layout.LogsDir, 0o700); err != nil {
		return res, err
	}

	d.UI.Step("restore database")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return res, err
	}
	dumpFile, err := os.Open(dumpPath)
	if err != nil {
		logFile.Close()
		return res, err
	}
	code, restoreErr := d.DB.Restore(ctx, opts.Database, dumpFile, custom, logFile)
	dumpFile.Close()
	logFile.Close()
	if restoreErr != nil {
		return res, fmt.Errorf("%w\nlast log lines:\n%s", restoreErr, tailLines(logPath, 25))
	}
	if code == 1 {
		d.UI.Warn("pg_restore reported warnings (exit 1); verification decides success")
	}

	tables, err := d.DB.TableCount(ctx, opts.Database)
	if err != nil {
		return res, err
	}
	res.Tables = tables
	if tables < 10 {
		return res, fmt.Errorf("restore failed: %s has only %d tables\nlast log lines:\n%s", opts.Database, tables, tailLines(logPath, 25))
	}
	d.UI.Success("database restored (%d tables)", tables)
	if mods, err := d.DB.InstalledModules(ctx, opts.Database, 10); err == nil && len(mods) > 0 {
		d.UI.Info("modules: %s", strings.Join(mods, ", "))
	}

	if opts.Filestore == "auto" && fsSrc != "" {
		dest := filepath.Join(stack.DataDir, "filestore", opts.Database)
		d.UI.Step("sync filestore")
		stats, err := filestore.Sync(ctx, fsSrc, dest, opts.PruneFilestore)
		if err != nil {
			return res, fmt.Errorf("filestore sync: %w", err)
		}
		res.Files = stats.Files
		res.Removed = stats.Removed
		uid, gid := opts.UID, opts.GID
		if !opts.NoChown {
			if uid == 0 && gid == 0 {
				version := strings.TrimSpace(opts.OdooVersion)
				if version == "" {
					if v := instance.OdooVersionFromStack(stack); v != "" {
						version = v
						d.UI.Debug("inferred odoo version %s from %s", version, stack.ComposeFile)
					}
				}
				if version != "" {
					if u, g, err := filestore.DetectUIDGID(ctx, d.Runner, "odoo:"+version); err == nil {
						uid, gid = u, g
					} else {
						d.UI.Debug("cannot detect UID/GID from odoo:%s: %v", version, err)
						uid, gid = 101, 101
					}
				} else {
					d.UI.Debug("no odoo version available for UID/GID detection; using 101:101")
					uid, gid = 101, 101
				}
			}
			if uid > 0 || gid > 0 {
				if err := filestore.ChownTree(dest, uid, gid); err != nil {
					d.UI.Warn("cannot chown %s to %d:%d (%v)", dest, uid, gid, err)
					d.UI.Warn("run: sudo chown -R %d:%d %s", uid, gid, dest)
				}
			}
		}
		d.UI.Success("filestore synced (%d files)", stats.Files)
	}

	confChanged := false
	current, err := os.ReadFile(stack.ConfFile)
	if err != nil {
		return res, fmt.Errorf("read %s: %w", stack.ConfFile, err)
	}
	if db, _ := odoo.GetKey(current, "options", "db_name"); db != opts.Database {
		updated, changed := odoo.SetKey(current, "options", "db_name", opts.Database)
		if changed {
			if _, err := d.Writer.Ensure(stack.ConfFile, updated, fileutil.Options{AllowUnmanaged: true, Force: true, Mode: 0o644}); err != nil {
				return res, err
			}
			confChanged = true
			res.ConfigUpdate = true
			d.UI.Info("odoo.conf db_name updated to %s", opts.Database)
		}
	} else {
		d.UI.Info("odoo.conf already points to %s", opts.Database)
	}

	client := d.StackCompose(stack)
	d.UI.Step("restart odoo")
	if err := client.Up(ctx, compose.UpOptions{Wait: false}); err != nil {
		return res, err
	}
	if confChanged {
		if err := client.Restart(ctx, "odoo"); err != nil {
			return res, err
		}
		res.OdooRestart = true
	}

	res.Health = waitForHealth(ctx, d, stack.Name, 60*time.Second)
	return res, nil
}

func extractZip(src, dst string) error {
	reader, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer reader.Close()
	root := filepath.Clean(dst)
	for _, f := range reader.File {
		clean := filepath.Clean(f.Name)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("refusing unsafe path in zip: %s", f.Name)
		}
		target := filepath.Join(root, clean)
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return fmt.Errorf("refusing path traversal in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		if closeErr := out.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func findDump(root string) (string, bool, error) {
	var found string
	best := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			if rel != "." && strings.Count(rel, string(os.PathSeparator)) >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		// Prefer a custom-format dump when the ZIP contains more than one
		// candidate; lexical order alone would be arbitrary.
		score := dumpScore(d.Name())
		if score > best {
			best = score
			found = path
		}
		return nil
	})
	if err != nil {
		return "", false, err
	}
	if found == "" {
		return "", false, errors.New("no .sql, .dump or .backup file found in the ZIP")
	}
	custom := false
	switch strings.ToLower(filepath.Ext(found)) {
	case ".dump", ".backup":
		custom = true
	default:
		head := make([]byte, 5)
		f, err := os.Open(found)
		if err == nil {
			n, _ := io.ReadFull(f, head)
			f.Close()
			if n == 5 && string(head) == "PGDMP" {
				custom = true
			}
		}
	}
	return found, custom, nil
}

func dumpScore(name string) int {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".dump", ".backup":
		return 2
	case ".sql":
		return 1
	default:
		return 0
	}
}

func findFilestore(root string) (string, int) {
	dir := filepath.Join(root, "filestore")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", 0
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		var children []string
		for _, e := range entries {
			if e.IsDir() {
				children = append(children, filepath.Join(dir, e.Name()))
			}
		}
		if len(children) == 1 {
			count, _ := filestore.Count(children[0])
			return children[0], count
		}
	}
	count, _ := filestore.Count(dir)
	return dir, count
}

func tailLines(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	const maxRead = 64 * 1024
	offset := info.Size() - maxRead
	if offset < 0 {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func waitForHealth(ctx context.Context, d Deps, stackName string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	url := fmt.Sprintf("http://odoo-%s:8069/web/health", stackName)
	last := ""
	for time.Now().Before(deadline) {
		res, err := d.Infra.ExecCapture(ctx, compose.ExecOptions{Service: "nginx", TTY: false, ReadOnly: true}, []string{"wget", "-qO-", url})
		body := strings.TrimSpace(res.Stdout)
		if err == nil && (strings.Contains(body, "pass") || strings.Contains(body, "ok")) {
			d.UI.Success("Odoo health OK: %s", body)
			return body
		}
		last = strings.TrimSpace(res.Stderr + " " + body)
		select {
		case <-ctx.Done():
			return "unknown"
		case <-time.After(5 * time.Second):
		}
	}
	d.UI.Warn("Odoo did not report healthy within %s: %s", timeout, last)
	return "unknown"
}
