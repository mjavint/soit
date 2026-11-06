package instance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ydrsoluciones/soit/internal/infra"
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
