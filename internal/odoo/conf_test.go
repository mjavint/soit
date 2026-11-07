package odoo

import (
	"strings"
	"testing"
)

const sample = `# my custom header
[options]
addons_path = /usr/lib/python3/dist-packages/odoo/addons
db_host = db
db_name = old_db
db_user = odoo
; keep this comment
workers = 4

[other]
key = value
`

func TestGetKey(t *testing.T) {
	if got, ok := GetKey([]byte(sample), "options", "db_name"); !ok || got != "old_db" {
		t.Fatalf("GetKey = %q, %v", got, ok)
	}
	if _, ok := GetKey([]byte(sample), "options", "missing"); ok {
		t.Fatal("missing key reported as present")
	}
}

func TestSetKeyPreservesEverythingElse(t *testing.T) {
	out, changed := SetKey([]byte(sample), "options", "db_name", "new_db")
	if !changed {
		t.Fatal("expected a change")
	}
	text := string(out)
	if !strings.Contains(text, "db_name = new_db") {
		t.Errorf("value not replaced:\n%s", text)
	}
	for _, want := range []string{"# my custom header", "; keep this comment", "workers = 4", "[other]", "key = value"} {
		if !strings.Contains(text, want) {
			t.Errorf("lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "old_db") {
		t.Error("old value still present")
	}
}

func TestSetKeyNoChange(t *testing.T) {
	_, changed := SetKey([]byte(sample), "options", "db_name", "old_db")
	if changed {
		t.Fatal("identical value must not report a change")
	}
}

func TestSetKeysAppliesMultipleKeys(t *testing.T) {
	out, changed := SetKeys([]byte(sample), "options", [][2]string{
		{"db_name", "new_db"},
		{"logfile", "/dev/stdout"},
	})
	if !changed {
		t.Fatal("expected a change")
	}
	text := string(out)
	for _, want := range []string{"db_name = new_db", "logfile = /dev/stdout", "; keep this comment", "[other]"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
}

func TestSetKeyInsertsMissingKey(t *testing.T) {
	out, changed := SetKey([]byte(sample), "options", "admin_passwd", "abc123")
	if !changed {
		t.Fatal("expected a change")
	}
	text := string(out)
	if !strings.Contains(text, "admin_passwd = abc123") {
		t.Fatalf("key not inserted:\n%s", text)
	}
	if strings.Index(text, "admin_passwd") > strings.Index(text, "[other]") {
		t.Error("key was inserted in the wrong section")
	}
}

func TestSetKeyCreatesSection(t *testing.T) {
	out, changed := SetKey([]byte(""), "options", "db_name", "x")
	if !changed {
		t.Fatal("expected a change")
	}
	text := string(out)
	if !strings.Contains(text, "[options]") || !strings.Contains(text, "db_name = x") {
		t.Fatalf("section not created:\n%s", text)
	}
}

func TestValidate(t *testing.T) {
	if err := Validate([]byte(sample)); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := Validate([]byte("[options]\ndb_name = x\n")); err == nil {
		t.Fatal("expected validation error")
	}
}
