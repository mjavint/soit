package naming

import "testing"

func TestDomain(t *testing.T) {
	valid := []string{"example.com", "odoo17c.ydrsoluciones.com", "a-b.example.co"}
	for _, d := range valid {
		if err := Domain(d); err != nil {
			t.Errorf("Domain(%q) = %v", d, err)
		}
	}
	invalid := []string{"", "localhost", "Example.com", "-bad.example.com", "bad_.example.com", "a..b.com"}
	for _, d := range invalid {
		if err := Domain(d); err == nil {
			t.Errorf("Domain(%q) should fail", d)
		}
	}
}

func TestSubdomain(t *testing.T) {
	if got := Subdomain("odoo17c.ydrsoluciones.com"); got != "odoo17c" {
		t.Errorf("Subdomain = %q", got)
	}
	if got := Subdomain("my-odoo.example.com"); got != "my_odoo" {
		t.Errorf("Subdomain = %q", got)
	}
}

func TestBackend(t *testing.T) {
	host, port, err := Backend("pgadmin:80")
	if err != nil || host != "pgadmin" || port != 80 {
		t.Fatalf("Backend = %q, %d, %v", host, port, err)
	}
	if _, _, err := Backend("no-port"); err == nil {
		t.Fatal("expected an error")
	}
	if _, _, err := Backend("host:99999"); err == nil {
		t.Fatal("expected a port range error")
	}
	if _, _, err := Backend("host:0"); err == nil {
		t.Fatal("expected a port range error")
	}
	if host, _, err := Backend("my_service.internal:8080"); err != nil || host != "my_service.internal" {
		t.Fatalf("underscored service name rejected: %q, %v", host, err)
	}
	for _, bad := range []string{"bad host:80", "a..b:80", "evil;host:80", ":80", "[::1:80"} {
		if _, _, err := Backend(bad); err == nil {
			t.Errorf("Backend(%q) should fail", bad)
		}
	}
}

func TestDBNameAndQuote(t *testing.T) {
	if err := DBName("ydr_prod"); err != nil {
		t.Fatalf("DBName: %v", err)
	}
	if err := DBName("drop database"); err == nil {
		t.Fatal("invalid identifier accepted")
	}
	quoted, err := SQLIdent("ydr_prod")
	if err != nil || quoted != `"ydr_prod"` {
		t.Fatalf("SQLIdent = %q, %v", quoted, err)
	}
	if got := SQLLiteral("a'b"); got != "'a''b'" {
		t.Fatalf("SQLLiteral = %q", got)
	}
}
