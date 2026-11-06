// Package certs reads X.509 certificates and drives certbot through compose.
package certs

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	RenewalWindow = 30 * 24 * time.Hour
	ChainName     = "fullchain.pem"
)

type Cert struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	DaysLeft  int       `json:"days_left"`
	Issuer    string    `json:"issuer"`
	ModTime   time.Time `json:"mod_time"`
}

// Load reads and parses live/<name>/fullchain.pem.
func Load(liveDir, name string) (*Cert, error) {
	path := filepath.Join(liveDir, name, ChainName)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("%s does not contain a PEM certificate", path)
	}
	parsed, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return newCert(name, path, parsed, info.ModTime()), nil
}

func newCert(name, path string, parsed *x509.Certificate, mod time.Time) *Cert {
	seen := map[string]bool{}
	var domains []string
	add := func(d string) {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		domains = append(domains, d)
	}
	if parsed.Subject.CommonName != "" {
		add(parsed.Subject.CommonName)
	}
	for _, d := range parsed.DNSNames {
		add(d)
	}
	sort.Strings(domains)
	return &Cert{
		Name:      name,
		Path:      path,
		Domains:   domains,
		NotBefore: parsed.NotBefore,
		NotAfter:  parsed.NotAfter,
		DaysLeft:  int(time.Until(parsed.NotAfter).Hours() / 24),
		Issuer:    parsed.Issuer.CommonName,
		ModTime:   mod,
	}
}

// Covers reports whether the certificate is valid for domain, including
// single-label wildcards.
func (c *Cert) Covers(domain string) bool {
	domain = strings.ToLower(domain)
	for _, d := range c.Domains {
		if d == domain {
			return true
		}
		if strings.HasPrefix(d, "*.") {
			suffix := d[1:] // ".example.com"
			if strings.HasSuffix(domain, suffix) {
				rest := strings.TrimSuffix(domain, suffix)
				if rest != "" && !strings.Contains(rest, ".") {
					return true
				}
			}
		}
	}
	return false
}

func (c *Cert) ExpiresWithin(window time.Duration, now time.Time) bool {
	return c.NotAfter.Sub(now) <= window
}

// Find returns the certificate named after domain when it exists, otherwise
// the first certificate that covers the domain. This lets stacks reuse a
// shared or wildcard certificate instead of issuing a duplicate one.
func Find(liveDir, domain string) (*Cert, error) {
	if domain == "" {
		return nil, fmt.Errorf("no domain given")
	}
	if c, err := Load(liveDir, domain); err == nil {
		return c, nil
	}
	list, err := List(liveDir)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.Covers(domain) {
			return c, nil
		}
	}
	return nil, fmt.Errorf("no certificate covers %s", domain)
}

// List returns every readable certificate under live/. Invalid entries are
// skipped so a broken symlink does not hide the rest.
func List(liveDir string) ([]*Cert, error) {
	entries, err := os.ReadDir(liveDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*Cert
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		c, err := Load(liveDir, e.Name())
		if err != nil {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// MaxModTime returns the newest fullchain.pem mtime, used to detect renewals.
func MaxModTime(liveDir string) (time.Time, error) {
	certs, err := List(liveDir)
	if err != nil {
		return time.Time{}, err
	}
	var max time.Time
	for _, c := range certs {
		if c.ModTime.After(max) {
			max = c.ModTime
		}
	}
	return max, nil
}
