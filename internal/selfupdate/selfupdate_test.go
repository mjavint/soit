package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func makeArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o755,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func platformAsset(tag string) string {
	return fmt.Sprintf("soit_%s_%s_%s.tar.gz", NormalizeVersion(tag), runtime.GOOS, runtime.GOARCH)
}

type releaseFixture struct {
	server   *httptest.Server
	rel      Release
	files    map[string][]byte
	tags     map[string]bool
	mu       sync.Mutex
	requests map[string]int
}

func newReleaseFixture(t *testing.T, tag string, binary []byte) *releaseFixture {
	t.Helper()
	archive := makeArchive(t, map[string]string{
		"README.md": "readme",
		"soit":      string(binary),
	})
	name := platformAsset(tag)
	f := &releaseFixture{
		files: map[string][]byte{
			checksumsAssetName: []byte(checksum(archive) + "  " + name + "\n"),
			name:               archive,
		},
		tags:     map[string]bool{tag: true},
		requests: map[string]int{},
	}
	f.rel = Release{
		TagName: tag,
		Assets: []Asset{
			{Name: checksumsAssetName},
			{Name: name},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/owner/repo/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		f.count("latest")
		_ = json.NewEncoder(w).Encode(f.rel)
	})
	mux.HandleFunc("/repos/owner/repo/releases", func(w http.ResponseWriter, r *http.Request) {
		f.count("releases")
		_ = json.NewEncoder(w).Encode([]Release{f.rel})
	})
	mux.HandleFunc("/repos/owner/repo/releases/tags/", func(w http.ResponseWriter, r *http.Request) {
		tag := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo/releases/tags/")
		f.count("tag:" + tag)
		if !f.tags[tag] {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(f.rel)
	})
	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/assets/")
		f.count("asset:" + name)
		data, ok := f.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	for i := range f.rel.Assets {
		f.rel.Assets[i].BrowserDownloadURL = f.server.URL + "/assets/" + f.rel.Assets[i].Name
	}
	return f
}

func (f *releaseFixture) count(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests[key]++
}

func (f *releaseFixture) requestCount(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[key]
}

func (f *releaseFixture) client() *Client {
	c := NewClient("owner/repo", "")
	c.BaseURL = f.server.URL
	return c
}

func TestNormalizeVersion(t *testing.T) {
	tests := map[string]string{
		"v0.1.0":     "0.1.0",
		" 0.2.0 ":    "0.2.0",
		"dev":        "dev",
		"v1.2.3-rc1": "1.2.3-rc1",
	}
	for input, want := range tests {
		if got := NormalizeVersion(input); got != want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCompareAndIsNewer(t *testing.T) {
	tests := []struct {
		current string
		latest  string
		want    int
	}{
		{"0.1.0", "v0.2.0", -1},
		{"v0.2.0", "0.2.0", 0},
		{"0.3.0", "v0.2.0", 1},
		{"dev", "v0.1.0", -1},
		{"0.1.0-3-gabc123", "v0.1.0", 0},
		{"0.1.0-3-gabc123-dirty", "v0.1.0", 0},
		{"0.1.0-3-gabc123", "v0.2.0", -1},
		{"0.2.0-3-gabc123", "v0.1.0", 1},
		{"0.2.0-rc1", "v0.2.0", -1},
		{"0.2.0", "v0.2.0-rc1", 1},
		{"0.2.0+meta", "v0.2.0", 0},
	}
	for _, tc := range tests {
		got, err := Compare(tc.current, tc.latest)
		if err != nil {
			t.Errorf("Compare(%q, %q): %v", tc.current, tc.latest, err)
			continue
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.current, tc.latest, got, tc.want)
		}
		if IsNewer(tc.current, tc.latest) != (tc.want < 0) {
			t.Errorf("IsNewer(%q, %q) mismatch", tc.current, tc.latest)
		}
	}
	if _, err := Compare("0.1.0", "not-a-version"); err == nil {
		t.Fatal("Compare accepted an invalid release version")
	}
}

func TestSelectAsset(t *testing.T) {
	rel := Release{
		TagName: "v1.2.3",
		Assets: []Asset{
			{Name: "checksums.txt"},
			{Name: "soit_1.2.3_linux_amd64.tar.gz"},
			{Name: "soit_1.2.3_darwin_arm64.tar.gz"},
		},
	}
	asset, err := SelectAsset(rel, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if asset.Name != "soit_1.2.3_linux_amd64.tar.gz" {
		t.Fatalf("unexpected asset %q", asset.Name)
	}

	fallback := Release{
		TagName: "v1.2.3",
		Assets:  []Asset{{Name: "soit_1.2.2_linux_amd64.tar.gz"}},
	}
	asset, err = SelectAsset(fallback, "linux", "amd64")
	if err != nil || asset.Name != "soit_1.2.2_linux_amd64.tar.gz" {
		t.Fatalf("fallback selection failed: %v, %q", err, asset.Name)
	}

	multiple := Release{
		TagName: "v1.2.3",
		Assets: []Asset{
			{Name: "soit_1.2.2_linux_amd64.tar.gz"},
			{Name: "soit_1.2.1_linux_amd64.tar.gz"},
		},
	}
	if _, err := SelectAsset(multiple, "linux", "amd64"); err == nil {
		t.Fatal("expected an error for multiple fallback candidates")
	}

	if _, err := SelectAsset(rel, "windows", "amd64"); err == nil {
		t.Fatal("expected an error for an unsupported platform")
	}
}

func TestParseChecksums(t *testing.T) {
	gnu := strings.Repeat("a", 64)
	bsd := strings.Repeat("B", 64)
	data := []byte(
		"# comment\n" +
			gnu + "  soit_0.1.0_linux_amd64.tar.gz\n" +
			"SHA256 (soit_0.1.0_darwin_arm64.tar.gz) = " + bsd + "\n" +
			"not-a-checksum  ignored.tar.gz\n",
	)
	sums := ParseChecksums(data)
	if sums["soit_0.1.0_linux_amd64.tar.gz"] != gnu {
		t.Fatalf("GNU checksum not parsed: %#v", sums)
	}
	if sums["soit_0.1.0_darwin_arm64.tar.gz"] != strings.ToLower(bsd) {
		t.Fatalf("BSD checksum not parsed: %#v", sums)
	}
	if _, ok := sums["ignored.tar.gz"]; ok {
		t.Fatal("invalid checksum was accepted")
	}
}

func TestClientLatestStable(t *testing.T) {
	var gotAuth, gotUserAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUserAgent = r.Header.Get("User-Agent")
		_ = json.NewEncoder(w).Encode(Release{TagName: "v0.2.0"})
	}))
	defer srv.Close()

	c := NewClient("owner/repo", "secret")
	c.BaseURL = srv.URL
	c.UserAgent = "test-agent"

	rel, err := c.Latest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if rel.TagName != "v0.2.0" {
		t.Fatalf("unexpected release %q", rel.TagName)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotUserAgent != "test-agent" {
		t.Fatalf("User-Agent = %q", gotUserAgent)
	}
}

func TestClientLatestPrerelease(t *testing.T) {
	f := newReleaseFixture(t, "v0.3.0-rc1", []byte("binary"))
	f.rel.Draft = false
	f.rel.Prerelease = true
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/owner/repo/releases", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]Release{
			{TagName: "v0.4.0", Draft: true},
			f.rel,
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient("owner/repo", "")
	c.BaseURL = srv.URL

	rel, err := c.Latest(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if rel.TagName != "v0.3.0-rc1" || !rel.Prerelease {
		t.Fatalf("unexpected release %#v", rel)
	}
}

func TestClientReleaseByTagFallback(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("binary"))
	f.tags = map[string]bool{"v0.2.0": true}
	rel, err := f.client().ReleaseByTag(context.Background(), "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if rel.TagName != "v0.2.0" {
		t.Fatalf("unexpected tag %q", rel.TagName)
	}
	if f.requestCount("tag:0.2.0") != 1 || f.requestCount("tag:v0.2.0") != 1 {
		t.Fatalf("unexpected requests: %#v", f.requests)
	}
}

func TestClientReleaseByTagNotFound(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("binary"))
	f.tags = map[string]bool{}
	_, err := f.client().ReleaseByTag(context.Background(), "9.9.9")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestDownloadVerified(t *testing.T) {
	binary := []byte("new-binary")
	f := newReleaseFixture(t, "v0.2.0", binary)
	asset, err := SelectAsset(f.rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := f.client().DownloadVerified(context.Background(), f.rel, asset)
	if err != nil {
		t.Fatal(err)
	}
	extracted, err := ExtractBinary(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(extracted, binary) {
		t.Fatalf("extracted %q, want %q", extracted, binary)
	}
}

func TestDownloadVerifiedRejectsMissingChecksums(t *testing.T) {
	binary := []byte("new-binary")
	f := newReleaseFixture(t, "v0.2.0", binary)
	f.rel.Assets = []Asset{f.rel.Assets[1]}
	asset, err := SelectAsset(f.rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.client().DownloadVerified(context.Background(), f.rel, asset)
	if err == nil || !strings.Contains(err.Error(), "refusing to install an unverified binary") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDownloadVerifiedChecksumMismatch(t *testing.T) {
	binary := []byte("new-binary")
	f := newReleaseFixture(t, "v0.2.0", binary)
	name := platformAsset("v0.2.0")
	f.files[checksumsAssetName] = []byte(strings.Repeat("0", 64) + "  " + name + "\n")
	asset, err := SelectAsset(f.rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.client().DownloadVerified(context.Background(), f.rel, asset)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
}

func TestExtractBinary(t *testing.T) {
	archive := makeArchive(t, map[string]string{
		"README.md": "readme",
		"soit":      "binary",
	})
	got, err := ExtractBinary(archive)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "binary" {
		t.Fatalf("got %q", got)
	}

	nested := makeArchive(t, map[string]string{
		"package/soit": "nested",
	})
	got, err = ExtractBinary(nested)
	if err != nil || string(got) != "nested" {
		t.Fatalf("nested extraction: %q, %v", got, err)
	}
}

func TestExtractBinaryRejectsTraversal(t *testing.T) {
	archive := makeArchive(t, map[string]string{
		"../soit": "evil",
		"soit":    "",
	})
	if _, err := ExtractBinary(archive); err == nil {
		t.Fatal("expected an error for an empty binary")
	}

	traversal := makeArchive(t, map[string]string{
		"../evil": "evil",
	})
	if _, err := ExtractBinary(traversal); err == nil {
		t.Fatal("expected an error for an archive without soit")
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "soit")
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	written, err := Replace(target, []byte("new"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if written != target {
		t.Fatalf("written = %q, want %q", written, target)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("content = %q", data)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %o, want 700", info.Mode().Perm())
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".soit-upgrade-*"))
	if len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}

func TestReplaceSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	link := filepath.Join(dir, "soit")
	if err := os.WriteFile(real, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	written, err := Replace(link, []byte("new"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(real)
	if written != resolved {
		t.Fatalf("written = %q, want %q", written, resolved)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("content = %q", data)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was not preserved")
	}
}

func TestInstall(t *testing.T) {
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "soit")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(t.TempDir(), "bin")
	t.Setenv("PATH", dstDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	result, err := Install(InstallOptions{Source: src, Dir: dstDir})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.AlreadyInstalled || !result.InPath {
		t.Fatalf("unexpected result %#v", result)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "binary" {
		t.Fatalf("installed content = %q", data)
	}

	again, err := Install(InstallOptions{Source: src, Dir: dstDir})
	if err != nil {
		t.Fatal(err)
	}
	if !again.AlreadyInstalled || again.Changed {
		t.Fatalf("install is not idempotent: %#v", again)
	}

	other := filepath.Join(srcDir, "other")
	if err := os.WriteFile(other, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	dry, err := Install(InstallOptions{Source: other, Dir: dstDir, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !dry.Changed || !dry.DryRun {
		t.Fatalf("unexpected dry-run result %#v", dry)
	}
	data, _ = os.ReadFile(result.Path)
	if string(data) != "binary" {
		t.Fatal("dry-run modified the target")
	}
}

func TestInstallSymlinkRequiresForce(t *testing.T) {
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "soit")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	dstDir := t.TempDir()
	real := filepath.Join(dstDir, "real")
	target := filepath.Join(dstDir, BinaryName)
	if err := os.WriteFile(real, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, target); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(InstallOptions{Source: src, Dir: dstDir}); err == nil {
		t.Fatal("expected an error for a symlink target")
	}
	if _, err := Install(InstallOptions{Source: src, Dir: dstDir, Force: true}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("symlink was not replaced")
	}
}

func TestInstallRejectsGoRun(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "go-build123")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcDir, "soit")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(InstallOptions{Source: src, Dir: t.TempDir()}); err == nil {
		t.Fatal("expected an error for a go run binary")
	}
	if _, err := Install(InstallOptions{Source: src, Dir: t.TempDir(), DryRun: true}); err != nil {
		t.Fatalf("dry-run should allow a go run binary: %v", err)
	}
}

func TestDefaultInstallDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root uses /usr/local/bin")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	localBin := filepath.Join(home, ".local", "bin")
	userBin := filepath.Join(home, "bin")

	t.Setenv("PATH", localBin+string(os.PathListSeparator)+"/usr/bin:/bin")
	if got, err := DefaultInstallDir(); err != nil || got != localBin {
		t.Fatalf("DefaultInstallDir() = %q, %v; want %q", got, err, localBin)
	}

	t.Setenv("PATH", userBin+string(os.PathListSeparator)+"/usr/bin:/bin")
	if got, err := DefaultInstallDir(); err != nil || got != userBin {
		t.Fatalf("DefaultInstallDir() = %q, %v; want %q", got, err, userBin)
	}

	t.Setenv("PATH", "/usr/bin:/bin")
	if got, err := DefaultInstallDir(); err != nil || got != localBin {
		t.Fatalf("DefaultInstallDir() = %q, %v; want %q", got, err, localBin)
	}

	if hint := PATHHint(localBin); !strings.Contains(hint, localBin) || !strings.Contains(hint, "export PATH=") {
		t.Fatalf("unexpected PATH hint %q", hint)
	}
}

func TestUpgradeCheck(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new"))
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.1.0",
		Check:   true,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.UpdateAvailable || result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
	if result.Asset != platformAsset("v0.2.0") {
		t.Fatalf("asset = %q", result.Asset)
	}
	if f.requestCount("asset:"+result.Asset) != 0 {
		t.Fatal("check downloaded the asset")
	}
}

func TestUpgradeCheckUpToDate(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new"))
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.2.0",
		Check:   true,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.UpdateAvailable || result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
}

func TestUpgradeDryRun(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new"))
	target := filepath.Join(t.TempDir(), "soit")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.1.0",
		DryRun:  true,
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.UpdateAvailable || result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
	data, _ := os.ReadFile(target)
	if string(data) != "old" {
		t.Fatal("dry-run modified the target")
	}
	if f.requestCount("asset:"+result.Asset) != 0 {
		t.Fatal("dry-run downloaded the asset")
	}
}

func TestUpgradeApplies(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new-binary"))
	target := filepath.Join(t.TempDir(), "soit")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.1.0",
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.UpdateAvailable || !result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new-binary" {
		t.Fatalf("content = %q", data)
	}
}

func TestUpgradeForceReinstalls(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new-binary"))
	target := filepath.Join(t.TempDir(), "soit")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.2.0",
		Force:   true,
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.UpdateAvailable || !result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
	data, _ := os.ReadFile(target)
	if string(data) != "new-binary" {
		t.Fatalf("content = %q", data)
	}
}

func TestUpgradeUpToDateDoesNotDownload(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new-binary"))
	target := filepath.Join(t.TempDir(), "soit")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.2.0",
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.UpdateAvailable || result.Updated {
		t.Fatalf("unexpected result %#v", result)
	}
	if f.requestCount("asset:"+platformAsset("v0.2.0")) != 0 {
		t.Fatal("up-to-date upgrade downloaded the asset")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "old" {
		t.Fatal("up-to-date upgrade modified the target")
	}
}

func TestUpgradeRejectsGoRun(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new-binary"))
	target := filepath.Join(t.TempDir(), "go-build123", "soit")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.1.0",
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if err == nil || !strings.Contains(err.Error(), "go run") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUpgradePrerelease(t *testing.T) {
	f := newReleaseFixture(t, "v0.3.0-rc1", []byte("new-binary"))
	f.rel.Prerelease = true
	result, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current:    "0.2.0",
		Prerelease: true,
		Check:      true,
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.UpdateAvailable || result.Latest != "0.3.0-rc1" || !result.Prerelease {
		t.Fatalf("unexpected result %#v", result)
	}
}

func TestUpgradeChecksumMismatch(t *testing.T) {
	f := newReleaseFixture(t, "v0.2.0", []byte("new-binary"))
	name := platformAsset("v0.2.0")
	f.files[checksumsAssetName] = []byte(strings.Repeat("0", 64) + "  " + name + "\n")
	target := filepath.Join(t.TempDir(), "soit")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Upgrade(context.Background(), f.client(), UpgradeOptions{
		Current: "0.1.0",
		Target:  target,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
	})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	data, _ := os.ReadFile(target)
	if string(data) != "old" {
		t.Fatal("checksum failure modified the target")
	}
}

func TestClientDownloadLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "0123456789")
	}))
	defer srv.Close()
	c := NewClient("owner/repo", "")
	c.BaseURL = srv.URL
	_, err := c.Download(context.Background(), Asset{Name: "big", BrowserDownloadURL: srv.URL + "/big"}, 5)
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("unexpected error: %v", err)
	}
}
