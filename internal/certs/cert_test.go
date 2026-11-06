package certs

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCert(t *testing.T, dir, name string, dnsNames []string, notAfter time.Time) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(dir, name)
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(live, ChainName))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndCovers(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "example.com", []string{"example.com", "*.example.com"}, time.Now().Add(60*24*time.Hour))
	cert, err := Load(dir, "example.com")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cert.DaysLeft < 50 {
		t.Errorf("DaysLeft = %d, want ~59", cert.DaysLeft)
	}
	if !cert.Covers("example.com") {
		t.Error("must cover the exact domain")
	}
	if !cert.Covers("api.example.com") {
		t.Error("must cover one-label wildcard")
	}
	if cert.Covers("a.b.example.com") {
		t.Error("wildcard must not cover two labels")
	}
	if cert.Covers("example.org") {
		t.Error("must not cover another domain")
	}
	if !cert.ExpiresWithin(90*24*time.Hour, time.Now()) {
		t.Error("expected renewal window hit")
	}
}

func TestListSkipsBrokenEntries(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "good", []string{"good.example.com"}, time.Now().Add(10*24*time.Hour))
	if err := os.MkdirAll(filepath.Join(dir, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	list, err := List(dir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].Name != "good" {
		t.Fatalf("List = %+v", list)
	}
	max, err := MaxModTime(dir)
	if err != nil {
		t.Fatal(err)
	}
	if max.IsZero() {
		t.Fatal("MaxModTime is zero")
	}
}

func TestFindFallsBackToCoveringCertificate(t *testing.T) {
	dir := t.TempDir()
	writeCert(t, dir, "shared", []string{"shared.example.com", "*.shared.example.com"}, time.Now().Add(60*24*time.Hour))

	cert, err := Find(dir, "api.shared.example.com")
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if cert.Name != "shared" {
		t.Fatalf("Find returned %q, want shared", cert.Name)
	}
	if _, err := Find(dir, "other.example.com"); err == nil {
		t.Fatal("expected an error when no certificate covers the domain")
	}
}

func TestExpiresWithin(t *testing.T) {
	c := &Cert{NotAfter: time.Now().Add(10 * 24 * time.Hour)}
	if !c.ExpiresWithin(RenewalWindow, time.Now()) {
		t.Fatal("10 days must be inside the 30-day window")
	}
	if c.ExpiresWithin(5*24*time.Hour, time.Now()) {
		t.Fatal("10 days must be outside a 5-day window")
	}
}
