// Package broker is the process that holds the certificate. It answers its
// callers on a Unix socket and, when configured, on a network listener with
// mutual TLS, and calls the AEAT for them within its policy. Every request
// leaves one line in the audit log.
package broker

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// The identity of the broker in production is a systemd credential, in the
// directory that CREDENTIALS_DIRECTORY names: CredentialName holds the PEM
// bundle of a key in memory, KeyCredential the TPM key file of a key in
// the TPM. KeyAuthCredential holds the TPM auth value of an agent broker.
const (
	CredentialName    = "aeat-cert"
	KeyCredential     = "aeat-key"
	KeyAuthCredential = "aeat-key-auth"
	envCredentials    = "CREDENTIALS_DIRECTORY"
)

// Options of a Broker.
type Options struct {
	ConfigPath string
	Lookup     config.LookupUser   // user names to IDs; nil: the system users
	Getenv     func(string) string // nil: os.Getenv
	Audit      io.Writer           // one JSON line per request; nil: standard output
	Log        io.Writer           // errors and reloads; nil: standard error
	Version    string
	Clock      func() time.Time // the real clock; nil: time.Now
	// AEATTestTarget is a fake AEAT for the pre-production calls of a
	// test. The AEAT client refuses it outside a test binary.
	AEATTestTarget *aeat.TestTarget
	// OpenTPM opens the TPM of a key in the TPM; nil: /dev/tpmrm0, or in
	// a build with the aeattesthook tag the device SYSTEMD_TPM2_DEVICE names.
	OpenTPM tpmkey.Opener
}

// Broker serves the callers of one certificate.
type Broker struct {
	opts     Options
	identity *p12.Identity
	holder   string // NIF of the certificate: the only NIF the broker asks for; never written out
	aeat     *aeat.Client
	server   *tls.Certificate // key of the network listener; nil without one
	serverFP []byte           // fingerprint of the server key, for request codes
	audit    *auditLog
	log      *log.Logger

	enrollments  *enrollments
	nifChecks    *nifChecks
	certCount    *nifChecks    // the certificate requests of the last day
	certRecords  *certRecords  // the certificate requests, for downloads
	sedeMu       sync.Mutex    // one Sede request or download at a time
	kept         *kept         // passwords a human broker keeps, by caller
	authThrottle *authThrottle // wrong-password backoff, by caller
	authCheckMu  sync.Mutex    // serializes lockout check + password verification

	activationStart int    // first file descriptor of socket activation
	adminUID        uint32 // the user of the broker: it may use the admin socket, as root may
	onCallerGone    func() // a test waits for it; nil outside tests

	traceMu sync.Mutex // one trace file at a time

	mu          sync.Mutex
	cfg         *config.Config
	limits      *limiter
	boundSocket string // the caller socket, when the broker bound it itself
}

// New loads the configuration and the identity. It refuses to start when
// either is unsafe or incomplete.
func New(opts Options) (*Broker, error) {
	if opts.Lookup == nil {
		opts.Lookup = config.SystemUsers
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Audit == nil {
		opts.Audit = os.Stdout
	}
	if opts.Log == nil {
		opts.Log = os.Stderr
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	cfg, err := config.Load(opts.ConfigPath, opts.Lookup)
	if err != nil {
		return nil, err
	}
	if opts.OpenTPM == nil {
		dev, err := tpmkey.DeviceFromEnv(opts.Getenv)
		if err != nil {
			return nil, fmt.Errorf("broker: %w", err)
		}
		opts.OpenTPM = dev.Opener()
	}
	// The identity is checked against the real clock: the fixed date of a
	// dev configuration is for the AEAT logic only.
	var id *p12.Identity
	switch cfg.Key.Storage {
	case config.KeyStorageTPM:
		id, err = loadTPMIdentity(cfg, opts.Getenv, opts.OpenTPM, opts.Clock())
	case config.KeyStorageKeychain:
		id, err = loadKeychainIdentity(cfg, opts.Getenv, opts.Clock())
	default:
		id, err = loadIdentity(cfg, opts.Getenv, opts.Clock())
	}
	if err != nil {
		return nil, err
	}
	holder := p12.HolderNIF(id.Leaf())
	if holder == "" {
		return nil, errors.New("broker: the certificate has no NIF")
	}
	// The client is made before the broker it traces for; no call runs
	// before New returns.
	var b *Broker
	client, err := newAEATClient(cfg, id, opts.AEATTestTarget, func(ex aeat.Exchange) { b.trace(ex) })
	if err != nil {
		return nil, err
	}
	logger := log.New(opts.Log, "aeat-broker: ", 0)
	b = &Broker{
		opts:            opts,
		identity:        id,
		holder:          holder,
		aeat:            client,
		audit:           &auditLog{w: opts.Audit, errs: logger, now: opts.Clock},
		log:             logger,
		activationStart: listenFDsStart,
		adminUID:        uint32(os.Geteuid()),
		cfg:             cfg,
		limits:          newLimiter(cfg.RequestsPerMinute),
		enrollments:     newEnrollments(),
		nifChecks:       newNIFChecks(opts.Getenv),
		certCount:       newCounter(opts.Getenv, CertificateCountFile),
		certRecords:     newCertRecords(opts.Getenv),
		kept:            newKept(),
		authThrottle:    newAuthThrottle(),
	}
	if cfg.Listen.Network != "" {
		path := cfg.Listen.ServerIdentity
		if name, ok := cfg.Listen.ServerCredential(); ok {
			if path, err = credentialPath(opts.Getenv, name); err != nil {
				return nil, err
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("broker: server identity: %w", err)
		}
		server, err := selfsigned.Load(data)
		if err != nil {
			return nil, fmt.Errorf("broker: server identity %s: %w", cfg.Listen.ServerIdentity, err)
		}
		b.server = &server
		b.serverFP = proto.Fingerprint(server.Leaf)
	}
	return b, nil
}

func loadIdentity(cfg *config.Config, getenv func(string) string, now time.Time) (*p12.Identity, error) {
	path, err := identityPath(cfg, getenv, CredentialName)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	id, err := p12.LoadPEM(data, now)
	if err != nil {
		return nil, fmt.Errorf("broker: identity %s: %w", path, err)
	}
	return id, nil
}

// loadTPMIdentity reads the TPM key file. An agent broker signs with the
// auth value of its credential; a human broker with the one of each call.
func loadTPMIdentity(cfg *config.Config, getenv func(string) string, open tpmkey.Opener, now time.Time) (*p12.Identity, error) {
	path, err := identityPath(cfg, getenv, KeyCredential)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	chain, blob, err := tpmkey.DecodeFile(data)
	if err != nil {
		return nil, fmt.Errorf("broker: identity %s: %w", path, err)
	}
	var auth []byte
	if cfg.Key.Approval == config.ApprovalAgent {
		authPath := cfg.Key.AuthFile
		if authPath == "" {
			if authPath, err = credentialPath(getenv, KeyAuthCredential); err != nil {
				return nil, err
			}
		}
		if auth, err = os.ReadFile(authPath); err != nil {
			return nil, fmt.Errorf("broker: key auth value: %w", err)
		}
	}
	signer, err := tpmkey.NewSigner(open, blob, auth)
	if err != nil {
		return nil, fmt.Errorf("broker: identity %s: %w", path, err)
	}
	id, err := p12.FromSigner(signer, chain, now)
	if err != nil {
		return nil, fmt.Errorf("broker: identity %s: %w", path, err)
	}
	return id, nil
}

// ErrKeychainNotAuthorized: this aeat binary may not use the key of the
// keychain; the update chain broke.
var ErrKeychainNotAuthorized = errors.New("broker: this aeat binary is not authorized in the keychain: run sudo aeat update --rollback, or else sudo aeat setup --cert FILE")

// loadKeychainIdentity opens the keychain of the state directory (macOS).
// An agent broker unlocks it with its password file; a human broker
// unlocks it for each call.
func loadKeychainIdentity(cfg *config.Config, getenv func(string) string, now time.Time) (*p12.Identity, error) {
	dir, _, _ := strings.Cut(getenv(EnvState), ":")
	if dir == "" {
		return nil, fmt.Errorf("broker: %s is not set: no keychain", EnvState)
	}
	data, err := os.ReadFile(filepath.Join(dir, keychain.ChainFile))
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	chain, err := keychain.DecodeChain(data)
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	signer, err := keychain.OpenSigner(dir, cfg.Key.Approval == config.ApprovalHuman)
	if errors.Is(err, keychain.ErrNotAuthorized) {
		return nil, ErrKeychainNotAuthorized
	}
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	id, err := p12.FromSigner(signer, chain, now)
	if err != nil {
		return nil, fmt.Errorf("broker: identity: %w", err)
	}
	return id, nil
}

// identityPath is dev.identity_file, or else the credential name.
func identityPath(cfg *config.Config, getenv func(string) string, name string) (string, error) {
	if cfg.Dev != nil && cfg.Dev.IdentityFile != "" {
		return cfg.Dev.IdentityFile, nil
	}
	return credentialPath(getenv, name)
}

// credentialPath is the file of one systemd credential of the broker unit.
func credentialPath(getenv func(string) string, name string) (string, error) {
	dir := getenv(envCredentials)
	if dir == "" {
		return "", fmt.Errorf("broker: %s is not set: the systemd credential %s is missing", envCredentials, name)
	}
	return filepath.Join(dir, name), nil
}

// newAEATClient makes the client. In dev the AEAT client checks again that
// the endpoint is a loopback address, after the configuration did.
func newAEATClient(cfg *config.Config, id *p12.Identity, target *aeat.TestTarget, trace func(aeat.Exchange)) (*aeat.Client, error) {
	acfg := aeat.Config{Environment: cfg.Environment, Chain: id.Chain, Signer: id.Signer, Trace: trace, MaxCalls: aeatParallel,
		PerCallKey: cfg.Key.Approval == config.ApprovalHuman}
	if cfg.Environment == aeat.Preproduction {
		acfg.TestTarget = target
	}
	if cfg.Dev != nil {
		ca, err := os.ReadFile(cfg.Dev.CAFile)
		if err != nil {
			return nil, fmt.Errorf("broker: dev CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return nil, fmt.Errorf("broker: dev CA %s: no certificate", cfg.Dev.CAFile)
		}
		acfg.Endpoint, acfg.RootCAs = cfg.Dev.Endpoint, pool
	}
	client, err := aeat.New(acfg)
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	return client, nil
}

func (b *Broker) snapshot() (*config.Config, *limiter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg, b.limits
}

// businessNow is the date for the AEAT logic: list ranges and deadlines. A
// dev configuration may fix it, to match the clock of the fake AEAT.
func (b *Broker) businessNow(cfg *config.Config) time.Time {
	if cfg.Dev != nil && !cfg.Dev.Now.IsZero() {
		return cfg.Dev.Now
	}
	return b.opts.Clock()
}

func aeatTimeout(cfg *config.Config) time.Duration {
	if cfg.Dev != nil && cfg.Dev.AEATTimeout > 0 {
		return cfg.Dev.AEATTimeout
	}
	return aeat.Timeout
}

var errNeedsRestart = errors.New("environment, [dev], [listen] or [key] changed, and they need a restart")

// Reload reads the configuration again, as on SIGHUP. It changes the
// callers, the comparecer switch and the limits. The identity stays as it
// was loaded at start. When the new file is invalid, or changes what needs
// a restart, the broker keeps the old configuration whole.
func (b *Broker) Reload() error {
	cfg, err := config.Load(b.opts.ConfigPath, b.opts.Lookup)
	if err == nil {
		b.mu.Lock()
		if needsRestart(b.cfg, cfg) {
			err = errNeedsRestart
		} else {
			if cfg.RequestsPerMinute != b.cfg.RequestsPerMinute {
				b.limits = newLimiter(cfg.RequestsPerMinute)
			}
			b.cfg = cfg
			if b.boundSocket != "" {
				if cerr := os.Chmod(b.boundSocket, socketMode(cfg, b.adminUID)); cerr != nil {
					b.log.Printf("reload: socket mode: %v", cerr)
				}
			}
		}
		b.mu.Unlock()
	}
	if err != nil {
		b.log.Printf("reload: %v; keeping the old configuration", err)
		return err
	}
	b.log.Printf("reload: configuration reloaded")
	return nil
}

func needsRestart(old, cur *config.Config) bool {
	if old.Environment != cur.Environment || old.Listen != cur.Listen || old.Key != cur.Key || (old.Dev == nil) != (cur.Dev == nil) {
		return true
	}
	if old.Dev == nil {
		return false
	}
	a, c := old.Dev, cur.Dev
	return a.Endpoint != c.Endpoint || a.CAFile != c.CAFile || a.IdentityFile != c.IdentityFile ||
		!a.Now.Equal(c.Now) || a.AEATTimeout != c.AEATTimeout
}
