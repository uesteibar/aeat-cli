// Package devinstance builds a development instance: a fake AEAT and a
// broker in development mode, with every file in one directory. Tests run
// one in this process (StartLocal); `just up` runs one as processes
// (tools/dev). It is never part of the aeat binary.
package devinstance

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/p12"
)

// Files of an instance directory.
const (
	ConfigFile      = "config.toml"  // the broker configuration
	IdentityFile    = "identity.pem" // the test identity of the broker
	ServerKeyFile   = "server.pem"   // the TLS key of the network listener
	SocketFile      = "broker.sock"
	AdminSocketFile = "admin.sock"
	ClientDir       = "client" // AEAT_CONFIG_DIR of the CLI against this instance
	FakeDir         = "fake"   // the test PKI and the manifest of the fake
	ManifestFile    = "manifest.json"
	AuditFile       = "audit.log"
	BrokerLogFile   = "broker.log"
	FakeLogFile     = "fake.log"
	CredentialsDir  = "credentials" // the credentials of a pre-production instance
	StateDir        = "state"       // STATE_DIRECTORY of the broker: the SOAP trace
)

// Users of Settings.Callers with a special meaning.
const (
	// CallerSelf is the user that runs the instance.
	CallerSelf = "$self"
	// CallerOther is a user that always exists and is not the one running
	// the instance: a caller list of only this user refuses every caller.
	CallerOther = "root"
)

// Dir is the directory of one instance.
type Dir string

func (d Dir) path(name string) string { return filepath.Join(string(d), name) }

func (d Dir) Config() string      { return d.path(ConfigFile) }
func (d Dir) Identity() string    { return d.path(IdentityFile) }
func (d Dir) ServerKey() string   { return d.path(ServerKeyFile) }
func (d Dir) Socket() string      { return d.path(SocketFile) }
func (d Dir) AdminSocket() string { return d.path(AdminSocketFile) }
func (d Dir) Client() string      { return d.path(ClientDir) }
func (d Dir) Fake() string        { return d.path(FakeDir) }
func (d Dir) Manifest() string    { return d.path(ManifestFile) }
func (d Dir) Audit() string       { return d.path(AuditFile) }
func (d Dir) BrokerLog() string   { return d.path(BrokerLogFile) }
func (d Dir) FakeLog() string     { return d.path(FakeLogFile) }
func (d Dir) Credentials() string { return d.path(CredentialsDir) }
func (d Dir) State() string       { return d.path(StateDir) }

// Settings of the broker of an instance.
type Settings struct {
	Comparecer  string        // config.ComparecerOn or Off; empty: off
	Callers     []string      // local callers; nil: CallerSelf
	AllUsers    bool          // local_all = true instead of Callers
	Rate        int           // requests per minute; 0: the default of the configuration
	AEATTimeout time.Duration // 0: the default of the AEAT client
	Network     string        // loopback ADDRESS:PORT of the network listener; empty: none
	NIFCheck    string        // config.NIFCheckOn or Off; empty: the default, on
	// NIFChecksPerHour is [nif_check] per_hour; 0: the default.
	NIFChecksPerHour int
	// CensusName is [identity] census_name; empty: the holder's name in
	// the census of the default scenario of the fake.
	CensusName string
	// Trace writes trace = "on": the broker keeps each exchange in the
	// trace folder of its state directory.
	Trace bool
	// Certificates is [certificates] request: config.CertificatesRequestOn
	// or Off; empty: the default, off.
	Certificates string
	// Preproduction writes environment = "preproduction", without [dev]:
	// the identity is a credential, the clock is the fake's, and a test
	// target sends the calls to the fake. StartLocal only.
	Preproduction bool
}

// Fake is how the broker reaches the fake AEAT.
type Fake struct {
	Endpoint string    // https URL of the services
	CA       string    // CA file of the fake
	Now      time.Time // the clock of the fake, for [dev] now
}

// BrokerConfig is the configuration file of the broker of an instance.
// self is the name of the user that runs it.
func BrokerConfig(d Dir, f Fake, s Settings, self string) []byte {
	var b strings.Builder
	if s.Trace {
		fmt.Fprintf(&b, "trace = %q\n", config.TraceOn)
	}
	if s.Preproduction {
		fmt.Fprintf(&b, "environment = %q\n", aeat.Preproduction)
	} else {
		fmt.Fprintf(&b, "environment = %q\n\n[dev]\nendpoint = %q\nca = %q\nidentity_file = %q\n%s%s\n",
			aeat.Dev, f.Endpoint, f.CA, d.Identity(), nowKey, f.Now.Format(time.RFC3339))
		if s.AEATTimeout > 0 {
			fmt.Fprintf(&b, "aeat_timeout = %q\n", s.AEATTimeout.String())
		}
	}
	comparecer := s.Comparecer
	if comparecer == "" {
		comparecer = config.ComparecerOff
	}
	fmt.Fprintf(&b, "\n[notifications]\ncomparecer = %q\n\n[callers]\n", comparecer)
	if s.AllUsers {
		b.WriteString("local_all = true\n")
	} else {
		callers := s.Callers
		if callers == nil {
			callers = []string{CallerSelf}
		}
		quoted := make([]string, len(callers))
		for i, c := range callers {
			if c == CallerSelf {
				c = self
			}
			quoted[i] = fmt.Sprintf("%q", c)
		}
		fmt.Fprintf(&b, "local = [%s]\n", strings.Join(quoted, ", "))
	}
	fmt.Fprintf(&b, "\n[listen]\nsocket = %q\nadmin_socket = %q\n", d.Socket(), d.AdminSocket())
	if s.Network != "" {
		fmt.Fprintf(&b, "network = %q\nserver_identity = %q\n", s.Network, d.ServerKey())
	}
	if s.Rate > 0 {
		fmt.Fprintf(&b, "\n[limits]\nrequests_per_minute = %d\n", s.Rate)
	}
	if s.NIFCheck != "" || s.NIFChecksPerHour > 0 {
		b.WriteString("\n[nif_check]\n")
		if s.NIFCheck != "" {
			fmt.Fprintf(&b, "enabled = %q\n", s.NIFCheck)
		}
		if s.NIFChecksPerHour > 0 {
			fmt.Fprintf(&b, "per_hour = %d\n", s.NIFChecksPerHour)
		}
	}
	if s.CensusName != "" {
		fmt.Fprintf(&b, "\n[identity]\ncensus_name = %q\n", s.CensusName)
	}
	if s.Certificates != "" {
		fmt.Fprintf(&b, "\n[certificates]\nrequest = %q\n", s.Certificates)
	}
	return []byte(b.String())
}

// fakeCensusName is the name of the holder of identity, a PEM bundle, in
// the census of the default scenario of the fake; "" when it has none.
func fakeCensusName(identity []byte) string {
	block, _ := pem.Decode(identity)
	if block == nil {
		return ""
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return fakeaeat.Default().CensusName(p12.HolderNIF(leaf))
}

// IdentityPEM is the PEM bundle the broker reads: the chain, then the
// PKCS#8 key.
func IdentityPEM(chain []*x509.Certificate, key crypto.Signer) ([]byte, error) {
	return p12.EncodePEM(chain, key)
}

// nowKey starts the line of [dev] now in the configuration of an instance:
// the only line of BrokerConfig that starts so.
const nowKey = "now = "

// setConfigNow rewrites the [dev] now of the configuration of d. The broker
// reads it only at start.
func setConfigNow(d Dir, now time.Time) error {
	b, err := os.ReadFile(d.Config())
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, nowKey) })
	if i < 0 {
		return fmt.Errorf("devinstance: %s has no [dev] now", d.Config())
	}
	lines[i] = nowKey + now.Format(time.RFC3339)
	return writePrivate(d.Config(), []byte(strings.Join(lines, "\n")))
}

// writePrivate writes a file only the owner can read.
func writePrivate(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}
