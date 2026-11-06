// Package service exposes non-Odoo backends behind nginx with TLS.
package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/ydrsoluciones/soit/internal/certs"
	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/dns"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/nginx"
	"github.com/ydrsoluciones/soit/internal/templates"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type Deps struct {
	Cfg    *config.Config
	Layout infra.Layout
	UI     *ui.UI
	Writer *fileutil.Writer
	Infra  *compose.Client
	Nginx  *nginx.Manager
	Certs  *certs.Manager
	DNS    *dns.Verifier
	DryRun bool
	Force  bool
}

type ExposeOptions struct {
	Domain           string
	Backend          string
	WebSocket        string
	Email            string
	CertName         string
	SharedCert       string
	AuthBasic        bool
	AuthUser         string
	AuthPassword     string
	SkipDNS          bool
	AllowDNSMismatch bool
	SkipChallenge    bool
	Force            bool
}

type Result struct {
	Domain            string `json:"domain"`
	URL               string `json:"url"`
	Backend           string `json:"backend"`
	WebSocket         string `json:"websocket,omitempty"`
	CertName          string `json:"cert_name"`
	Conf              string `json:"conf"`
	IssuedCert        bool   `json:"issued_cert"`
	Changed           bool   `json:"changed"`
	AuthUser          string `json:"auth_user,omitempty"`
	GeneratedPassword string `json:"generated_password,omitempty"`
}

// Expose converges a generic TLS site, reusing certificates whenever possible.
func Expose(ctx context.Context, d Deps, opts ExposeOptions) (Result, error) {
	if err := naming.Domain(opts.Domain); err != nil {
		return Result{}, err
	}
	host, port, err := naming.Backend(opts.Backend)
	if err != nil {
		return Result{}, err
	}
	var wsHost string
	var wsPort int
	if opts.WebSocket != "" {
		wsHost, wsPort, err = naming.Backend(opts.WebSocket)
		if err != nil {
			return Result{}, err
		}
	}
	certName := opts.CertName
	if certName == "" {
		certName = opts.Domain
	}
	if opts.SharedCert != "" {
		certName = opts.SharedCert
	}
	if err := naming.Domain(certName); err != nil {
		return Result{}, fmt.Errorf("invalid certificate name: %w", err)
	}
	res := Result{
		Domain:    opts.Domain,
		URL:       "https://" + opts.Domain,
		Backend:   opts.Backend,
		WebSocket: opts.WebSocket,
		CertName:  certName,
		Conf:      d.Nginx.ConfPath(opts.Domain),
	}

	if !opts.SkipDNS {
		if err := checkDNS(ctx, d, opts.Domain, opts.AllowDNSMismatch); err != nil {
			return res, err
		}
	}
	if _, err := os.Stat(d.Nginx.DisabledPath(opts.Domain)); err == nil {
		return res, fmt.Errorf("%s is disabled (%s); run 'soit service enable %s' or remove the disabled copy first",
			opts.Domain, d.Nginx.DisabledPath(opts.Domain), opts.Domain)
	}
	if !d.DryRun {
		if err := d.Nginx.EnsureRunning(ctx); err != nil {
			return res, err
		}
	}

	effectiveCert, issued, err := ensureCertificate(ctx, d, opts, certName)
	if err != nil {
		return res, err
	}
	res.CertName = effectiveCert
	res.IssuedCert = issued

	auth := opts.AuthBasic
	if auth {
		user := opts.AuthUser
		if user == "" {
			user = "admin"
		}
		password, err := ensureHTPasswd(ctx, d, user, opts.AuthPassword)
		if err != nil {
			return res, err
		}
		res.AuthUser = user
		res.GeneratedPassword = password
	}

	confBytes, err := templates.Render("nginx-service-tls", templates.NginxServiceData{
		Domain:        opts.Domain,
		CertName:      effectiveCert,
		BackendHost:   host,
		BackendPort:   port,
		WebSocketHost: wsHost,
		WebSocketPort: wsPort,
		BasicAuth:     auth,
		HTPasswdPath:  "/etc/nginx/conf.d/" + filepath.Base(d.Layout.HTPasswdFile),
	})
	if err != nil {
		return res, err
	}
	write, err := d.Nginx.Apply(ctx, opts.Domain, confBytes, opts.Force)
	if err != nil {
		return res, err
	}
	if write.Changed && d.DryRun {
		d.UI.Plan("+", "write %s", res.Conf)
	}
	res.Changed = write.Changed
	return res, nil
}

// ensureCertificate returns the certificate name to use and whether a new
// certificate was requested.
func ensureCertificate(ctx context.Context, d Deps, opts ExposeOptions, certName string) (string, bool, error) {
	if opts.SharedCert != "" {
		cert, err := d.Certs.Load(certName)
		if err != nil {
			return "", false, fmt.Errorf("shared certificate %q not found: %w", certName, err)
		}
		if !cert.Covers(opts.Domain) {
			return "", false, fmt.Errorf("shared certificate %q does not cover %s (domains: %s)", certName, opts.Domain, strings.Join(cert.Domains, ", "))
		}
		d.UI.Info("reusing shared certificate %s (%d days left)", certName, cert.DaysLeft)
		return certName, false, nil
	}

	// An explicit --cert-name is authoritative. Otherwise reuse any
	// certificate that covers the domain, including a shared one.
	if opts.CertName != "" {
		cert, err := d.Certs.Load(certName)
		if err == nil && cert.Covers(opts.Domain) && !opts.Force {
			if !cert.ExpiresWithin(certs.RenewalWindow, time.Now()) {
				d.UI.Info("reusing certificate %s (%d days left)", certName, cert.DaysLeft)
				return certName, false, nil
			}
			if d.DryRun {
				d.UI.Plan("+", "renew certificate %s for %s", certName, opts.Domain)
				return certName, false, nil
			}
			httpRes, err := bootstrapHTTP(ctx, d, opts)
			if err != nil {
				return "", false, err
			}
			if err := d.Certs.Renew(ctx, certName, false, false); err != nil {
				_ = d.Nginx.Rollback(ctx, httpRes)
				return "", false, err
			}
			d.UI.Success("certificate %s renewed", certName)
			return certName, true, nil
		}
		force := opts.Force || (err == nil && !cert.Covers(opts.Domain))
		return issueServiceCertificate(ctx, d, opts, certName, force)
	}

	if cert, err := certs.Find(d.Certs.LiveDir, opts.Domain); err == nil && cert.Covers(opts.Domain) && !opts.Force {
		if !cert.ExpiresWithin(certs.RenewalWindow, time.Now()) {
			d.UI.Info("reusing certificate %s (%d days left)", cert.Name, cert.DaysLeft)
			return cert.Name, false, nil
		}
		// Renew by name so every SAN of a shared certificate is kept.
		if d.DryRun {
			d.UI.Plan("+", "renew certificate %s for %s", cert.Name, opts.Domain)
			return cert.Name, false, nil
		}
		httpRes, err := bootstrapHTTP(ctx, d, opts)
		if err != nil {
			return "", false, err
		}
		if err := d.Certs.Renew(ctx, cert.Name, false, false); err != nil {
			_ = d.Nginx.Rollback(ctx, httpRes)
			return "", false, err
		}
		d.UI.Success("certificate %s renewed", cert.Name)
		return cert.Name, true, nil
	}
	return issueServiceCertificate(ctx, d, opts, certName, opts.Force)
}

func issueServiceCertificate(ctx context.Context, d Deps, opts ExposeOptions, certName string, force bool) (string, bool, error) {
	if d.DryRun {
		d.UI.Plan("+", "request certificate %s for %s", certName, opts.Domain)
		return certName, false, nil
	}
	httpRes, err := bootstrapHTTP(ctx, d, opts)
	if err != nil {
		return "", false, err
	}
	outcome, err := d.Certs.Ensure(ctx, certs.IssueOptions{
		Domain:   opts.Domain,
		Email:    opts.Email,
		CertName: certName,
		Force:    force,
	})
	if err != nil {
		_ = d.Nginx.Rollback(ctx, httpRes)
		return "", false, err
	}
	if outcome.Skipped {
		d.UI.Info("certificate reused: %s", outcome.Message)
	}
	return outcome.CertName, !outcome.Skipped, nil
}

func bootstrapHTTP(ctx context.Context, d Deps, opts ExposeOptions) (fileutil.Result, error) {
	httpConf, err := templates.Render("nginx-http", templates.NginxHTTPData{Domain: opts.Domain})
	if err != nil {
		return fileutil.Result{}, err
	}
	res, err := d.Nginx.Apply(ctx, opts.Domain, httpConf, opts.Force)
	if err != nil {
		return res, err
	}
	if !opts.SkipChallenge {
		if err := d.Certs.Challenge(ctx, opts.Domain, 80, 15*time.Second); err != nil {
			_ = d.Nginx.Rollback(ctx, res)
			return res, err
		}
		d.UI.Success("HTTP-01 challenge reachable")
	}
	return res, nil
}

func checkDNS(ctx context.Context, d Deps, domain string, allowMismatch bool) error {
	expected := d.Cfg.PublicIP
	if expected == "" {
		ip, err := d.DNS.PublicIP(ctx)
		if err != nil {
			if allowMismatch {
				d.UI.Warn("%v", err)
				return nil
			}
			return err
		}
		expected = ip
	}
	check, err := d.DNS.Check(ctx, domain, expected)
	d.UI.Info("DNS %s -> %s (server %s)", domain, strings.Join(check.Resolved, ", "), expected)
	if err != nil {
		if allowMismatch {
			d.UI.Warn("%v", err)
			return nil
		}
		return err
	}
	d.UI.Success("DNS points to this server")
	return nil
}

// ensureHTPasswd creates or updates an htpasswd entry. It returns a password
// only when one was generated and actually stored.
func ensureHTPasswd(_ context.Context, d Deps, user, password string) (string, error) {
	path := d.Layout.HTPasswdFile
	existingHash, found := lookupHTPasswd(path, user)
	if found && !d.Force {
		if password == "" {
			d.UI.Info("reusing existing basic auth entry for %q (use --auth-password to rotate)", user)
			return "", nil
		}
		if bcrypt.CompareHashAndPassword([]byte(existingHash), []byte(password)) == nil {
			d.UI.Info("basic auth entry for %q already matches", user)
			return "", nil
		}
	}
	generated := ""
	if password == "" {
		if d.Writer.DryRun {
			d.UI.Plan("+", "generate a password and update %s for user %q", path, user)
			return "", nil
		}
		generatedPassword, err := randomPassword(20)
		if err != nil {
			return "", err
		}
		password = generatedPassword
		generated = generatedPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	lines := map[string]string{}
	if raw, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || !strings.Contains(line, ":") {
				continue
			}
			u, h, _ := strings.Cut(line, ":")
			lines[u] = h
		}
	}
	lines[user] = string(hash)
	keys := make([]string, 0, len(lines))
	for k := range lines {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&buf, "%s:%s\n", k, lines[k])
	}
	res, err := d.Writer.Ensure(path, []byte(buf.String()), fileutil.Options{Mode: 0o644})
	if err != nil {
		return "", err
	}
	if res.Changed {
		if d.Writer.DryRun {
			d.UI.Plan("+", "write %s (%d users)", path, len(keys))
		} else {
			d.UI.Success("basic auth configured for user %q", user)
		}
	}
	if d.Writer.DryRun {
		return "", nil
	}
	return generated, nil
}

// lookupHTPasswd returns the stored hash for user, if any.
func lookupHTPasswd(path, user string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		u, h, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(u) == user {
			return strings.TrimSpace(h), true
		}
	}
	return "", false
}

func randomPassword(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := base64.RawURLEncoding.EncodeToString(buf)
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

type Site struct {
	Domain   string `json:"domain"`
	Backend  string `json:"backend,omitempty"`
	CertName string `json:"cert_name,omitempty"`
	Enabled  bool   `json:"enabled"`
	Managed  bool   `json:"managed"`
}

var (
	backendRe = regexp.MustCompile(`set \$(?:svc_|odoo_)?backend "([^"]+)"`)
	certRe    = regexp.MustCompile(`ssl_certificate\s+/etc/letsencrypt/live/([^/]+)/`)
)

// List enumerates nginx sites, including disabled ones.
func List(l infra.Layout) ([]Site, error) {
	var sites []Site
	collect := func(dir string, enabled bool) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".conf") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if !strings.Contains(string(raw), "server_name") {
				continue
			}
			site := Site{
				Domain:  strings.TrimSuffix(e.Name(), ".conf"),
				Enabled: enabled,
				Managed: strings.Contains(string(raw), nginx.Marker),
			}
			if m := backendRe.FindSubmatch(raw); m != nil {
				site.Backend = string(m[1])
			}
			if m := certRe.FindSubmatch(raw); m != nil {
				site.CertName = string(m[1])
			}
			sites = append(sites, site)
		}
		return nil
	}
	if err := collect(l.NginxConfDir, true); err != nil {
		return nil, err
	}
	if err := collect(l.DisabledDir, false); err != nil {
		return nil, err
	}
	sort.Slice(sites, func(i, j int) bool {
		if sites[i].Domain == sites[j].Domain {
			return sites[i].Enabled
		}
		return sites[i].Domain < sites[j].Domain
	})
	return sites, nil
}

func Remove(ctx context.Context, d Deps, domain string) (bool, error) {
	return d.Nginx.Remove(ctx, domain)
}

func Disable(ctx context.Context, d Deps, domain string) (bool, error) {
	return d.Nginx.Disable(ctx, domain)
}

func Enable(ctx context.Context, d Deps, domain string) (bool, error) {
	return d.Nginx.Enable(ctx, domain)
}
