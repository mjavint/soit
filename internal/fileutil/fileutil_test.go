package fileutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newWriter(t *testing.T) (*Writer, string) {
	t.Helper()
	dir := t.TempDir()
	return &Writer{BackupDir: filepath.Join(dir, ".soit", "backups"), Retain: 3}, dir
}

func TestEnsureCreatesFile(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "site.conf")
	res, err := w.Ensure(path, []byte("hello\n"), Options{Marker: "# managed-by: soit"})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !res.Created || !res.Changed {
		t.Fatalf("unexpected result: %+v", res)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "hello\n" {
		t.Fatalf("content = %q", raw)
	}
}

func TestEnsureIsNoOpWhenEqual(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "site.conf")
	if _, err := w.Ensure(path, []byte("same\n"), Options{Marker: "# managed-by: soit"}); err != nil {
		t.Fatal(err)
	}
	res, err := w.Ensure(path, []byte("same\n"), Options{Marker: "# managed-by: soit"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Fatal("identical content must be a no-op")
	}
}

func TestEnsureRefusesUnmanagedFile(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "site.conf")
	if err := os.WriteFile(path, []byte("user content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := w.Ensure(path, []byte("new\n"), Options{Marker: "# managed-by: soit"})
	if !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("expected ErrUnmanaged, got %v", err)
	}
}

func TestEnsureForceBacksUp(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "site.conf")
	if err := os.WriteFile(path, []byte("user content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := w.Ensure(path, []byte("new\n"), Options{Marker: "# managed-by: soit", Force: true})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if res.Backup == "" {
		t.Fatal("expected a backup")
	}
	backup, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != "user content\n" {
		t.Fatalf("backup = %q", backup)
	}
}

func TestEnsureAllowUnmanaged(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "odoo.conf")
	if err := os.WriteFile(path, []byte("user content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Ensure(path, []byte("edited\n"), Options{AllowUnmanaged: true}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
}

func TestEnsureDryRunDoesNotWrite(t *testing.T) {
	w, dir := newWriter(t)
	w.DryRun = true
	path := filepath.Join(dir, "site.conf")
	res, err := w.Ensure(path, []byte("hello\n"), Options{Marker: "# managed-by: soit"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed {
		t.Fatal("dry-run must report the pending change")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote the file")
	}
}

func TestRestore(t *testing.T) {
	w, dir := newWriter(t)
	path := filepath.Join(dir, "site.conf")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := w.Ensure(path, []byte("new\n"), Options{AllowUnmanaged: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Restore(res, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "old\n" {
		t.Fatalf("content after restore = %q", raw)
	}
}

func TestPruneRetention(t *testing.T) {
	w, dir := newWriter(t)
	w.Retain = 2
	now := time.Now()
	w.Now = func() time.Time { return now }
	path := filepath.Join(dir, "f")
	for i := 0; i < 5; i++ {
		w.Now = func() time.Time { return now.Add(time.Duration(i) * time.Second) }
		content := []byte{byte('a' + i)}
		if _, err := w.Ensure(path, content, Options{Marker: "", AllowUnmanaged: true}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(w.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 2 {
		t.Fatalf("retention left %d backups, want <= 2", len(entries))
	}
}
