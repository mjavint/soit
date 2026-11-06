// Package naming contains the validation rules shared by every command.
//
// Keeping validation in one place avoids shell injection through domains,
// stack names, database names or backends.
package naming

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

var (
	labelRe     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	hostLabelRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]{0,61}[a-z0-9])?$`)
	identRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,62}$`)
	dbRe        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_]{0,62}$`)
	emailRe     = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	projectRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

// Domain validates a fully qualified, lowercase DNS name.
func Domain(domain string) error {
	if domain == "" {
		return fmt.Errorf("domain is required")
	}
	if len(domain) > 253 {
		return fmt.Errorf("domain %q is too long", domain)
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return fmt.Errorf("domain %q must be fully qualified (example.com)", domain)
	}
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return fmt.Errorf("domain %q has an invalid label %q (lowercase letters, digits and hyphens only)", domain, l)
		}
	}
	return nil
}

// Subdomain returns the first label of a domain, used as stack and database name.
func Subdomain(domain string) string {
	name := strings.Split(strings.TrimSpace(domain), ".")[0]
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, "-", "_")
	return name
}

// StackName validates a stack directory name and database identifier.
func StackName(name string) error {
	if !identRe.MatchString(name) {
		return fmt.Errorf("invalid stack name %q (lowercase letters, digits and underscores, starting with a letter or digit)", name)
	}
	return nil
}

// DBName validates a PostgreSQL identifier used for a database. Existing
// databases may use uppercase letters; identifiers are always quoted.
func DBName(name string) error {
	if len(name) > 63 {
		return fmt.Errorf("database name %q exceeds 63 characters", name)
	}
	if !dbRe.MatchString(name) {
		return fmt.Errorf("invalid database name %q (letters, digits and underscores, starting with a letter or digit)", name)
	}
	return nil
}

// ProjectName validates the compose project prefix.
func ProjectName(name string) error {
	if !projectRe.MatchString(name) {
		return fmt.Errorf("invalid project name %q", name)
	}
	return nil
}

// Email validates an ACME contact address.
func Email(email string) error {
	if !emailRe.MatchString(email) {
		return fmt.Errorf("invalid email %q", email)
	}
	return nil
}

// Backend parses "host:port" (IPv6 must be bracketed).
func Backend(value string) (host string, port int, err error) {
	host, rawPort, err := net.SplitHostPort(value)
	if err != nil {
		return "", 0, fmt.Errorf("invalid backend %q, expected host:port: %w", value, err)
	}
	if host == "" {
		return "", 0, fmt.Errorf("invalid backend %q: empty host", value)
	}
	p, err := strconv.Atoi(rawPort)
	if err != nil || p < 1 || p > 65535 {
		return "", 0, fmt.Errorf("invalid backend %q: port must be 1-65535", value)
	}
	if net.ParseIP(host) == nil {
		for _, label := range strings.Split(host, ".") {
			if !hostLabelRe.MatchString(label) {
				return "", 0, fmt.Errorf("invalid backend host %q", host)
			}
		}
	}
	return host, p, nil
}

// SQLIdent returns a double-quoted identifier after validating it.
func SQLIdent(name string) (string, error) {
	if err := DBName(name); err != nil {
		return "", err
	}
	return `"` + name + `"`, nil
}

// SQLLiteral escapes a value for a single-quoted SQL literal. Callers must
// still validate the input with DBName; this is defense in depth.
func SQLLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// QuoteIdent quotes a trusted identifier such as the configured DB user.
func QuoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
