package update

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const (
	// Repository publishes the releases.
	Repository = "uesteibar/aeat-cli"
	// releasesPath is the release list in the GitHub API.
	releasesPath = "repos/" + Repository + "/releases"
	// ReleasesURL is where aeat reads the release list, without login.
	ReleasesURL = "https://api.github.com/" + releasesPath

	// Size limits of each download.
	MaxList   = 1 << 20
	MaxBinary = 64 << 20
	MaxSums   = 4 << 10

	maxRedirects = 5
	perPage      = "?per_page=100"
)

// GitHubHosts are the only hosts aeat downloads a release from: the API,
// github.com, and the hosts GitHub redirects release assets to. A redirect
// to any other host, or to anything but HTTPS, fails.
var GitHubHosts = []string{
	"api.github.com",
	"github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
}

// HookFile names the fake release server of a test-hook build: the URL of
// its release list and the CA of its certificate. A release build never
// reads it.
const HookFile = "/etc/aeat-test-release.json"

// Hook is the content of HookFile.
type Hook struct {
	API   string `json:"api"`
	CAPEM string `json:"ca_pem"`
}

var (
	ErrHost     = errors.New("refused: not HTTPS on a GitHub release host")
	ErrTooLarge = errors.New("download larger than its limit")
	ErrNotFound = errors.New("not found")
)

// Source reads releases over HTTPS from the allowed hosts.
type Source struct {
	api    string
	hosts  []string
	client *http.Client
}

// NewSource is the release source of this build: GitHub in a release
// build; in a test-hook build, the fake release server of HookFile, and
// never GitHub.
func NewSource(timeout time.Duration) (*Source, error) {
	if hookBuild {
		return hookSource(timeout)
	}
	s := newSource(ReleasesURL, GitHubHosts, nil)
	s.client.Timeout = timeout
	return s, nil
}

func newSource(api string, hosts []string, roots *x509.CertPool) *Source {
	s := &Source{api: api, hosts: hosts}
	s.client = &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return s.allowed(req.URL)
		},
	}
	return s
}

func (s *Source) allowed(u *url.URL) error {
	if u.Scheme != "https" || !slices.Contains(s.hosts, u.Hostname()) {
		return fmt.Errorf("%w: %s://%s", ErrHost, u.Scheme, u.Host)
	}
	return nil
}

// Releases lists the published releases.
func (s *Source) Releases(ctx context.Context) ([]Release, error) {
	data, err := s.get(ctx, s.api+perPage, "application/vnd.github+json", MaxList)
	if err != nil {
		return nil, err
	}
	return ParseReleases(bytes.NewReader(data))
}

// Download reads an asset, at most limit bytes.
func (s *Source) Download(ctx context.Context, a Asset, limit int64) ([]byte, error) {
	if a.Size > limit {
		return nil, fmt.Errorf("%w: %s, %d bytes", ErrTooLarge, a.Name, a.Size)
	}
	return s.get(ctx, a.URL, "application/octet-stream", limit)
}

func (s *Source) get(ctx context.Context, raw, accept string, limit int64) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := s.allowed(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: HTTP %d", u.Host, resp.StatusCode)
	}
	return readLimited(resp.Body, limit)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
	}
	return data, nil
}
