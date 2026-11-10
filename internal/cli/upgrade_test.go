package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/ydrsoluciones/soit/internal/selfupdate"
	"github.com/ydrsoluciones/soit/internal/ui"
)

func fakeUpgradeServer(t *testing.T, tag string) *httptest.Server {
	t.Helper()
	asset := fmt.Sprintf("soit_%s_%s_%s.tar.gz", selfupdate.NormalizeVersion(tag), runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/mjavint/soit/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(selfupdate.Release{
			TagName: tag,
			Assets: []selfupdate.Asset{
				{Name: "checksums.txt"},
				{Name: asset},
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUpgradeCheckExitCode(t *testing.T) {
	srv := fakeUpgradeServer(t, "v9.9.9")
	t.Setenv("SOIT_UPDATE_API_URL", srv.URL)

	root := NewRootCmd("0.1.0", "test", "test")
	root.SetArgs([]string{"upgrade", "--check"})
	err := root.Execute()
	var exitErr *ui.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected an ExitError, got %v", err)
	}
	if exitErr.Code != ui.ExitDrift {
		t.Fatalf("exit code = %d, want %d", exitErr.Code, ui.ExitDrift)
	}
}

func TestUpgradeCheckUpToDateExitCode(t *testing.T) {
	srv := fakeUpgradeServer(t, "v0.1.0")
	t.Setenv("SOIT_UPDATE_API_URL", srv.URL)

	root := NewRootCmd("0.1.0", "test", "test")
	root.SetArgs([]string{"upgrade", "--check"})
	if err := root.Execute(); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
}

func TestUpgradeRejectsInvalidOutput(t *testing.T) {
	root := NewRootCmd("0.1.0", "test", "test")
	root.SetArgs([]string{"upgrade", "--check", "-o", "yaml"})
	err := root.Execute()
	var exitErr *ui.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != ui.ExitUsage {
		t.Fatalf("expected usage error, got %v", err)
	}
}
