package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	// DefaultRepo is the GitHub repository that publishes SOIT releases.
	DefaultRepo = "mjavint/soit"
	// DefaultAPIBaseURL is the public GitHub API. It can be overridden for
	// GitHub Enterprise or tests.
	DefaultAPIBaseURL = "https://api.github.com"

	checksumsAssetName = "checksums.txt"
	// MaxAssetSize bounds downloads so a bad response cannot exhaust memory.
	MaxAssetSize int64 = 200 << 20
	// MaxChecksumsSize bounds checksums.txt downloads.
	MaxChecksumsSize int64 = 1 << 20
)

var (
	// ErrNotFound marks a missing release or asset.
	ErrNotFound = errors.New("not found")
	// ErrChecksumMismatch marks a downloaded asset that does not match the
	// published SHA-256 checksum.
	ErrChecksumMismatch = errors.New("checksum mismatch")
)

// Release is the subset of the GitHub Releases API that SOIT needs.
type Release struct {
	TagName    string  `json:"tag_name"`
	Name       string  `json:"name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Asset is a downloadable file attached to a release.
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// Client talks to the GitHub Releases API.
type Client struct {
	Repo       string
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	UserAgent  string
}

// NewClient builds a client for repo. An empty repo uses DefaultRepo. token is
// optional; when set it raises the API rate limit and enables private repos.
func NewClient(repo, token string) *Client {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = DefaultRepo
	}
	return &Client{
		Repo:       repo,
		BaseURL:    DefaultAPIBaseURL,
		Token:      strings.TrimSpace(token),
		HTTPClient: &http.Client{Timeout: 5 * time.Minute},
		UserAgent:  "soit-selfupdate",
	}
}

func (c *Client) validate() error {
	if c == nil {
		return errors.New("nil self-update client")
	}
	parts := strings.Split(c.Repo, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return fmt.Errorf("invalid repository %q (expected owner/name)", c.Repo)
	}
	return nil
}

func (c *Client) apiURL(suffix string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultAPIBaseURL
	}
	return base + "/repos/" + c.Repo + suffix
}

type apiError struct {
	Message          string `json:"message"`
	DocumentationURL string `json:"documentation_url"`
}

func (c *Client) get(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	if c == nil {
		return nil, errors.New("nil self-update client")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	message := strings.TrimSpace(string(body))
	var apiErr apiError
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Message != "" {
		message = apiErr.Message
	}
	if message == "" {
		message = resp.Status
	}
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, message)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, fmt.Errorf("GitHub API rate limit or access denied (%s): %s", resp.Status, message)
	default:
		return nil, fmt.Errorf("GitHub API %s: %s", resp.Status, message)
	}
}

func (c *Client) getJSON(ctx context.Context, rawURL string, dst any) error {
	resp, err := c.get(ctx, rawURL, "application/vnd.github+json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(dst); err != nil {
		return fmt.Errorf("decode GitHub response: %w", err)
	}
	return nil
}

// Latest returns the newest release. By default it asks GitHub for the latest
// stable release; with includePrerelease it lists releases and returns the
// newest published one, including prereleases.
func (c *Client) Latest(ctx context.Context, includePrerelease bool) (Release, error) {
	if err := c.validate(); err != nil {
		return Release{}, err
	}
	if !includePrerelease {
		var rel Release
		if err := c.getJSON(ctx, c.apiURL("/releases/latest"), &rel); err != nil {
			return Release{}, err
		}
		if rel.Draft {
			return Release{}, fmt.Errorf("latest release %s is a draft", rel.TagName)
		}
		return rel, nil
	}

	var releases []Release
	if err := c.getJSON(ctx, c.apiURL("/releases?per_page=30"), &releases); err != nil {
		return Release{}, err
	}
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		return rel, nil
	}
	return Release{}, errors.New("no published releases found")
}

// ReleaseByTag returns one release. It accepts both "0.2.0" and "v0.2.0" and
// retries the other spelling when GitHub answers 404.
func (c *Client) ReleaseByTag(ctx context.Context, tag string) (Release, error) {
	if err := c.validate(); err != nil {
		return Release{}, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return Release{}, errors.New("empty release version")
	}
	candidates := []string{tag}
	if strings.HasPrefix(tag, "v") {
		candidates = append(candidates, strings.TrimPrefix(tag, "v"))
	} else {
		candidates = append(candidates, "v"+tag)
	}

	var firstErr error
	for _, candidate := range candidates {
		var rel Release
		err := c.getJSON(ctx, c.apiURL("/releases/tags/"+url.PathEscape(candidate)), &rel)
		if err == nil {
			if rel.Draft {
				return Release{}, fmt.Errorf("release %s is a draft", candidate)
			}
			return rel, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return Release{}, err
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return Release{}, firstErr
}

// SelectAsset picks the archive that matches the requested platform. The
// expected GoReleaser name is soit_<version>_<os>_<arch>.tar.gz for Unix and
// soit_<version>_<os>_<arch>.zip for Windows. Suffix matching keeps older
// naming schemes working when there is a single candidate.
func SelectAsset(rel Release, goos, goarch string) (Asset, error) {
	version := NormalizeVersion(rel.TagName)
	if version == "" {
		version = NormalizeVersion(rel.Name)
	}
	if version == "" {
		return Asset{}, fmt.Errorf("release has no tag or name")
	}

	exts := assetExtensions(goos)
	for _, ext := range exts {
		want := fmt.Sprintf("soit_%s_%s_%s%s", version, goos, goarch, ext)
		for _, asset := range rel.Assets {
			if asset.Name == want {
				return asset, nil
			}
		}
	}

	var matches []Asset
	for _, ext := range exts {
		suffix := fmt.Sprintf("_%s_%s%s", goos, goarch, ext)
		for _, asset := range rel.Assets {
			if strings.HasPrefix(asset.Name, "soit_") && strings.HasSuffix(asset.Name, suffix) {
				matches = append(matches, asset)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			want := fmt.Sprintf("soit_%s_%s_%s%s", version, goos, goarch, ext)
			return Asset{}, fmt.Errorf("release %s has multiple assets for %s/%s; expected %s", rel.TagName, goos, goarch, want)
		}
	}
	want := fmt.Sprintf("soit_%s_%s_%s%s", version, goos, goarch, exts[0])
	return Asset{}, fmt.Errorf("release %s has no asset %s (available: %s)", rel.TagName, want, assetNames(rel.Assets))
}

func assetExtensions(goos string) []string {
	if goos == "windows" {
		return []string{".zip", ".tar.gz"}
	}
	return []string{".tar.gz", ".zip"}
}

// FindAsset returns the asset with the exact name.
func FindAsset(rel Release, name string) (Asset, bool) {
	for _, asset := range rel.Assets {
		if asset.Name == name {
			return asset, true
		}
	}
	return Asset{}, false
}

// ParseChecksums parses both GNU ("hash  file") and BSD
// ("SHA256 (file) = hash") checksum files.
func ParseChecksums(data []byte) map[string]string {
	sums := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "SHA256 (") {
			end := strings.Index(line, ") = ")
			if end <= len("SHA256 (") {
				continue
			}
			name := strings.TrimSpace(line[len("SHA256 ("):end])
			sum := strings.TrimSpace(line[end+len(") = "):])
			if isSHA256(sum) {
				sums[path.Base(name)] = strings.ToLower(sum)
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isSHA256(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		sums[path.Base(name)] = sum
	}
	return sums
}

func isSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

// Download fetches an asset with a size limit.
func (c *Client) Download(ctx context.Context, asset Asset, max int64) ([]byte, error) {
	if strings.TrimSpace(asset.BrowserDownloadURL) == "" {
		return nil, fmt.Errorf("asset %s has no download URL", asset.Name)
	}
	if max <= 0 {
		max = MaxAssetSize
	}
	resp, err := c.get(ctx, asset.BrowserDownloadURL, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > max {
		return nil, fmt.Errorf("asset %s is too large (%d bytes, limit %d)", asset.Name, resp.ContentLength, max)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", asset.Name, err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("asset %s exceeds the %d byte limit", asset.Name, max)
	}
	return data, nil
}

// DownloadVerified downloads an asset and verifies its SHA-256 against the
// release's checksums.txt. Verification is mandatory: a release without
// checksums is rejected instead of installing an unverified binary.
func (c *Client) DownloadVerified(ctx context.Context, rel Release, asset Asset) ([]byte, error) {
	checksumsAsset, ok := FindAsset(rel, checksumsAssetName)
	if !ok {
		return nil, fmt.Errorf("release %s does not publish %s; refusing to install an unverified binary", rel.TagName, checksumsAssetName)
	}
	checksumsData, err := c.Download(ctx, checksumsAsset, MaxChecksumsSize)
	if err != nil {
		return nil, fmt.Errorf("download checksums: %w", err)
	}
	sums := ParseChecksums(checksumsData)
	expected := sums[asset.Name]
	if expected == "" {
		return nil, fmt.Errorf("%s does not contain a checksum for %s", checksumsAssetName, asset.Name)
	}

	data, err := c.Download(ctx, asset, MaxAssetSize)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, expected) {
		return nil, fmt.Errorf("%w for %s: expected %s, got %s", ErrChecksumMismatch, asset.Name, expected, actual)
	}
	return data, nil
}

func assetNames(assets []Asset) string {
	if len(assets) == 0 {
		return "none"
	}
	names := make([]string, 0, len(assets))
	for _, asset := range assets {
		names = append(names, asset.Name)
	}
	return strings.Join(names, ", ")
}
