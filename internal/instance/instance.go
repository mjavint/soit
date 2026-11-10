// Package instance orchestrates the full lifecycle of an Odoo instance:
// DNS, stack, database, TLS and health.
package instance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ydrsoluciones/soit/internal/certs"
	"github.com/ydrsoluciones/soit/internal/compose"
	"github.com/ydrsoluciones/soit/internal/config"
	"github.com/ydrsoluciones/soit/internal/database"
	"github.com/ydrsoluciones/soit/internal/dns"
	"github.com/ydrsoluciones/soit/internal/filestore"
	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/naming"
	"github.com/ydrsoluciones/soit/internal/nginx"
	"github.com/ydrsoluciones/soit/internal/odoo"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/templates"
	"github.com/ydrsoluciones/soit/internal/ui"
)

type Deps struct {
	Cfg          *config.Config
	Layout       infra.Layout
	UI           *ui.UI
	Writer       *fileutil.Writer
	Infra        *compose.Client
	StackCompose func(infra.Stack) *compose.Client
	Nginx        *nginx.Manager
	Certs        *certs.Manager
	DB           *database.Client
	DNS          *dns.Verifier
	Runner       runner.Runner
	DryRun       bool
	Yes          bool
	Force        bool
}

type CreateOptions struct {
	Domain string
	// OdooVersion is the Docker image tag (e.g. "17.0") for this instance.
	// It is a per-instance argument (--odoo-version), never read from the
	// infra .env, so different stacks can run different Odoo releases.
	OdooVersion      string
	Email            string
	StackName        string
	Database         string
	SkipDNS          bool
	AllowDNSMismatch bool
	SkipTLS          bool
	SkipChallenge    bool
	SkipInit         bool
	InstallTimer     bool
	TimerEvery       int
	AdminPasswd      string
	Workers          int
	WaitTimeout      time.Duration
	Force            bool
}

const (
	// odooLogfile keeps Odoo logs on stdout so `docker compose logs` and
	// `soit stack logs` show them. The old template wrote to a file inside
	// the container, which was lost when the container was recreated.
	odooLogfile = "/dev/stdout"
	// legacyOdooLogfile is migrated automatically for managed stacks.
	legacyOdooLogfile = "/var/log/odoo/odoo.log"
)

type Result struct {
	Domain        string `json:"domain"`
	URL           string `json:"url"`
	OdooVersion   string `json:"odoo_version"`
	Stack         string `json:"stack"`
	Database      string `json:"database"`
	CertName      string `json:"cert_name"`
	CreatedStack  bool   `json:"created_stack"`
	CreatedDB     bool   `json:"created_db"`
	IssuedCert    bool   `json:"issued_cert"`
	InitializedDB bool   `json:"initialized_db"`
	ReloadedNginx bool   `json:"reloaded_nginx"`
	Health        string `json:"health"`
	AdminSecret   string `json:"admin_secret,omitempty"`
	DryRun        bool   `json:"dry_run"`
}

// Create converges an instance. Every step is safe to re-run.
func Create(ctx context.Context, d Deps, opts CreateOptions) (Result, error) {
	if err := naming.Domain(opts.Domain); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(opts.OdooVersion) == "" {
		return Result{}, errors.New("--odoo-version is required (e.g. --odoo-version 17.0); the version is a per-instance argument, not an infra .env value")
	}
	opts.OdooVersion = strings.TrimSpace(opts.OdooVersion)
	stackName := opts.StackName
	if stackName == "" {
		stackName = naming.Subdomain(opts.Domain)
	}
	if err := naming.StackName(stackName); err != nil {
		return Result{}, err
	}
	dbName := opts.Database
	if dbName == "" {
		dbName = stackName
	}
	if err := naming.DBName(dbName); err != nil {
		return Result{}, err
	}
	email := opts.Email
	if email == "" {
		email = d.Cfg.ACMEEmail
	}
	certName := opts.Domain
	workers := opts.Workers
	if workers <= 0 {
		workers = 4
	}
	waitTimeout := opts.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = 180 * time.Second
	}

	scheme := "https"
	if opts.SkipTLS {
		scheme = "http"
	}
	res := Result{Domain: opts.Domain, URL: scheme + "://" + opts.Domain, OdooVersion: opts.OdooVersion, Stack: stackName, Database: dbName, CertName: certName, DryRun: d.DryRun}
	if opts.SkipTLS {
		res.CertName = ""
	}

	// 1. DNS (fail fast, skippable for staging environments).
	d.UI.Step("DNS")
	if !opts.SkipDNS {
		if err := verifyDNS(ctx, d, opts.Domain, opts.AllowDNSMismatch); err != nil {
			return res, ui.WithHints(err,
				fmt.Sprintf("check the A record: dig +short %s", opts.Domain),
				"for a private or staging instance use --skip-dns",
			)
		}
	} else {
		d.UI.Warn("DNS verification skipped")
	}

	// 2. Infra must be running.
	d.UI.Step("infrastructure")
	if err := d.ensureInfra(ctx); err != nil {
		return res, err
	}

	// 3. Stack scaffolding. Existing files are never overwritten silently.
	d.UI.Step("stack %s", stackName)
	stack, created, err := ensureStack(ctx, d, stackName, dbName, opts, workers)
	if err != nil {
		return res, err
	}
	res.CreatedStack = created

	// 4. Database.
	d.UI.Step("database %s", dbName)
	exists, err := d.DB.Exists(ctx, dbName)
	if err != nil {
		if d.DryRun {
			d.UI.Warn("cannot inspect database %s in dry-run: %v", dbName, err)
			exists = false
		} else {
			return res, ui.WithHints(fmt.Errorf("check database %s: %w", dbName, err),
				"check PostgreSQL: soit infra ps",
				fmt.Sprintf("verify POSTGRES_USER/POSTGRES_PASSWORD in %s: soit config show", d.Cfg.EnvFile),
			)
		}
	}
	tables := 0
	if exists {
		tables, err = d.DB.TableCount(ctx, dbName)
		if err != nil {
			return res, ui.WithHints(fmt.Errorf("inspect database %s: %w", dbName, err),
				"check PostgreSQL: soit infra ps",
				"inspect the db container: soit infra logs --follow=false --tail 100",
			)
		}
		d.UI.Info("database %s already exists (%d tables)", dbName, tables)
	} else {
		if d.DryRun {
			d.UI.Plan("+", "create database %s", dbName)
		} else {
			if err := d.DB.Create(ctx, dbName); err != nil {
				return res, ui.WithHints(fmt.Errorf("create database %s: %w", dbName, err),
					"check PostgreSQL: soit infra ps",
					fmt.Sprintf("verify POSTGRES_USER/POSTGRES_PASSWORD in %s: soit config show", d.Cfg.EnvFile),
				)
			}
			d.UI.Success("database %s created", dbName)
			res.CreatedDB = true
		}
	}

	// 5. TLS and nginx (skippable).
	if !opts.SkipTLS {
		d.UI.Step("TLS")
		effectiveCert, issued, reloaded, err := ensureTLS(ctx, d, opts, stackName, certName)
		if err != nil {
			return res, tlsHints(err, d.Cfg.EnvFile)
		}
		res.CertName = effectiveCert
		res.IssuedCert = issued
		res.ReloadedNginx = reloaded
	}

	// 6. Initialize Odoo only on an empty database.
	if !opts.SkipInit && tables == 0 {
		d.UI.Step("Odoo initialization")
		if d.DryRun {
			d.UI.Plan("+", "initialize Odoo database %s (--init=base)", dbName)
		} else {
			d.UI.Info("initializing Odoo database %s (this can take a few minutes)", dbName)
			initRes, initErr := d.StackCompose(stack).RunCapture(ctx, "odoo", true, "", nil,
				"odoo", "-d", dbName, "--init=base", "--stop-after-init", "--no-http", "--logfile=/dev/stderr")
			if initErr != nil {
				return res, initFailure(d, stack, dbName, initRes, initErr)
			}
			res.InitializedDB = true
			if mentionsFontWarning(initRes) {
				d.UI.Hint("the \"Can't find .pfb for face\" warning is harmless (ReportLab font); initialization completed")
			}
		}
	} else if tables > 0 {
		d.UI.Info("Odoo initialization skipped: database already contains %d tables", tables)
	} else if opts.SkipInit {
		d.UI.Info("Odoo initialization skipped (--skip-init)")
		d.UI.Hint("restore a dump with: soit db restore <backup.zip> --db %s --stack %s", dbName, stackName)
	}

	// 7. Bring the stack up and wait for health.
	d.UI.Step("start stack %s", stackName)
	if d.DryRun {
		d.UI.Plan("+", "start stack %s", stackName)
	} else {
		if err := d.StackCompose(stack).Up(ctx, compose.UpOptions{Wait: true, WaitTimeout: waitTimeout}); err != nil {
			return res, ui.WithHints(fmt.Errorf("start stack %s: %w", stackName, err),
				fmt.Sprintf("inspect logs: soit stack logs %s --follow=false --tail 200", stackName),
				fmt.Sprintf("validate the compose file: soit stack compose %s config", stackName),
			)
		}
	}

	// 8. Host timer that reloads nginx after certbot renews.
	if _, err := os.Stat(secretPath(d.Layout, stackName)); err == nil {
		res.AdminSecret = secretPath(d.Layout, stackName)
	}
	if opts.InstallTimer {
		installTimer(ctx, d, opts)
	}

	// 9. Health verification (best effort, reported in the summary).
	if !d.DryRun {
		res.Health = waitForHealth(ctx, d, stackName, 60*time.Second)
	}

	return res, nil
}

// initFailure turns a failed `odoo --init=base` into an error with the most
// likely causes and the exact commands needed to investigate them.
func initFailure(d Deps, stack infra.Stack, dbName string, res runner.Result, cause error) error {
	output := res.Stderr + "\n" + res.Stdout
	hints := initHints(output, stack.Name, dbName, d.Cfg.EnvFile, stack.DataDir)
	return ui.WithHints(fmt.Errorf("initialize database %s: %w", dbName, cause), hints...)
}

func initHints(output, stackName, dbName, envFile, dataDir string) []string {
	lower := strings.ToLower(output)
	var hints []string
	if mentionsFontWarningText(lower) {
		hints = append(hints,
			"the \"Can't find .pfb for face 'Courier'\" line is a harmless ReportLab font warning, not the cause of the failure; check the Odoo output or retry with the command below",
		)
	}
	if strings.Contains(lower, legacyOdooLogfile) {
		hints = append(hints,
			"this stack still uses the legacy Odoo logfile path; re-run 'soit instance create' to migrate odoo.conf to logfile = /dev/stdout",
		)
	}
	dbFailure := containsAny(lower,
		"password authentication failed", "connection refused", "could not connect",
		"connection to server", "fatal:",
	) || (strings.Contains(lower, "does not exist") && containsAny(lower, "database", "role"))
	if dbFailure {
		hints = append(hints,
			"verify PostgreSQL is healthy: soit infra ps",
			fmt.Sprintf("verify POSTGRES_USER/POSTGRES_PASSWORD in %s: soit config show", envFile),
		)
	}
	if containsAny(lower, "permissionerror", "permission denied", "/var/lib/odoo/filestore") {
		hints = append(hints,
			"Odoo cannot write /var/lib/odoo/filestore: the host data directory is not writable by the Odoo container user",
			fmt.Sprintf("fix ownership of the host data directory with the Odoo image UID/GID (usually 101:101): sudo chown -R 101:101 %s", dataDir),
			"then re-run instance create; new instances now create data/filestore, data/sessions and data/addons and chown data/ to the Odoo UID/GID when running as root",
		)
	}
	hints = append(hints,
		fmt.Sprintf("if the stack is already running, inspect logs: soit stack logs %s --follow=false --tail 200", stackName),
		fmt.Sprintf("retry initialization with visible logs: soit stack compose %s run --rm -T odoo odoo -d %s --init=base --stop-after-init --no-http --logfile=/dev/stderr", stackName, dbName),
		fmt.Sprintf("if you are restoring a backup, re-run create with --skip-init and then: soit db restore <backup.zip> --db %s --stack %s", dbName, stackName),
	)
	return hints
}

func mentionsFontWarning(res runner.Result) bool {
	return mentionsFontWarningText(strings.ToLower(res.Stderr + "\n" + res.Stdout))
}

func mentionsFontWarningText(s string) bool {
	return strings.Contains(strings.ToLower(s), "can't find .pfb for face")
}

func tlsHints(err error, envFile string) error {
	hints := []string{
		"check DNS and port 80: soit doctor",
		"inspect nginx/certbot: soit infra logs --follow=false --tail 200",
		"for a private instance without TLS use --skip-tls",
	}
	if strings.Contains(strings.ToLower(err.Error()), "acme email") {
		hints = append(hints, fmt.Sprintf("set ACME_EMAIL in %s or pass --email", envFile))
	}
	return ui.WithHints(err, hints...)
}

func containsAny(s string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func verifyDNS(ctx context.Context, d Deps, domain string, allowMismatch bool) error {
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
			d.UI.Hint("continuing because --allow-dns-mismatch is set; certificate issuance may still fail")
			return nil
		}
		return err
	}
	d.UI.Success("DNS points to this server")
	return nil
}

// ensureOdooDataDir creates the data directories Odoo expects and, when
// running as root, chowns them to the Odoo container UID/GID. Without this,
// the host data/ directory is owned by root (0755) and the odoo user inside
// the container (usually 101) cannot create /var/lib/odoo/filestore during
// --init=base.
func ensureOdooDataDir(ctx context.Context, d Deps, stack infra.Stack, opts CreateOptions) error {
	if d.DryRun {
		return nil
	}
	for _, sub := range []string{"filestore", "sessions", "addons"} {
		if err := os.MkdirAll(filepath.Join(stack.DataDir, sub), 0o755); err != nil {
			return err
		}
	}
	if os.Geteuid() != 0 {
		if d.UI != nil {
			d.UI.Warn("Odoo data directory %s is not owned by the Odoo container user; if initialization fails with PermissionError on /var/lib/odoo/filestore, chown it to the Odoo UID/GID (usually 101:101)", stack.DataDir)
		}
		return nil
	}
	uid, gid := 101, 101
	if d.Runner != nil {
		if detectedUID, detectedGID, err := filestore.DetectUIDGID(ctx, d.Runner, "odoo:"+opts.OdooVersion); err == nil {
			uid, gid = detectedUID, detectedGID
		} else if d.UI != nil {
			d.UI.Warn("could not detect Odoo UID/GID from odoo:%s; using %d:%d for %s", opts.OdooVersion, uid, gid, stack.DataDir)
		}
	}
	if err := filestore.ChownTree(stack.DataDir, uid, gid); err != nil {
		return ui.WithHints(
			fmt.Errorf("set ownership of Odoo data directory %s to %d:%d: %w", stack.DataDir, uid, gid, err),
			fmt.Sprintf("run: sudo chown -R %d:%d %s", uid, gid, stack.DataDir),
			"re-run instance create after fixing file ownership",
		)
	}
	if d.UI != nil {
		d.UI.Info("Odoo data directory %s owned by %d:%d", stack.DataDir, uid, gid)
	}
	return nil
}

func ensureStack(ctx context.Context, d Deps, stackName, dbName string, opts CreateOptions, workers int) (infra.Stack, bool, error) {
	stack := infra.Stack{
		Name:        stackName,
		Dir:         filepath.Join(d.Layout.StacksDir, stackName),
		ComposeFile: filepath.Join(d.Layout.StacksDir, stackName, "docker-compose.yml"),
		ConfFile:    filepath.Join(d.Layout.StacksDir, stackName, "odoo.conf"),
		DataDir:     filepath.Join(d.Layout.StacksDir, stackName, "data"),
		AddonsDir:   filepath.Join(d.Layout.StacksDir, stackName, "addons"),
	}
	if info, err := os.Stat(stack.Dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return stack, false, err
	} else if err == nil && !info.IsDir() {
		return stack, false, fmt.Errorf("%s exists and is not a directory", stack.Dir)
	}

	for _, dir := range []string{stack.Dir, stack.DataDir, stack.AddonsDir} {
		if d.DryRun {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return stack, false, err
		}
	}
	if err := ensureOdooDataDir(ctx, d, stack, opts); err != nil {
		return stack, false, err
	}

	composeData := templates.StackData{
		ProjectName:  d.Cfg.ProjectName,
		Name:         stackName,
		OdooVersion:  opts.OdooVersion,
		PostgresUser: d.Cfg.PostgresUser,
	}
	composeBytes, err := templates.Render("stack-compose.yml", composeData)
	if err != nil {
		return stack, false, err
	}
	_, created := writeManaged(d, stack.ComposeFile, composeBytes, opts.Force, "stack compose")

	admin := opts.AdminPasswd
	if admin == "" {
		admin = os.Getenv("SOIT_ODOO_ADMIN_PASSWD")
	}
	generated := false
	if admin == "" {
		admin, err = randomSecret()
		if err != nil {
			return stack, false, err
		}
		generated = true
	}
	confBytes, err := templates.Render("odoo.conf", templates.OdooConfData{
		Database:     dbName,
		PostgresUser: d.Cfg.PostgresUser,
		AddonsPath:   "/usr/lib/python3/dist-packages/odoo/addons,/mnt/extra-addons",
		AdminPasswd:  admin,
		Workers:      workers,
	})
	if err != nil {
		return stack, false, err
	}

	if _, err := os.Stat(stack.ConfFile); errors.Is(err, os.ErrNotExist) {
		res, err := d.Writer.Ensure(stack.ConfFile, confBytes, fileutil.Options{Marker: "# managed-by: soit", Force: true, Mode: 0o644})
		if err != nil {
			return stack, false, err
		}
		if res.Changed {
			if d.DryRun {
				d.UI.Plan("+", "write %s", stack.ConfFile)
			} else {
				d.UI.Success("%s created", stack.ConfFile)
			}
		}
		if generated && !d.DryRun {
			if err := writeSecret(d.Layout, stackName, admin); err != nil {
				return stack, false, err
			}
			d.UI.Info("Odoo admin password stored in %s", secretPath(d.Layout, stackName))
		}
		if !d.DryRun {
			d.UI.Success("stack %s created", stackName)
		}
	} else {
		// Targeted update: converge db_name and, for managed files, the legacy
		// logfile and the http_interface required by Odoo 20 in Docker. User
		// settings and comments are preserved.
		current, err := os.ReadFile(stack.ConfFile)
		if err != nil {
			return stack, false, err
		}
		updated, keys, migratedLogfile := convergeOdooConf(current, dbName)
		if len(keys) > 0 {
			if _, err := d.Writer.Ensure(stack.ConfFile, updated, fileutil.Options{AllowUnmanaged: true, Force: true, Mode: 0o644}); err != nil {
				return stack, false, err
			}
			if d.DryRun {
				d.UI.Plan("~", "converge %s in %s", strings.Join(keys, ", "), stack.ConfFile)
			} else {
				d.UI.Info("odoo.conf converged: %s", strings.Join(keys, ", "))
				if migratedLogfile {
					d.UI.Hint("Odoo logs are now visible with: soit stack logs %s --follow=false", stackName)
				}
				for _, key := range keys {
					if key == "http_interface" {
						d.UI.Hint("Odoo 20 needs http_interface = 0.0.0.0; restart the stack to apply it: soit stack restart %s", stackName)
						break
					}
				}
			}
		}
	}
	return stack, created, nil
}

// convergeOdooConf converges the keys SOIT owns without rewriting comments or
// unrelated options. db_name is converged even for unmanaged files; logfile
// and http_interface are only migrated for files with the managed-by marker.
func convergeOdooConf(current []byte, dbName string) ([]byte, []string, bool) {
	var updates [][2]string
	migratedLogfile := false
	if db, _ := odoo.GetKey(current, "options", "db_name"); db != dbName {
		updates = append(updates, [2]string{"db_name", dbName})
	}
	if strings.Contains(string(current), "# managed-by: soit") {
		if logfile, ok := odoo.GetKey(current, "options", "logfile"); ok && logfile == legacyOdooLogfile {
			updates = append(updates, [2]string{"logfile", odooLogfile})
			migratedLogfile = true
		}
		if _, ok := odoo.GetKey(current, "options", "http_interface"); !ok {
			updates = append(updates, [2]string{"http_interface", "0.0.0.0"})
		}
	}
	if len(updates) == 0 {
		return current, nil, false
	}
	updated, changed := odoo.SetKeys(current, "options", updates)
	if !changed {
		return current, nil, false
	}
	keys := make([]string, 0, len(updates))
	for _, pair := range updates {
		keys = append(keys, pair[0])
	}
	return updated, keys, migratedLogfile
}

// writeManaged writes a generated file, warning instead of failing when an
// unmanaged file is present.
func writeManaged(d Deps, path string, content []byte, force bool, label string) (fileutil.Result, bool) {
	res, err := d.Writer.Ensure(path, content, fileutil.Options{Marker: "# managed-by: soit", Force: force, Mode: 0o644})
	switch {
	case err == nil:
		if res.Changed {
			switch {
			case d.DryRun:
				d.UI.Plan("+", "write %s", path)
			case res.Created:
				d.UI.Success("%s created", path)
			default:
				d.UI.Info("%s updated", path)
			}
		}
		return res, res.Created
	case errors.Is(err, fileutil.ErrUnmanaged):
		d.UI.Warn("%s exists and is not managed by soit; left untouched (use --force to overwrite)", path)
		return res, false
	default:
		d.UI.Warn("cannot write %s: %v", label, err)
		return res, false
	}
}

// ensureTLS makes the certificate and the TLS vhost converge. It returns the
// certificate name actually used, which may be a shared certificate that
// already covers the domain.
func ensureTLS(ctx context.Context, d Deps, opts CreateOptions, stackName, certName string) (effectiveCert string, issued, reloaded bool, err error) {
	effectiveCert = certName
	existing, loadErr := certs.Find(d.Certs.LiveDir, opts.Domain)
	covered := loadErr == nil && existing.Covers(opts.Domain)
	usable := covered && !existing.ExpiresWithin(certs.RenewalWindow, time.Now()) && !opts.Force
	if usable {
		effectiveCert = existing.Name
	}

	if d.DryRun {
		if usable {
			d.UI.Plan("=", "reuse certificate %s for %s (%d days left)", existing.Name, opts.Domain, existing.DaysLeft)
		} else {
			d.UI.Plan("+", "bootstrap HTTP-01 for %s", opts.Domain)
			if covered {
				d.UI.Plan("+", "renew certificate %s", existing.Name)
			} else {
				d.UI.Plan("+", "request a certificate for %s", opts.Domain)
			}
		}
		d.UI.Plan("+", "write the TLS vhost for %s and reload nginx", opts.Domain)
		return effectiveCert, false, false, nil
	}

	if usable {
		d.UI.Info("certificate %s already covers %s (%d days left)", existing.Name, opts.Domain, existing.DaysLeft)
	} else {
		httpConf, err := templates.Render("nginx-http", templates.NginxHTTPData{Domain: opts.Domain})
		if err != nil {
			return effectiveCert, false, false, err
		}
		httpRes, err := d.Nginx.Apply(ctx, opts.Domain, httpConf, opts.Force)
		if err != nil {
			return effectiveCert, false, false, err
		}
		rollback := func(cause error) (string, bool, bool, error) {
			if rbErr := d.Nginx.Rollback(ctx, httpRes); rbErr != nil {
				d.UI.Warn("could not restore the previous nginx config: %v", rbErr)
			}
			return effectiveCert, false, false, cause
		}
		if !opts.SkipChallenge {
			if err := d.Certs.Challenge(ctx, opts.Domain, 80, 15*time.Second); err != nil {
				return rollback(err)
			}
			d.UI.Success("HTTP-01 challenge reachable")
		}
		if covered {
			// Renew by certificate name so every SAN in a shared
			// certificate is preserved.
			effectiveCert = existing.Name
			if err := d.Certs.Renew(ctx, existing.Name, opts.Force, false); err != nil {
				return rollback(err)
			}
			issued = true
			d.UI.Success("certificate %s renewed", existing.Name)
		} else {
			outcome, err := d.Certs.Ensure(ctx, certs.IssueOptions{
				Domain:   opts.Domain,
				Email:    opts.Email,
				CertName: certName,
				Force:    opts.Force || (loadErr == nil && existing.Name == certName && !existing.Covers(opts.Domain)),
			})
			if err != nil {
				return rollback(err)
			}
			issued = !outcome.Skipped
			effectiveCert = outcome.CertName
			if outcome.Skipped {
				d.UI.Info("certificate reused: %s", outcome.Message)
			} else {
				d.UI.Success("certificate issued for %s", opts.Domain)
			}
		}
	}

	tlsConf, err := templates.Render("nginx-odoo-tls", templates.NginxOdooData{
		Domain:   opts.Domain,
		CertName: effectiveCert,
		Stack:    stackName,
	})
	if err != nil {
		return effectiveCert, issued, false, err
	}
	res, err := d.Nginx.Apply(ctx, opts.Domain, tlsConf, opts.Force)
	if err != nil {
		return effectiveCert, issued, false, err
	}
	if res.Changed {
		d.UI.Success("nginx configured with TLS for %s", opts.Domain)
	} else {
		d.UI.Info("nginx configuration already up to date")
	}
	return effectiveCert, issued, res.Changed, nil
}

func installTimer(_ context.Context, d Deps, opts CreateOptions) {
	every := opts.TimerEvery
	if every <= 0 {
		every = 15
	}
	if d.DryRun {
		d.UI.Plan("+", "install /etc/cron.d/soit-cert-reload (every %d minutes)", every)
		return
	}
	binary, err := os.Executable()
	if err != nil {
		d.UI.Warn("cannot determine soit path for the renewal timer: %v", err)
		return
	}
	logPath := filepath.Join(d.Layout.LogsDir, "cert-reload.log")
	changed, err := certs.InstallTimer("/etc/cron.d/soit-cert-reload", binary, d.Layout.Root, logPath, every, d.DryRun)
	switch {
	case err != nil:
		d.UI.Warn("%v", err)
		d.UI.Warn("install it manually with: sudo soit cert install-timer")
	case changed:
		d.UI.Success("renewal timer installed (/etc/cron.d/soit-cert-reload)")
	default:
		d.UI.Info("renewal timer already installed")
	}
}

func waitForHealth(ctx context.Context, d Deps, stackName string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	url := fmt.Sprintf("http://odoo-%s:8069/web/health", stackName)
	var last string
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		res, err := d.Infra.ExecCapture(ctx, compose.ExecOptions{Service: "nginx", TTY: false, ReadOnly: true}, []string{"wget", "-qO-", url})
		body := strings.TrimSpace(res.Stdout)
		if err == nil && (strings.Contains(body, "pass") || strings.Contains(body, "ok")) {
			d.UI.Success("Odoo health OK: %s", body)
			return body
		}
		last = strings.TrimSpace(res.Stderr + " " + body)
		d.UI.Debug("health attempt %d: %s", attempt, last)
		select {
		case <-ctx.Done():
			return "unknown"
		case <-time.After(5 * time.Second):
		}
	}
	d.UI.Warn("Odoo did not report healthy within %s: %s", timeout, last)
	d.UI.Hint("inspect logs: soit stack logs %s --follow=false --tail 200", stackName)
	return "unknown"
}

func randomSecret() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func secretPath(l infra.Layout, stack string) string {
	return filepath.Join(l.SecretsDir, stack+".admin_passwd")
}

func writeSecret(l infra.Layout, stack, secret string) error {
	if err := os.MkdirAll(l.SecretsDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(secretPath(l, stack), []byte(secret+"\n"), 0o600)
}

func (d Deps) ensureInfra(ctx context.Context) error {
	if d.DryRun {
		return nil
	}
	services, err := d.Infra.RunningServices(ctx)
	if err != nil {
		return ui.WithHints(fmt.Errorf("inspect infrastructure services: %w", err),
			"check Docker and the infra project: soit doctor",
			"start the infrastructure: soit infra up",
		)
	}
	have := map[string]bool{}
	for _, s := range services {
		have[s] = true
	}
	for _, required := range []string{"db", "nginx"} {
		if !have[required] {
			return ui.WithHints(
				fmt.Errorf("infra service %q is not running: run 'soit infra up' first", required),
				"start the infrastructure: soit infra up",
				"inspect services: soit infra ps",
			)
		}
	}
	return nil
}

// Status describes an existing stack.
type Status struct {
	Stack       string `json:"stack"`
	Domain      string `json:"domain,omitempty"`
	OdooVersion string `json:"odoo_version,omitempty"`
	Database    string `json:"database,omitempty"`
	DBExists    bool   `json:"db_exists"`
	Tables      int    `json:"tables"`
	CertName    string `json:"cert_name,omitempty"`
	CertDays    int    `json:"cert_days_left,omitempty"`
	CertCovers  bool   `json:"cert_covers"`
	Health      string `json:"health"`
	URL         string `json:"url,omitempty"`
	AdminSecret string `json:"admin_secret,omitempty"`
}

func StatusOf(ctx context.Context, d Deps, stackName string) (Status, error) {
	stack, err := d.Layout.Stack(stackName)
	if err != nil {
		return Status{}, err
	}
	st := Status{Stack: stack.Name, OdooVersion: OdooVersionFromStack(stack), Database: stack.Database(), AdminSecret: secretPath(d.Layout, stack.Name)}
	if st.Database != "" {
		exists, err := d.DB.Exists(ctx, st.Database)
		if err == nil {
			st.DBExists = exists
			if exists {
				st.Tables, _ = d.DB.TableCount(ctx, st.Database)
			}
		}
	}
	if services, err := d.StackCompose(stack).PS(ctx); err == nil {
		for _, svc := range services {
			if svc.Service == "odoo" {
				st.Health = svc.HealthStatus()
			}
		}
	}
	st.Domain = domainForStack(d.Layout, stack.Name)
	if st.Domain != "" {
		st.URL = "https://" + st.Domain
	}
	if cert, err := certs.Find(d.Certs.LiveDir, st.Domain); err == nil {
		st.CertName = cert.Name
		st.CertDays = cert.DaysLeft
		st.CertCovers = cert.Covers(st.Domain)
	}
	return st, nil
}

func List(ctx context.Context, d Deps) ([]Status, error) {
	stacks, err := d.Layout.Stacks()
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(stacks))
	for _, s := range stacks {
		st, err := StatusOf(ctx, d, s.Name)
		if err != nil {
			st = Status{Stack: s.Name}
		}
		out = append(out, st)
	}
	return out, nil
}

var odooImageRe = regexp.MustCompile(`(?m)^\s*image:\s*["']?odoo:([^\s"']+)`)

// OdooVersionFromStack reads the pinned odoo:<version> image tag from a
// stack's docker-compose.yml. It returns "" when the file is missing or
// does not pin an odoo image. This is the per-instance source of truth
// once a stack exists; creation takes the version from --odoo-version.
func OdooVersionFromStack(stack infra.Stack) string {
	raw, err := os.ReadFile(stack.ComposeFile)
	if err != nil {
		return ""
	}
	if m := odooImageRe.FindStringSubmatch(string(raw)); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func domainForStack(l infra.Layout, stack string) string {
	entries, err := os.ReadDir(l.NginxConfDir)
	if err != nil {
		return ""
	}
	needle := fmt.Sprintf(`"odoo-%s:8069"`, stack)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".conf") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(l.NginxConfDir, e.Name()))
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), needle) {
			return strings.TrimSuffix(e.Name(), ".conf")
		}
	}
	return ""
}
