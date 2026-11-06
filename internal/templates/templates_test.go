package templates

import (
	"strings"
	"testing"
)

func TestRenderStackCompose(t *testing.T) {
	out, err := Render("stack-compose.yml", StackData{
		ProjectName:  "odoo-infra",
		Name:         "demo",
		OdooVersion:  "17.0",
		PostgresUser: "odoo",
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"# managed-by: soit",
		"name: odoo-infra-demo",
		"image: odoo:17.0",
		"PASSWORD: ${POSTGRES_PASSWORD}",
		"name: odoo-infra_shared",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Admin1234") {
		t.Error("template must not contain a hardcoded password")
	}
}

func TestRenderServiceNginx(t *testing.T) {
	out, err := Render("nginx-service-tls", NginxServiceData{
		Domain:       "pgadmin.example.com",
		CertName:     "pgadmin.example.com",
		BackendHost:  "pgadmin",
		BackendPort:  80,
		BasicAuth:    true,
		HTPasswdPath: "/etc/nginx/conf.d/.htpasswd",
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"server_name pgadmin.example.com",
		`set $svc_backend "pgadmin:80";`,
		"auth_basic",
		"/etc/nginx/conf.d/.htpasswd",
		"Strict-Transport-Security",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "odoo-pgadmin") {
		t.Error("backend must not be prefixed with odoo-")
	}
}

func TestRenderOdooConf(t *testing.T) {
	out, err := Render("odoo.conf", OdooConfData{
		Database:     "demo",
		PostgresUser: "odoo",
		AddonsPath:   "/addons",
		AdminPasswd:  "secret",
		Workers:      4,
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(out)
	for _, want := range []string{"db_name = demo", "admin_passwd = secret", "workers = 4", "proxy_mode = True"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestRenderCronQuotesPaths(t *testing.T) {
	out, err := Render("cert-reload.cron", CronData{
		Binary:       "/opt/my tools/soit",
		Root:         "/srv/my root",
		LogPath:      "/srv/my root/.soit/logs/cert-reload.log",
		EveryMinutes: 15,
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"*/15 * * * * root",
		`mkdir -p '/srv/my root/.soit/logs'`,
		`'/opt/my tools/soit' cert reload-if-changed`,
		`--root '/srv/my root'`,
		`>> '/srv/my root/.soit/logs/cert-reload.log' 2>&1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestRenderUnknownTemplate(t *testing.T) {
	if _, err := Render("does-not-exist", nil); err == nil {
		t.Fatal("expected an error")
	}
}
