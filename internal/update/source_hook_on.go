//go:build aeattesthook

package update

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"time"
)

const hookBuild = true

// hookSource reads the fake release server of HookFile. Without the file
// it fails: a test-hook build never asks GitHub.
func hookSource(timeout time.Duration) (*Source, error) {
	data, err := os.ReadFile(HookFile)
	if err != nil {
		return nil, fmt.Errorf("test-hook build without its fake release server: %w", err)
	}
	var h Hook
	if err := json.Unmarshal(data, &h); err != nil {
		return nil, fmt.Errorf("%s: %w", HookFile, err)
	}
	u, err := url.Parse(h.API)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", HookFile, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(h.CAPEM)) {
		return nil, fmt.Errorf("%s: no CA", HookFile)
	}
	s := newSource(h.API, []string{u.Hostname()}, pool)
	s.client.Timeout = timeout
	return s, nil
}
