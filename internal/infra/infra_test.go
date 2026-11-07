package infra

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverFromNestedDirectory(t *testing.T) {
	root := t.TempDir()
	infraDir := filepath.Join(root, "odoo-infra")
	writeFile(t, infraDir, "docker-compose.infra.yml", "name: infra\n")
	nested := filepath.Join(infraDir, "stacks", "demo")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)

	layout, err := Discover("")
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if layout.Root != infraDir {
		t.Fatalf("Root = %q, want %q", layout.Root, infraDir)
	}
	if layout.EnvFile != filepath.Join(infraDir, ".env") {
		t.Errorf("EnvFile = %q", layout.EnvFile)
	}
}

func TestDiscoverExplicit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docker-compose.infra.yml", "name: infra\n")
	layout, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if layout.Root != root {
		t.Fatalf("Root = %q", layout.Root)
	}
	if _, err := Discover(t.TempDir()); err == nil {
		t.Fatal("expected an error for a directory without the compose file")
	}
}

func TestStacks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docker-compose.infra.yml", "name: infra\n")
	writeFile(t, root, "stacks/b/docker-compose.yml", "name: b\n")
	writeFile(t, root, "stacks/b/odoo.conf", "[options]\ndb_name = b_db\n")
	writeFile(t, root, "stacks/a/docker-compose.yml", "name: a\n")
	writeFile(t, root, "stacks/a/odoo.conf", "[options]\ndb_name = a_db\n")
	writeFile(t, root, "stacks/README.md", "not a stack\n")

	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	stacks, err := layout.Stacks()
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 2 {
		t.Fatalf("got %d stacks, want 2", len(stacks))
	}
	if stacks[0].Name != "a" || stacks[1].Name != "b" {
		t.Fatalf("stacks not sorted: %v, %v", stacks[0].Name, stacks[1].Name)
	}
	if stacks[0].Database() != "a_db" {
		t.Errorf("Database = %q", stacks[0].Database())
	}
	if _, err := layout.Stack("../escape"); err == nil {
		t.Fatal("path traversal in stack name must fail")
	}
}

func TestStacksOrderFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docker-compose.infra.yml", "name: infra\n")
	writeFile(t, root, "stacks/b/docker-compose.yml", "name: b\n")
	writeFile(t, root, "stacks/a/docker-compose.yml", "name: a\n")
	writeFile(t, root, "stacks/c/docker-compose.yml", "name: c\n")
	writeFile(t, root, "stacks/.order", "# startup order\nc\n\nmissing\nb\n")

	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	stacks, err := layout.Stacks()
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 3 {
		t.Fatalf("got %d stacks, want 3", len(stacks))
	}
	if stacks[0].Name != "c" || stacks[1].Name != "b" || stacks[2].Name != "a" {
		t.Fatalf("order = %v, %v, %v; want c, b, a", stacks[0].Name, stacks[1].Name, stacks[2].Name)
	}
	order, err := layout.ReadStackOrder()
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 || order[0] != "c" || order[1] != "missing" || order[2] != "b" {
		t.Fatalf("ReadStackOrder = %v", order)
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soit.lock")
	first, err := Acquire(path, 0)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, err := Acquire(path, 0); err == nil {
		t.Fatal("second Acquire must fail while the lock is held")
	}
	if err := first.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	second, err := Acquire(path, 0)
	if err != nil {
		t.Fatalf("Acquire after release: %v", err)
	}
	_ = second.Release()
}
