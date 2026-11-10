package instance

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/runner"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func TestCreateRequiresOdooVersion(t *testing.T) {
	_, err := Create(context.Background(), Deps{}, CreateOptions{Domain: "odoo17c.example.com"})
	if err == nil {
		t.Fatal("expected an error when --odoo-version is missing")
	}
	// The error must make clear the version is an argument, not a .env value.
	for _, want := range []string{"--odoo-version", ".env"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must mention %q", err.Error(), want)
		}
	}
}

func TestOdooVersionFromStack(t *testing.T) {
	dir := t.TempDir()
	compose := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(compose, []byte("services:\n  odoo:\n    image: odoo:18.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := OdooVersionFromStack(infra.Stack{ComposeFile: compose})
	if got != "18.0" {
		t.Fatalf("got %q, want 18.0", got)
	}
}

func TestOdooVersionFromStackMissing(t *testing.T) {
	if got := OdooVersionFromStack(infra.Stack{ComposeFile: filepath.Join(t.TempDir(), "nope.yml")}); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestInitHintsExplainFontWarning(t *testing.T) {
	hints := initHints(
		"Warn: Can't find .pfb for face 'Courier'\n",
		"odoo18c", "odoo18c", "/srv/odoo-infra/.env", "/srv/odoo-infra/stacks/odoo18c/data",
	)
	joined := strings.Join(hints, "\n")
	for _, want := range []string{
		"harmless",
		"soit stack logs odoo18c",
		"--skip-init",
		"soit db restore",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("hints %q must contain %q", joined, want)
		}
	}
}

func TestInitHintsSuggestPostgresChecks(t *testing.T) {
	hints := initHints(
		`psycopg2.OperationalError: FATAL: password authentication failed for user "odoo"`,
		"odoo18c", "odoo18c", "/srv/odoo-infra/.env", "/srv/odoo-infra/stacks/odoo18c/data",
	)
	joined := strings.Join(hints, "\n")
	for _, want := range []string{"soit infra ps", "soit config show", "/srv/odoo-infra/.env"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("hints %q must contain %q", joined, want)
		}
	}
}

func TestInitHintsSuggestLogfileMigration(t *testing.T) {
	hints := initHints(
		"OSError: [Errno 2] No such file or directory: '/var/log/odoo/odoo.log'",
		"odoo18c", "odoo18c", "/srv/odoo-infra/.env", "/srv/odoo-infra/stacks/odoo18c/data",
	)
	joined := strings.Join(hints, "\n")
	for _, want := range []string{"legacy Odoo logfile", "logfile = /dev/stdout", "soit stack compose odoo18c run"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("hints %q must contain %q", joined, want)
		}
	}
}

func TestInitHintsSuggestFilestoreOwnershipFix(t *testing.T) {
	hints := initHints(
		"PermissionError: [Errno 13] Permission denied: '/var/lib/odoo/filestore'",
		"odoo18c", "odoo18c", "/srv/odoo-infra/.env", "/srv/odoo-infra/stacks/odoo18c/data",
	)
	joined := strings.Join(hints, "\n")
	for _, want := range []string{
		"/var/lib/odoo/filestore",
		"sudo chown -R 101:101 /srv/odoo-infra/stacks/odoo18c/data",
		"re-run instance create",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("hints %q must contain %q", joined, want)
		}
	}
}

func TestEnsureOdooDataDirCreatesSubdirs(t *testing.T) {
	dir := t.TempDir()
	stack := infra.Stack{DataDir: filepath.Join(dir, "data")}
	err := ensureOdooDataDir(
		context.Background(),
		Deps{UI: ui.New(ui.Options{Out: io.Discard, Err: io.Discard})},
		stack,
		CreateOptions{OdooVersion: "18.0"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"filestore", "sessions", "addons"} {
		info, err := os.Stat(filepath.Join(stack.DataDir, sub))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected %s to exist as a directory: %v", sub, err)
		}
	}
}

func TestMentionsFontWarning(t *testing.T) {
	if !mentionsFontWarning(runner.Result{Stderr: "Warn: Can't find .pfb for face 'Courier'"}) {
		t.Fatal("expected the font warning to be detected")
	}
	if mentionsFontWarning(runner.Result{Stderr: "everything is fine"}) {
		t.Fatal("unexpected font warning")
	}
}

func TestConvergeOdooConfAddsHTTPInterface(t *testing.T) {
	current := []byte(`# managed-by: soit (instance demo)
[options]
db_host = db
db_name = demo
db_user = odoo
logfile = /dev/stdout
`)
	updated, keys, migratedLogfile := convergeOdooConf(current, "demo")
	if migratedLogfile {
		t.Fatal("did not expect a logfile migration")
	}
	if !strings.Contains(string(updated), "http_interface = 0.0.0.0") {
		t.Fatalf("http_interface missing from:\n%s", updated)
	}
	if len(keys) != 1 || keys[0] != "http_interface" {
		t.Fatalf("got keys %v, want [http_interface]", keys)
	}
	if _, keys, _ := convergeOdooConf(updated, "demo"); len(keys) != 0 {
		t.Fatalf("second run must be idempotent, got keys %v", keys)
	}
}

func TestConvergeOdooConfMigratesLegacyLogfile(t *testing.T) {
	current := []byte(`# managed-by: soit (instance demo)
[options]
db_name = old
logfile = /var/log/odoo/odoo.log
`)
	updated, keys, migratedLogfile := convergeOdooConf(current, "demo")
	if !migratedLogfile {
		t.Fatal("expected the legacy logfile migration")
	}
	text := string(updated)
	for _, want := range []string{"db_name = demo", "logfile = /dev/stdout", "http_interface = 0.0.0.0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if got := strings.Join(keys, ","); got != "db_name,logfile,http_interface" {
		t.Fatalf("got keys %q", got)
	}
}

func TestConvergeOdooConfPreservesCustomHTTPInterface(t *testing.T) {
	current := []byte(`# managed-by: soit (instance demo)
[options]
db_name = demo
http_interface = 127.0.0.1
`)
	updated, keys, _ := convergeOdooConf(current, "demo")
	if len(keys) != 0 {
		t.Fatalf("unexpected updates %v", keys)
	}
	if string(updated) != string(current) {
		t.Fatalf("content changed:\n%s", updated)
	}
}

func TestConvergeOdooConfLeavesUnmanagedHTTPInterfaceAlone(t *testing.T) {
	current := []byte("[options]\ndb_name = demo\n")
	updated, keys, _ := convergeOdooConf(current, "demo")
	if len(keys) != 0 {
		t.Fatalf("unexpected updates %v", keys)
	}
	if string(updated) != string(current) {
		t.Fatalf("unmanaged content changed:\n%s", updated)
	}
}
