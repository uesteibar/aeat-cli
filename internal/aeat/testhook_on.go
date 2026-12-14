//go:build aeattesthook

package aeat

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
)

// The system tests build aeat with the aeattesthook tag. In such a build,
// pre-production always goes to the fake AEAT that HookFile names, and
// without the file it fails: it never calls the real pre-production host.
const hookBuild = true

func hookTarget() (*TestTarget, error) {
	data, err := os.ReadFile(HookFile)
	if err != nil {
		return nil, fmt.Errorf("%w: test-hook build without its fake AEAT: %v", ErrConfig, err)
	}
	var f Hook
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrConfig, HookFile, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(f.CAPEM)) {
		return nil, fmt.Errorf("%w: %s: no CA", ErrConfig, HookFile)
	}
	return &TestTarget{Endpoint: f.Endpoint, RootCAs: pool}, nil
}
