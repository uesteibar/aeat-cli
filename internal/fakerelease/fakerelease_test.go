package fakerelease

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/update"
)

func write(t *testing.T, dir, tag, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, tag), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tag, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func client(t *testing.T, s *Server) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(s.CAPEM)) {
		t.Fatal("no CA in CAPEM")
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
}

func get(t *testing.T, c *http.Client, url string) (int, []byte) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// The server serves the folders of dir as GitHub serves releases: the
// list as the API gives it, and each asset at its download URL. It reads
// the folder at each request, so a scenario can change it.
func TestServerServesTheReleasesOfAFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "v0.1.0", "aeat_linux_amd64", "old")
	write(t, dir, "v0.2.0-rc.1", "aeat_linux_amd64", "new")
	write(t, dir, "v0.2.0-rc.1", update.SumsFile, "sums")
	write(t, dir, "v0.2.0-rc.1", NotesFile, "Security: yes\n")

	s, err := Start(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := client(t, s)

	code, list := get(t, c, s.API)
	if code != http.StatusOK {
		t.Fatalf("list: HTTP %d", code)
	}
	releases, err := update.ParseReleases(bytes.NewReader(list))
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 2 {
		t.Fatalf("%d releases, want 2: %s", len(releases), list)
	}
	byTag := map[string]update.Release{}
	for _, r := range releases {
		byTag[r.Tag] = r
	}
	rc := byTag["v0.2.0-rc.1"]
	if !rc.Prerelease || !rc.Security || len(rc.Assets) != 2 || byTag["v0.1.0"].Prerelease {
		t.Fatalf("releases %+v", releases)
	}
	for _, a := range rc.Assets {
		if a.Name == "aeat_linux_amd64" {
			if code, body := get(t, c, a.URL); code != http.StatusOK || string(body) != "new" || a.Size != 3 {
				t.Errorf("download: HTTP %d %q, size %d", code, body, a.Size)
			}
		}
	}

	write(t, dir, "v0.3.0", "aeat_linux_amd64", "newest")
	if _, list = get(t, c, s.API); len(mustParse(t, list)) != 3 {
		t.Errorf("a release added later is not listed: %s", list)
	}
	if code, _ := get(t, c, s.URL+"/download/v0.1.0/../../etc/passwd"); code == http.StatusOK {
		t.Error("a path out of the folder was served")
	}
	if code, _ := get(t, c, s.URL+"/download/v9/aeat_linux_amd64"); code != http.StatusNotFound {
		t.Errorf("a missing asset: HTTP %d", code)
	}
}

func TestServeWritesTheHookAndStopsWithTheContext(t *testing.T) {
	dir, hook := t.TempDir(), filepath.Join(t.TempDir(), "hook.json")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	ready := make(chan *Server, 1)
	go func() { done <- Serve(ctx, dir, hook, func(s *Server) { ready <- s }) }()
	s := <-ready
	h, err := ReadHook(hook)
	if err != nil || h.API != s.API || h.CAPEM != s.CAPEM {
		t.Fatalf("hook %+v, %v", h, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func mustParse(t *testing.T, list []byte) []update.Release {
	t.Helper()
	r, err := update.ParseReleases(bytes.NewReader(list))
	if err != nil {
		t.Fatal(err)
	}
	return r
}
