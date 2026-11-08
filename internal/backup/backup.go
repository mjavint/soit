// Package backup creates Odoo ZIP backups (database + filestore) and
// file-only backups of the infrastructure and stacks.
package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/database"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type Deps struct {
	Cfg    *config.Config
	Layout infra.Layout
	UI     *ui.UI
	DB     *database.Client
	Runner runner.Runner
	DryRun bool
	Yes    bool
}

type Manifest struct {
	Kind           string   `json:"kind"`
	Creator        string   `json:"creator"`
	CreatedAt      string   `json:"created_at"`
	Database       string   `json:"database,omitempty"`
	Stack          string   `json:"stack,omitempty"`
	DumpFormat     string   `json:"dump_format,omitempty"`
	DumpFile       string   `json:"dump_file,omitempty"`
	Filestore      bool     `json:"filestore,omitempty"`
	FilestoreFiles int      `json:"filestore_files,omitempty"`
	Files          int      `json:"files,omitempty"`
	Root           string   `json:"root,omitempty"`
	Stacks         []string `json:"stacks,omitempty"`
	IncludeSecrets bool     `json:"include_secrets,omitempty"`
	IncludeData    bool     `json:"include_data,omitempty"`
}

type DBOptions struct {
	Database    string
	Stack       string
	Output      string
	Format      string // odoo|custom
	NoFilestore bool
}

type DBResult struct {
	Database string `json:"database"`
	Stack    string `json:"stack,omitempty"`
	Output   string `json:"output"`
	Checksum string `json:"checksum,omitempty"`
	Dump     string `json:"dump"`
	Format   string `json:"format"`
	Files    int    `json:"files"`
}

type FileOptions struct {
	Kind        string // infra|stack|soit
	Stacks      []string
	OutputDir   string
	NoSecrets   bool
	IncludeData bool
}

type FileResult struct {
	Output   string   `json:"output"`
	Checksum string   `json:"checksum,omitempty"`
	Kind     string   `json:"kind"`
	Files    int      `json:"files"`
	Stacks   []string `json:"stacks,omitempty"`
}

type zipEntry struct {
	Name    string
	Source  string
	Content []byte
	Mode    os.FileMode
}

func nowName() string {
	return time.Now().UTC().Format("20060102T150405")
}

func resolveUnderRoot(root, path string) string {
	if path == "" {
		return path
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

func dumpFileName(format string) string {
	if format == "custom" {
		return "dump.dump"
	}
	return "dump.sql"
}

func BackupDB(ctx context.Context, d Deps, opts DBOptions) (DBResult, error) {
	if err := naming.DBName(opts.Database); err != nil {
		return DBResult{}, err
	}
	if opts.Format == "" {
		opts.Format = "odoo"
	}
	if opts.Format != "odoo" && opts.Format != "custom" {
		return DBResult{}, fmt.Errorf("invalid --format %q (odoo|custom)", opts.Format)
	}
	if opts.Stack == "" && !opts.NoFilestore {
		stacks, err := d.Layout.Stacks()
		if err != nil {
			return DBResult{}, err
		}
		var matches []string
		for _, s := range stacks {
			if s.Database() == opts.Database {
				matches = append(matches, s.Name)
			}
		}
		switch len(matches) {
		case 1:
			opts.Stack = matches[0]
		case 0:
			return DBResult{}, fmt.Errorf("cannot infer the stack for database %s; pass --stack or --no-filestore", opts.Database)
		default:
			return DBResult{}, fmt.Errorf("database %s belongs to multiple stacks (%s); pass --stack", opts.Database, strings.Join(matches, ", "))
		}
	}
	if opts.Stack != "" {
		if err := naming.StackName(opts.Stack); err != nil {
			return DBResult{}, err
		}
		if _, err := d.Layout.Stack(opts.Stack); err != nil {
			return DBResult{}, err
		}
	}
	output := opts.Output
	if output == "" {
		output = filepath.Join(d.Layout.Root, "dbs", opts.Database+"-"+nowName()+".zip")
	} else {
		output = resolveUnderRoot(d.Layout.Root, output)
	}
	res := DBResult{Database: opts.Database, Stack: opts.Stack, Output: output, Dump: dumpFileName(opts.Format), Format: opts.Format}
	if d.DryRun {
		return res, nil
	}
	if d.DB == nil {
		return DBResult{}, fmt.Errorf("internal: database client not configured")
	}
	if err := d.DB.Health(ctx); err != nil {
		return DBResult{}, err
	}
	exists, err := d.DB.Exists(ctx, opts.Database)
	if err != nil {
		return DBResult{}, err
	}
	if !exists {
		return DBResult{}, fmt.Errorf("database %s does not exist", opts.Database)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		return DBResult{}, err
	}
	tmpDir, err := os.MkdirTemp(d.Layout.TmpDir, "db-backup-*")
	if err != nil {
		return DBResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	if d.UI != nil {
		d.UI.Step("dump database %s", opts.Database)
	}
	dumpPath := filepath.Join(tmpDir, dumpFileName(opts.Format))
	dumpFile, err := os.Create(dumpPath)
	if err != nil {
		return DBResult{}, err
	}
	defer dumpFile.Close()
	if err := d.DB.Dump(ctx, opts.Database, opts.Format, dumpFile); err != nil {
		return DBResult{}, err
	}
	if err := dumpFile.Close(); err != nil {
		return DBResult{}, err
	}
	entries := []zipEntry{{Name: dumpFileName(opts.Format), Source: dumpPath, Mode: 0o644}}
	files := 0
	if !opts.NoFilestore && opts.Stack != "" {
		stack, err := d.Layout.Stack(opts.Stack)
		if err != nil {
			return DBResult{}, err
		}
		filestoreRoot := filepath.Join(stack.DataDir, "filestore", opts.Database)
		files, err = collectDir(filestoreRoot, "filestore/"+opts.Database, &entries)
		if err != nil {
			return DBResult{}, err
		}
		if files == 0 && d.UI != nil {
			d.UI.Warn("filestore %s not found; backup contains only the database", filestoreRoot)
		}
	}
	manifest := Manifest{
		Kind:           "db",
		Creator:        "soit",
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
		Database:       opts.Database,
		Stack:          opts.Stack,
		DumpFormat:     opts.Format,
		DumpFile:       dumpFileName(opts.Format),
		Filestore:      !opts.NoFilestore,
		FilestoreFiles: files,
		Files:          files + 1,
		Root:           d.Layout.Root,
	}
	checksum, err := writeZip(output, entries, manifest)
	if err != nil {
		return DBResult{}, err
	}
	res.Checksum = checksum
	res.Files = files
	return res, nil
}

func BackupFiles(ctx context.Context, d Deps, opts FileOptions) (FileResult, error) {
	_ = ctx
	if opts.Kind == "" {
		opts.Kind = "infra"
	}
	if opts.Kind != "infra" && opts.Kind != "stack" && opts.Kind != "soit" {
		return FileResult{}, fmt.Errorf("invalid backup kind %q (infra|stack|soit)", opts.Kind)
	}
	stacks := opts.Stacks
	if opts.Kind == "soit" && len(stacks) == 0 {
		names, err := d.Layout.StackNames()
		if err != nil {
			return FileResult{}, err
		}
		stacks = names
	}
	if opts.Kind == "stack" && len(stacks) == 0 {
		return FileResult{}, fmt.Errorf("no stacks selected")
	}
	for _, name := range stacks {
		if err := naming.StackName(name); err != nil {
			return FileResult{}, err
		}
		if _, err := d.Layout.Stack(name); err != nil {
			return FileResult{}, err
		}
	}
	outputDir := opts.OutputDir
	if outputDir == "" {
		outputDir = d.Layout.BackupDir
	} else {
		outputDir = resolveUnderRoot(d.Layout.Root, outputDir)
	}
	prefix := opts.Kind
	if opts.Kind == "stack" && len(stacks) == 1 {
		prefix = "stack-" + stacks[0]
	}
	output := filepath.Join(outputDir, prefix+"-"+nowName()+".zip")
	res := FileResult{Output: output, Kind: opts.Kind, Stacks: stacks}
	var entries []zipEntry
	addFiles := func(root, zipRoot string) error {
		n, err := collectDir(root, zipRoot, &entries)
		if err != nil {
			return err
		}
		res.Files += n
		return nil
	}
	addFile := func(path, zipName string) error {
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		entries = append(entries, zipEntry{Name: zipName, Source: path, Mode: info.Mode().Perm()})
		res.Files++
		return nil
	}
	if opts.Kind == "infra" || opts.Kind == "soit" {
		if err := addFile(d.Layout.InfraCompose, "docker-compose.infra.yml"); err != nil {
			return FileResult{}, err
		}
		if !opts.NoSecrets {
			if err := addFile(d.Layout.EnvFile, ".env"); err != nil {
				return FileResult{}, err
			}
			if err := addFiles(d.Layout.CertbotConfDir, "certbot/conf"); err != nil {
				return FileResult{}, err
			}
		} else {
			if err := addFile(filepath.Join(d.Layout.CertbotConfDir, "options-ssl-nginx.conf"), "certbot/conf/options-ssl-nginx.conf"); err != nil {
				return FileResult{}, err
			}
			if err := addFile(filepath.Join(d.Layout.CertbotConfDir, "ssl-dhparams.pem"), "certbot/conf/ssl-dhparams.pem"); err != nil {
				return FileResult{}, err
			}
		}
		if err := addFiles(d.Layout.NginxConfDir, "nginx/conf.d"); err != nil {
			return FileResult{}, err
		}
		if err := addFiles(filepath.Join(d.Layout.CertbotWWWDir, ".well-known", "acme-challenge"), "certbot/www/.well-known/acme-challenge"); err != nil {
			return FileResult{}, err
		}
		if err := addFile(d.Layout.StackOrderFile(), "stacks/.order"); err != nil {
			return FileResult{}, err
		}
	}
	if opts.Kind == "stack" || opts.Kind == "soit" {
		for _, name := range stacks {
			stack, err := d.Layout.Stack(name)
			if err != nil {
				return FileResult{}, err
			}
			prefix := "stacks/" + name
			if err := addFile(stack.ComposeFile, prefix+"/docker-compose.yml"); err != nil {
				return FileResult{}, err
			}
			if err := addFile(stack.ConfFile, prefix+"/odoo.conf"); err != nil {
				return FileResult{}, err
			}
			if err := addFiles(stack.AddonsDir, prefix+"/addons"); err != nil {
				return FileResult{}, err
			}
			if opts.IncludeData {
				if err := addFiles(stack.DataDir, prefix+"/data"); err != nil {
					return FileResult{}, err
				}
			}
		}
	}
	if res.Files == 0 {
		return FileResult{}, fmt.Errorf("nothing to back up")
	}
	if d.DryRun {
		return res, nil
	}
	manifest := Manifest{
		Kind:           opts.Kind,
		Creator:        "soit",
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
		Files:          res.Files,
		Root:           d.Layout.Root,
		Stacks:         stacks,
		IncludeSecrets: !opts.NoSecrets,
		IncludeData:    opts.IncludeData,
	}
	checksum, err := writeZip(output, entries, manifest)
	if err != nil {
		return FileResult{}, err
	}
	res.Checksum = checksum
	return res, nil
}

func collectDir(root, zipRoot string, entries *[]zipEntry) (int, error) {
	if root == "" || zipRoot == "" {
		return 0, nil
	}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		*entries = append(*entries, zipEntry{Name: zipRoot, Source: root, Mode: info.Mode().Perm()})
		return 1, nil
	}
	count := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		*entries = append(*entries, zipEntry{Name: filepath.ToSlash(filepath.Join(zipRoot, rel)), Source: path, Mode: info.Mode().Perm()})
		count++
		return nil
	})
	return count, err
}

func writeZip(output string, entries []zipEntry, manifest Manifest) (string, error) {
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	manifestBytes = append(manifestBytes, '\n')
	entries = append(entries, zipEntry{Name: "META-INF/soit.json", Content: manifestBytes, Mode: 0o644})
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	for _, entry := range entries {
		if err := writeZipEntry(zw, entry); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(output)
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(output)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(output)
		return "", err
	}
	checksum, err := sha256File(output)
	if err != nil {
		return "", err
	}
	checksumPath := output + ".sha256"
	checksumContent := checksum + "  " + filepath.Base(output) + "\n"
	if err := os.WriteFile(checksumPath, []byte(checksumContent), 0o644); err != nil {
		return "", err
	}
	return checksum, nil
}

func writeZipEntry(zw *zip.Writer, entry zipEntry) error {
	var header *zip.FileHeader
	var src io.ReadCloser
	if entry.Source != "" {
		info, err := os.Stat(entry.Source)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		header, err = zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = entry.Name
		header.Method = zip.Deflate
		src, err = os.Open(entry.Source)
		if err != nil {
			return err
		}
		defer src.Close()
	} else {
		header = &zip.FileHeader{Name: entry.Name, Method: zip.Deflate, Modified: time.Now()}
		if entry.Mode != 0 {
			header.SetMode(entry.Mode)
		}
	}
	w, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	if entry.Source != "" {
		_, err = io.Copy(w, src)
		return err
	}
	_, err = w.Write(entry.Content)
	return err
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
