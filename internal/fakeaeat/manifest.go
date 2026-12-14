package fakeaeat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/nif"
)

// ManifestFile is the name of the manifest in the fake's directory.
const ManifestFile = "manifest.json"

// Names of the client certificates in a manifest.
const (
	ClientRSA     = "rsa"     // valid, RSA, holder 00000001R
	ClientECDSA   = "ecdsa"   // valid, ECDSA P-256, holder 00000002W
	ClientRevoked = "revoked" // RSA, the fake answers it with a 401 fault
	ClientExpired = "expired" // ECDSA, out of date: the TLS handshake fails
)

const (
	caFile         = "ca.pem"
	expiredBefore  = 24 * time.Hour
	clientValidity = 365 * 24 * time.Hour
)

// Manifest tells other processes how to reach a running fake. It holds
// paths, URLs, the fixed test password and masked NIFs only.
type Manifest struct {
	ServiceURL string                    `json:"service_url"`
	ControlURL string                    `json:"control_url"`
	CA         string                    `json:"ca"`
	Password   string                    `json:"password"` // test password of every .p12
	Clients    map[string]ManifestClient `json:"clients"`
}

// ManifestClient is one client certificate as a .p12 file.
type ManifestClient struct {
	P12       string `json:"p12"`
	MaskedNIF string `json:"masked_nif"`
	Key       string `json:"key"`
}

// Kit is a test PKI written to a directory, with the client certificates
// the manifest names.
type Kit struct {
	PKI      *testpki.PKI
	Clients  map[string]*testpki.Client
	Manifest Manifest
	dir      string
}

type kitClient struct {
	name string
	nif  string
	key  testpki.KeyType
}

var kitClients = []kitClient{
	{ClientRSA, "00000001R", testpki.RSA},
	{ClientECDSA, "00000002W", testpki.ECDSA},
	{ClientRevoked, "00000001R", testpki.RSA},
	{ClientExpired, "00000002W", testpki.ECDSA},
}

// NewKit creates a fresh test PKI and writes the CA and the .p12 files
// into dir.
func NewKit(dir string, now time.Time) (*Kit, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p, err := testpki.New(now)
	if err != nil {
		return nil, err
	}
	k := &Kit{PKI: p, Clients: map[string]*testpki.Client{}, dir: dir}
	k.Manifest = Manifest{CA: filepath.Join(dir, caFile), Password: testpki.TestPassword, Clients: map[string]ManifestClient{}}
	if err := os.WriteFile(k.Manifest.CA, p.CAPEM(), 0o600); err != nil {
		return nil, err
	}
	for _, kc := range kitClients {
		from, to := now.Add(-time.Hour), now.Add(clientValidity)
		if kc.name == ClientExpired {
			from, to = now.Add(-2*expiredBefore), now.Add(-expiredBefore)
		}
		c, err := p.Issue(testpki.ClientOptions{NIF: kc.nif, GivenName: "NOMBRE", Surname: "APELLIDO", Key: kc.key, NotBefore: from, NotAfter: to})
		if err != nil {
			return nil, err
		}
		der, err := c.PKCS12(testpki.Modern, testpki.TestPassword)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, kc.name+".p12")
		if err := os.WriteFile(path, der, 0o600); err != nil {
			return nil, err
		}
		k.Clients[kc.name] = c
		k.Manifest.Clients[kc.name] = ManifestClient{P12: path, MaskedNIF: nif.Mask(kc.nif), Key: string(kc.key)}
	}
	return k, nil
}

// Revoked returns the clients the server must treat as revoked.
func (k *Kit) Revoked() []*testpki.Client { return []*testpki.Client{k.Clients[ClientRevoked]} }

// ManifestPath is where WriteManifest writes.
func (k *Kit) ManifestPath() string { return filepath.Join(k.dir, ManifestFile) }

// WriteManifest records the URLs of s and writes the manifest atomically.
func (k *Kit) WriteManifest(s *Server) error {
	k.Manifest.ServiceURL = s.URL()
	k.Manifest.ControlURL = s.ControlURL()
	b, err := json.MarshalIndent(k.Manifest, "", "  ")
	if err != nil {
		return err
	}
	tmp := k.ManifestPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, k.ManifestPath())
}

// ReadManifest reads a manifest written by WriteManifest.
func ReadManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("fakeaeat: manifest: %w", err)
	}
	if m.ServiceURL == "" || m.CA == "" || len(m.Clients) == 0 {
		return nil, errors.New("fakeaeat: manifest: incomplete")
	}
	return &m, nil
}
