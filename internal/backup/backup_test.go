package backup

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ydrsoluciones/soit/internal/infra"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func zipNames(t *testing.T, path string) []string {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}

func TestBackupFilesInfraNoSecrets(t *testing.T) {
	root := t.TempDir()
	layout, err := infra.LayoutFor(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.EnsureInfraDirs(); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, layout.InfraCompose, "name: test\n")
	writeTestFile(t, layout.EnvFile, "POSTGRES_PASSWORD=secret\n")
	writeTestFile(t, filepath.Join(layout.CertbotConfDir, "options-ssl-nginx.conf"), "ssl_protocols TLSv1.2;\n")
	writeTestFile(t, filepath.Join(layout.CertbotConfDir, "privkey.json"), "secret\n")
	writeTestFile(t, filepath.Join(layout.NginxConfDir, "example.conf"), "server {}\n")
	writeTestFile(t, layout.StackOrderFile(), "# managed-by: soit\n")
	outDir := t.TempDir()
	res, err := BackupFiles(context.Background(), Deps{Layout: layout}, FileOptions{Kind: "infra", OutputDir: outDir, NoSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	names := zipNames(t, res.Output)
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, want := range []string{"docker-compose.infra.yml", "certbot/conf/options-ssl-nginx.conf", "nginx/conf.d/example.conf", "stacks/.order", "META-INF/soit.json"} {
		if !seen[want] {
			t.Fatalf("zip %s missing %s (have %v)", res.Output, want, names)
		}
	}
	if seen[".env"] || seen["certbot/conf/privkey.json"] {
		t.Fatalf("no-secrets backup leaked secrets: %v", names)
	}
	if _, err := os.Stat(res.Output + ".sha256"); err != nil {
		t.Fatalf("checksum sidecar missing: %v", err)
	}
}

func TestWriteZipChecksum(t *testing.T) {
	out := filepath.Join(t.TempDir(), "test.zip")
	manifest := Manifest{Kind: "test", Creator: "soit", CreatedAt: "2026-11-07T00:00:00Z"}
	checksum, err := writeZip(out, []zipEntry{{Name: "hello.txt", Content: []byte("hello\n"), Mode: 0o644}}, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if checksum == "" {
		t.Fatal("empty checksum")
	}
	names := zipNames(t, out)
	if len(names) != 2 || names[0] != "hello.txt" || names[1] != "META-INF/soit.json" {
		t.Fatalf("unexpected zip entries %v", names)
	}
	if _, err := os.Stat(out + ".sha256"); err != nil {
		t.Fatal(err)
	}
}
