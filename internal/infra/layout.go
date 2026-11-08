// Package infra locates the infrastructure root and its compose projects.
package infra

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ydrsoluciones/soit/internal/naming"
)

const (
	InfraComposeName = "docker-compose.infra.yml"
	StacksDirName    = "stacks"
	StateDirName     = ".soit"
)

var ErrNotFound = errors.New("infrastructure root not found")

type Layout struct {
	Root           string
	EnvFile        string
	InfraCompose   string
	StacksDir      string
	NginxDir       string
	NginxConfDir   string
	DisabledDir    string
	HTPasswdFile   string
	CertbotDir     string
	CertbotConfDir string
	CertbotWWWDir  string
	CertbotLiveDir string
	StateDir       string
	BackupDir      string
	TmpDir         string
	LogsDir        string
	SecretsDir     string
}

// Discover resolves the infrastructure root. Precedence:
//  1. explicit (--root)
//  2. SOIT_ROOT
//  3. walk up from the working directory, also checking an odoo-infra/ child
func Discover(explicit string) (Layout, error) {
	root := explicit
	if root == "" {
		root = os.Getenv("SOIT_ROOT")
	}
	if root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			return Layout{}, err
		}
		if !fileExists(filepath.Join(abs, InfraComposeName)) {
			return Layout{}, fmt.Errorf("%s does not contain %s", abs, InfraComposeName)
		}
		return newLayout(abs), nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return Layout{}, err
	}
	if found, ok := findRoot(cwd); ok {
		return newLayout(found), nil
	}
	return Layout{}, fmt.Errorf("%w: run from the odoo-infra directory or pass --root", ErrNotFound)
}

func findRoot(start string) (string, bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false
	}
	for {
		if fileExists(filepath.Join(dir, InfraComposeName)) {
			return dir, true
		}
		child := filepath.Join(dir, "odoo-infra")
		if fileExists(filepath.Join(child, InfraComposeName)) {
			return child, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func newLayout(root string) Layout {
	state := filepath.Join(root, StateDirName)
	nginxDir := filepath.Join(root, "nginx")
	confDir := filepath.Join(nginxDir, "conf.d")
	certbot := filepath.Join(root, "certbot")
	return Layout{
		Root:           root,
		EnvFile:        filepath.Join(root, ".env"),
		InfraCompose:   filepath.Join(root, InfraComposeName),
		StacksDir:      filepath.Join(root, StacksDirName),
		NginxDir:       nginxDir,
		NginxConfDir:   confDir,
		DisabledDir:    filepath.Join(confDir, ".disabled"),
		HTPasswdFile:   filepath.Join(confDir, ".htpasswd"),
		CertbotDir:     certbot,
		CertbotConfDir: filepath.Join(certbot, "conf"),
		CertbotWWWDir:  filepath.Join(certbot, "www"),
		CertbotLiveDir: filepath.Join(certbot, "conf", "live"),
		StateDir:       state,
		BackupDir:      filepath.Join(state, "backups"),
		TmpDir:         filepath.Join(state, "tmp"),
		LogsDir:        filepath.Join(state, "logs"),
		SecretsDir:     filepath.Join(state, "secrets"),
	}
}

// LayoutFor returns the layout for root without requiring it to be
// initialized. It is used by 'soit infra init' to bootstrap a new tree.
func LayoutFor(root string) (Layout, error) {
	if root == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Layout{}, err
	}
	return newLayout(abs), nil
}

// EnsureStateDirs creates the tool state directories (0700) if needed.
func (l Layout) EnsureStateDirs() error {
	for _, dir := range []string{l.StateDir, l.BackupDir, l.TmpDir, l.LogsDir, l.SecretsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// EnsureInfraDirs creates the minimal directories for a new infrastructure.
func (l Layout) EnsureInfraDirs() error {
	dirs := []string{
		l.Root,
		l.StacksDir,
		l.NginxDir,
		l.NginxConfDir,
		l.DisabledDir,
		l.CertbotDir,
		l.CertbotConfDir,
		l.CertbotWWWDir,
		filepath.Join(l.CertbotWWWDir, ".well-known", "acme-challenge"),
		filepath.Join(l.Root, "dbs"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return l.EnsureStateDirs()
}

type Stack struct {
	Name        string
	Dir         string
	ComposeFile string
	ConfFile    string
	DataDir     string
	AddonsDir   string
}

func (s Stack) Database() string {
	conf, err := os.ReadFile(s.ConfFile)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(conf), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "db_name") {
			if _, v, ok := strings.Cut(line, "="); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// StackOrderFile returns the optional file that defines the default
// startup order for stacks. One stack name per line; comments (#) and blank
// lines are ignored. Stacks not listed keep name order after the listed ones.
func (l Layout) StackOrderFile() string {
	return filepath.Join(l.StacksDir, ".order")
}

// ReadStackOrder returns the names from the order file, in file order.
// It returns nil when the file does not exist.
func (l Layout) ReadStackOrder() ([]string, error) {
	content, err := os.ReadFile(l.StackOrderFile())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var order []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := naming.StackName(line); err != nil {
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		order = append(order, line)
	}
	return order, nil
}

// Stacks lists stacks in startup order: the order file first, then any
// remaining stacks by name.
func (l Layout) Stacks() ([]Stack, error) {
	entries, err := os.ReadDir(l.StacksDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var stacks []Stack
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		stack, err := l.Stack(e.Name())
		if err != nil {
			continue
		}
		if !fileExists(stack.ComposeFile) {
			continue
		}
		stacks = append(stacks, stack)
	}
	sort.Slice(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
	order, err := l.ReadStackOrder()
	if err != nil || len(order) == 0 {
		return stacks, nil
	}
	byName := make(map[string]Stack, len(stacks))
	for _, s := range stacks {
		byName[s.Name] = s
	}
	used := make(map[string]bool, len(order))
	ordered := make([]Stack, 0, len(stacks))
	for _, name := range order {
		if s, ok := byName[name]; ok {
			ordered = append(ordered, s)
			used[name] = true
		}
	}
	for _, s := range stacks {
		if !used[s.Name] {
			ordered = append(ordered, s)
		}
	}
	return ordered, nil
}

func (l Layout) Stack(name string) (Stack, error) {
	if err := naming.StackName(name); err != nil {
		return Stack{}, err
	}
	dir := filepath.Join(l.StacksDir, name)
	if !dirExists(dir) {
		return Stack{}, fmt.Errorf("stack %q not found in %s", name, l.StacksDir)
	}
	return Stack{
		Name:        name,
		Dir:         dir,
		ComposeFile: filepath.Join(dir, "docker-compose.yml"),
		ConfFile:    filepath.Join(dir, "odoo.conf"),
		DataDir:     filepath.Join(dir, "data"),
		AddonsDir:   filepath.Join(dir, "addons"),
	}, nil
}

func (l Layout) StackNames() ([]string, error) {
	stacks, err := l.Stacks()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(stacks))
	for i, s := range stacks {
		names[i] = s.Name
	}
	return names, nil
}

// CertificateDir returns the live directory for a certificate name.
func (l Layout) CertificateDir(name string) string {
	return filepath.Join(l.CertbotLiveDir, name)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
