package certs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/templates"
	"github.com/ydrsoluciones/soit/internal/ui"
)

const CertbotService = "certbot"

type Manager struct {
	Compose *compose.Client
	LiveDir string
	WWWDir  string
	UI      *ui.UI
	Now     func() time.Time
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) Load(name string) (*Cert, error) {
	return Load(m.LiveDir, name)
}

func (m *Manager) List() ([]*Cert, error) {
	return List(m.LiveDir)
}

type IssueOptions struct {
	Domain   string
	Email    string
	CertName string
	Staging  bool
	Force    bool
	DryRun   bool
}

type Outcome struct {
	Skipped  bool   `json:"skipped"`
	CertName string `json:"cert_name"`
	Domain   string `json:"domain"`
	Message  string `json:"message"`
	Cert     *Cert  `json:"cert,omitempty"`
}

// Ensure issues a certificate only when it is missing, does not cover the
// domain, is close to expiry or Force is set.
func (m *Manager) Ensure(ctx context.Context, opts IssueOptions) (Outcome, error) {
	if err := naming.Domain(opts.Domain); err != nil {
		return Outcome{}, err
	}
	if opts.CertName == "" {
		opts.CertName = opts.Domain
	}
	if err := naming.Domain(opts.CertName); err != nil {
		return Outcome{}, fmt.Errorf("invalid --cert-name: %w", err)
	}
	out := Outcome{Domain: opts.Domain, CertName: opts.CertName}

	existing, err := m.Load(opts.CertName)
	if err == nil && !opts.Force {
		if !existing.Covers(opts.Domain) {
			return out, fmt.Errorf("certificate %q does not cover %s (use --force to reissue or choose another --cert-name)", opts.CertName, opts.Domain)
		}
		if !existing.ExpiresWithin(RenewalWindow, m.now()) {
			out.Skipped = true
			out.Cert = existing
			out.Message = fmt.Sprintf("certificate is valid for %d more days", existing.DaysLeft)
			return out, nil
		}
	}

	if opts.DryRun {
		out.Message = "would request a certificate"
		return out, nil
	}
	if opts.Email == "" {
		return out, fmt.Errorf("an ACME email is required (set ACME_EMAIL in .env or pass --email)")
	}
	if err := naming.Email(opts.Email); err != nil {
		return out, err
	}
	if err := m.issue(ctx, opts); err != nil {
		return out, err
	}
	cert, err := m.Load(opts.CertName)
	if err != nil {
		return out, fmt.Errorf("certbot reported success but %s is not readable: %w", opts.CertName, err)
	}
	out.Cert = cert
	out.Message = "certificate issued"
	return out, nil
}

func (m *Manager) issue(ctx context.Context, opts IssueOptions) error {
	args := []string{
		"certonly", "--webroot", "-w", "/var/www/certbot",
		"-d", opts.Domain,
		"--cert-name", opts.CertName,
		"--email", opts.Email,
		"--agree-tos", "--no-eff-email", "--non-interactive",
	}
	if opts.Staging {
		args = append(args, "--staging")
	}
	if opts.Force {
		args = append(args, "--force-renewal")
	}
	return m.Compose.Run(ctx, CertbotService, true, "", nil, args...)
}

// Renew renews certificates that are due. With dryRun certbot simulates the
// renewal without consuming rate limits.
func (m *Manager) Renew(ctx context.Context, certName string, force, dryRun bool) error {
	args := []string{"renew", "--webroot", "-w", "/var/www/certbot", "--non-interactive"}
	if certName != "" {
		if err := naming.Domain(certName); err != nil {
			return err
		}
		args = append(args, "--cert-name", certName)
	}
	if force {
		args = append(args, "--force-renewal")
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	return m.Compose.Run(ctx, CertbotService, true, "", nil, args...)
}

const challengeBody = "BOOTSTRAP-OK"

// Challenge probes the HTTP-01 path through the public domain. It always
// removes the temporary token, including on failure.
func (m *Manager) Challenge(ctx context.Context, domain string, port int, timeout time.Duration) error {
	if err := naming.Domain(domain); err != nil {
		return err
	}
	if port == 0 {
		port = 80
	}
	tokenBytes := make([]byte, 12)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}
	token := "soit-" + hex.EncodeToString(tokenBytes)
	dir := filepath.Join(m.WWWDir, ".well-known", "acme-challenge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(m.WWWDir, ".well-known"), 0o755)
	_ = os.Chmod(dir, 0o755)
	path := filepath.Join(dir, token)
	if err := os.WriteFile(path, []byte(challengeBody), 0o644); err != nil {
		return err
	}
	defer os.Remove(path)

	host := domain
	if port != 80 {
		host = fmt.Sprintf("%s:%d", domain, port)
	}
	url := fmt.Sprintf("http://%s/.well-known/acme-challenge/%s", host, token)
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("HTTP-01 challenge failed for %s: %w (check DNS and that port 80 reaches the nginx container)", domain, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(challengeBody)) {
		return fmt.Errorf("HTTP-01 challenge failed for %s: status=%d body=%q (check DNS A record and port 80)", domain, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

type reloadState struct {
	LastReload time.Time `json:"last_reload"`
	MaxModTime time.Time `json:"max_mod_time"`
}

// ReloadIfChanged reloads nginx only when a certificate file is newer than the
// last recorded reload. Safe to run from a timer every few minutes.
func (m *Manager) ReloadIfChanged(ctx context.Context, statePath string, reload func(context.Context) error) (bool, error) {
	maxMod, err := MaxModTime(m.LiveDir)
	if err != nil {
		return false, err
	}
	if maxMod.IsZero() {
		return false, nil
	}
	var state reloadState
	if raw, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	if !state.MaxModTime.IsZero() && !maxMod.After(state.MaxModTime) {
		return false, nil
	}
	if err := reload(ctx); err != nil {
		return false, err
	}
	state = reloadState{LastReload: m.now().UTC(), MaxModTime: maxMod.UTC()}
	raw, _ := json.MarshalIndent(state, "", "  ")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		return true, err
	}
	if err := os.WriteFile(statePath, append(raw, '\n'), 0o600); err != nil {
		return true, err
	}
	return true, nil
}

// InstallTimer writes (or updates) a cron.d entry that calls soit periodically.
func InstallTimer(cronPath, binary, root, logPath string, everyMinutes int, dryRun bool) (bool, error) {
	if everyMinutes <= 0 || everyMinutes > 60 {
		return false, fmt.Errorf("--every-minutes must be between 1 and 60")
	}
	content, err := templates.Render("cert-reload.cron", templates.CronData{
		Binary:       binary,
		Root:         root,
		LogPath:      logPath,
		EveryMinutes: everyMinutes,
	})
	if err != nil {
		return false, err
	}
	current, readErr := os.ReadFile(cronPath)
	if readErr == nil && bytes.Equal(current, content) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(cronPath), 0o755); err != nil {
		return true, err
	}
	f, err := os.OpenFile(cronPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return true, fmt.Errorf("cannot write %s: %w (run with sudo or use --print-cron)", cronPath, err)
	}
	defer f.Close()
	if _, err := f.Write(content); err != nil {
		return true, err
	}
	return true, f.Chmod(0o644)
}

// RemoveTimer deletes the cron entry idempotently.
func RemoveTimer(cronPath string, dryRun bool) (bool, error) {
	if _, err := os.Stat(cronPath); os.IsNotExist(err) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	if err := os.Remove(cronPath); err != nil {
		return true, fmt.Errorf("cannot remove %s: %w (run with sudo)", cronPath, err)
	}
	return true, nil
}
