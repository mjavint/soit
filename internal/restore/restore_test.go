package restore

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindDumpPlain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "dump.sql")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("CREATE TABLE x();\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	found, custom, err := findDump(dir)
	if err != nil {
		t.Fatalf("findDump: %v", err)
	}
	if found != path || custom {
		t.Fatalf("found = %q, custom = %v", found, custom)
	}
}

func TestFindDumpCustomByMagic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.sql")
	if err := os.WriteFile(path, []byte("PGDMP12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, custom, err := findDump(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !custom {
		t.Fatal("PGDMP magic must be detected as a custom dump")
	}
}

func TestFindDumpCustomByExtension(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "db.dump"), []byte("whatever"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, custom, err := findDump(dir)
	if err != nil || !custom {
		t.Fatalf("custom = %v, err = %v", custom, err)
	}
}

func TestFindDumpMissing(t *testing.T) {
	if _, _, err := findDump(t.TempDir()); err == nil {
		t.Fatal("expected an error when no dump exists")
	}
}

func TestFindDumpPrefersCustomFormat(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.sql"), []byte("SELECT 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.dump"), []byte("PGDMP"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, custom, err := findDump(dir)
	if err != nil {
		t.Fatalf("findDump: %v", err)
	}
	if filepath.Base(path) != "b.dump" || !custom {
		t.Fatalf("findDump = %s (custom=%t), want b.dump (custom=true)", path, custom)
	}
}

func TestFindFilestoreSingleChild(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "filestore", "demo_db")
	if err := os.MkdirAll(filepath.Join(child, "ab"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "ab", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	found, count := findFilestore(dir)
	if found != child || count != 1 {
		t.Fatalf("found = %q, count = %d", found, count)
	}
}

func TestFindFilestoreMissing(t *testing.T) {
	found, count := findFilestore(t.TempDir())
	if found != "" || count != 0 {
		t.Fatalf("found = %q, count = %d", found, count)
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "evil.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("evil"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	out := filepath.Join(dir, "out")
	if err := extractZip(zipPath, out); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
}

func TestExtractZip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "backup.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("payload/dump.sql")
	_, _ = w.Write([]byte("PGDMP"))
	_ = zw.Close()
	f.Close()

	out := filepath.Join(dir, "out")
	if err := extractZip(zipPath, out); err != nil {
		t.Fatalf("extractZip: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "payload", "dump.sql"))
	if err != nil || string(raw) != "PGDMP" {
		t.Fatalf("content = %q, err = %v", raw, err)
	}
}

func TestTailLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	var lines []string
	for i := 0; i < 50; i++ {
		lines = append(lines, "line")
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	got := tailLines(path, 3)
	if strings.Count(got, "line") != 3 {
		t.Fatalf("tail = %q", got)
	}
}
