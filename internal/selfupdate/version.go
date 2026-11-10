package selfupdate

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

var gitDescribeRe = regexp.MustCompile(`^(.+)-[0-9]+-g[0-9a-fA-F]+$`)

// NormalizeVersion removes surrounding whitespace and a single leading "v".
// Release tags use "v0.1.0" while the binary reports "0.1.0"; both are
// normalized before comparison and asset selection.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	return strings.TrimPrefix(v, "v")
}

// IsDev reports whether v is a development or otherwise non-semver version.
func IsDev(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "dev", "none", "unknown", "(devel)":
		return true
	}
	return !semver.IsValid("v" + NormalizeVersion(v))
}

// comparableVersion turns git describe output ("0.1.0-3-gabc123", optionally
// with "-dirty") into the base version ("0.1.0"). Without this, a local build
// after v0.1.0 would look like a prerelease and `soit upgrade --check` would
// offer to reinstall v0.1.0.
func comparableVersion(v string) string {
	v = strings.TrimSuffix(NormalizeVersion(v), "-dirty")
	if match := gitDescribeRe.FindStringSubmatch(v); match != nil {
		return match[1]
	}
	return v
}

// Compare compares two versions using semantic version precedence. It returns
// -1 when current is older than latest, 0 when they are equivalent and 1 when
// current is newer. Build metadata is ignored by semver.Compare.
//
// A development or invalid current version is treated as older than any valid
// release, so `soit upgrade` can replace a locally built binary.
func Compare(current, latest string) (int, error) {
	latestSemver := "v" + NormalizeVersion(latest)
	if !semver.IsValid(latestSemver) {
		return 0, fmt.Errorf("invalid release version %q", latest)
	}
	currentSemver := "v" + comparableVersion(current)
	if !semver.IsValid(currentSemver) {
		return -1, nil
	}
	return semver.Compare(currentSemver, latestSemver), nil
}

// IsNewer reports whether latest is newer than current.
func IsNewer(current, latest string) bool {
	cmp, err := Compare(current, latest)
	return err == nil && cmp < 0
}
