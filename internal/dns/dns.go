// Package dns verifies that a domain resolves to the server running soit.
package dns

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

var DefaultProviders = []string{
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
	"https://icanhazip.com",
}

type Verifier struct {
	Resolver  *net.Resolver
	Client    *http.Client
	Providers []string
}

func New(timeout time.Duration) *Verifier {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	return &Verifier{
		Resolver:  net.DefaultResolver,
		Client:    &http.Client{Timeout: timeout},
		Providers: DefaultProviders,
	}
}

// Lookup resolves A and AAAA records for domain.
func (v *Verifier) Lookup(ctx context.Context, domain string) ([]string, error) {
	resolver := v.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupHost(ctx, domain)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range addrs {
		if seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	sort.Strings(out)
	return out, nil
}

// PublicIP discovers the server's public address using the configured
// providers, in order.
func (v *Verifier) PublicIP(ctx context.Context) (string, error) {
	var lastErr error
	for _, provider := range v.Providers {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "soit")
		resp, err := v.Client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%s returned %s", provider, resp.Status)
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(string(body)))
		if ip == nil {
			lastErr = fmt.Errorf("%s returned an invalid IP", provider)
			continue
		}
		return ip.String(), nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no public IP providers configured")
	}
	return "", fmt.Errorf("cannot determine public IP: %w (set SOIT_PUBLIC_IP or pass --public-ip)", lastErr)
}

type Check struct {
	Domain   string   `json:"domain"`
	Expected string   `json:"expected"`
	Resolved []string `json:"resolved"`
	Match    bool     `json:"match"`
}

// Check compares the domain's records with expected. A single matching record
// is enough, so rotating or dual-stack DNS keeps working.
func (v *Verifier) Check(ctx context.Context, domain, expected string) (Check, error) {
	resolved, err := v.Lookup(ctx, domain)
	if err != nil {
		return Check{Domain: domain, Expected: expected}, fmt.Errorf("DNS lookup for %s failed: %w", domain, err)
	}
	result := Check{Domain: domain, Expected: expected, Resolved: resolved}
	if len(resolved) == 0 {
		return result, fmt.Errorf("%s has no A/AAAA records", domain)
	}
	want := net.ParseIP(expected)
	if want == nil {
		return result, fmt.Errorf("invalid expected IP %q", expected)
	}
	for _, raw := range resolved {
		if ip := net.ParseIP(raw); ip != nil && ip.Equal(want) {
			result.Match = true
			return result, nil
		}
	}
	return result, fmt.Errorf("%s resolves to %s but the server is %s (create/update the DNS record and wait for propagation)",
		domain, strings.Join(resolved, ", "), expected)
}
