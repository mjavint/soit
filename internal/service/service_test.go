package service

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/ydrsoluciones/soit/internal/fileutil"
	"github.com/ydrsoluciones/soit/internal/infra"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func testDeps(t *testing.T) Deps {
	t.Helper()
	dir := t.TempDir()
	return Deps{
		Layout: infra.Layout{HTPasswdFile: filepath.Join(dir, ".htpasswd")},
		UI:     ui.New(ui.Options{Out: io.Discard, Err: io.Discard}),
		Writer: &fileutil.Writer{BackupDir: filepath.Join(dir, "backups")},
	}
}

func TestEnsureHTPasswdIsIdempotent(t *testing.T) {
	d := testDeps(t)
	ctx := context.Background()

	if generated, err := ensureHTPasswd(ctx, d, "admin", "s3cret"); err != nil {
		t.Fatalf("first call: %v", err)
	} else if generated != "" {
		t.Fatalf("explicit password must not be reported as generated, got %q", generated)
	}
	first, err := os.ReadFile(d.Layout.HTPasswdFile)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Contains(first, []byte("admin:$2")) {
		t.Fatalf("unexpected htpasswd content: %s", first)
	}

	if _, err := ensureHTPasswd(ctx, d, "admin", "s3cret"); err != nil {
		t.Fatalf("second call: %v", err)
	}
	second, err := os.ReadFile(d.Layout.HTPasswdFile)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("a matching password must not rewrite the bcrypt hash")
	}

	hash := strings.TrimSpace(strings.TrimPrefix(string(second), "admin:"))
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cret")); err != nil {
		t.Fatalf("stored hash does not match: %v", err)
	}
}

func TestEnsureHTPasswdRotatesPassword(t *testing.T) {
	d := testDeps(t)
	ctx := context.Background()
	if _, err := ensureHTPasswd(ctx, d, "admin", "old"); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, err := ensureHTPasswd(ctx, d, "admin", "new"); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	raw, err := os.ReadFile(d.Layout.HTPasswdFile)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	hash := strings.TrimSpace(strings.TrimPrefix(string(raw), "admin:"))
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("new")); err != nil {
		t.Fatalf("new password not stored: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("old")); err == nil {
		t.Fatal("old password still accepted")
	}
}

func TestEnsureHTPasswdDryRunWritesNothing(t *testing.T) {
	d := testDeps(t)
	d.Writer.DryRun = true
	if generated, err := ensureHTPasswd(context.Background(), d, "admin", ""); err != nil {
		t.Fatalf("dry-run: %v", err)
	} else if generated != "" {
		t.Fatal("a dry-run must not hand out a password it did not store")
	}
	if _, err := os.Stat(d.Layout.HTPasswdFile); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s", d.Layout.HTPasswdFile)
	}
}
