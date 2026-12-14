// Package config reads the configuration of the broker: one TOML file,
// owned by root in production. Parsing is strict: an unknown key, a wrong
// type or a value out of its set is an error, never a default.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// CallerGroup is the group of the socket of the callers in a production
// installation.
const CallerGroup = "aeat"

// Directories of the sockets of a production installation. On Linux it is
// the runtime directory of the systemd units. macOS empties /var/run at
// boot and gives a daemon no runtime directory, so there the broker binds
// its sockets in a directory of its own that lasts: owner _aeat, group
// aeat, and its mode is the gate for the callers.
const (
	LinuxSocketDir  = "/run/aeat-broker"
	DarwinSocketDir = "/var/db/aeat-broker"
)

// Defaults of a production installation.
const (
	DefaultPath              = "/etc/aeat-broker/config.toml"
	DefaultSocket            = SocketDir + "/broker.sock"
	DefaultAdminSocket       = SocketDir + "/admin.sock"
	DefaultRequestsPerMinute = 30
	MaxRequestsPerMinute     = 6000
	DefaultNIFChecksPerHour  = 20
	DefaultNIFChecksPerDay   = 100
	MaxNIFChecksPerDay       = 10000
)

// Values of [nif_check] enabled. On is also the value when the key is
// absent.
const (
	NIFCheckOn  = "on"
	NIFCheckOff = "off"
)

// Values of [notifications] comparecer.
const (
	ComparecerOff = "off"
	ComparecerOn  = "on"
)

// Values of [certificates] request. Off is also the value when the key is
// absent: an install from before the switch requests nothing.
const (
	CertificatesRequestOff = "off"
	CertificatesRequestOn  = "on"
)

// Values of trace. Off is also the value when the key is absent.
const (
	TraceOff = "off"
	TraceOn  = "on"
)

// Values of [key] storage. Credential is also the value when the key is
// absent: an install from before the TPM key keeps its PEM credential.
const (
	KeyStorageCredential = "credential" // a PEM credential, encrypted by systemd-creds
	KeyStorageTPM        = "tpm"        // a key imported into the TPM, not exportable
	KeyStorageKeychain   = "keychain"   // a key in a macOS keychain, not exportable
)

// Values of [key] approval. Agent is also the value when the key is absent.
const (
	ApprovalAgent = "agent" // a random TPM auth value in a credential of the broker
	ApprovalHuman = "human" // the caller types the password of each use
)

// Values of [key] sealed: what systemd-creds seals a key credential with.
// Absent: not recorded, as in an install from before the record.
const (
	SealedTPM  = "tpm"  // the TPM and the host key
	SealedHost = "host" // the host key only, which is on the same disk: setup --no-tpm
)

// ApprovedLayout is the layout of [[callers.remote]] approved.
const ApprovedLayout = time.DateOnly

// Config is a checked configuration.
type Config struct {
	Environment aeat.Environment
	Dev         *Dev // set only when Environment is aeat.Dev
	Trace       bool // keep each AEAT exchange in the state directory
	Comparecer  bool
	// CertificatesRequest lets callers request tax certificates from the
	// Sede in the holder's name.
	CertificatesRequest bool
	Callers             Callers
	Listen              Listen
	RequestsPerMinute   int
	// CensusName is the holder's name as the census has it, in capitals.
	// Empty: the broker uses the name of the certificate.
	CensusName string
	NIFCheck   NIFCheck
	Key        Key
}

// Key says where the private key is and who authorizes its use.
type Key struct {
	Storage  string // KeyStorageCredential, KeyStorageTPM or KeyStorageKeychain
	Approval string // ApprovalAgent or ApprovalHuman; human needs the TPM or the keychain
	// AuthFile holds the TPM auth value of an agent broker in dev. Empty:
	// the systemd credential KeyAuthCredential.
	AuthFile string
}

// NIFCheck is the policy of nif.check. The limits count for the whole
// broker, all callers together.
type NIFCheck struct {
	Enabled bool
	PerHour int
	PerDay  int
}

// Dev holds the keys of [dev].
type Dev struct {
	Endpoint     string        // https://<loopback>:<port> of the fake AEAT
	CAFile       string        // CA of the fake AEAT
	IdentityFile string        // PEM bundle of the test identity
	Now          time.Time     // fixed date for the AEAT logic; zero: the real clock
	AEATTimeout  time.Duration // zero: aeat.Timeout
}

// Callers lists who may use the broker.
type Callers struct {
	LocalAll bool
	Local    []LocalCaller
	Remote   []RemoteCaller
}

// LocalCaller is a user of this machine, resolved at load time.
type LocalCaller struct {
	User string
	UID  uint32
}

// RemoteCaller is an approved caller key on another device.
type RemoteCaller struct {
	Name        string // "host/user"
	Fingerprint string // SHA256:<64 lower-case hex digits>
	Approved    string // YYYY-MM-DD
}

// Listen holds the addresses of the broker.
type Listen struct {
	Socket         string
	AdminSocket    string
	Network        string // ADDRESS:PORT, empty: no network listener
	ServerIdentity string // PEM bundle of the broker's own TLS key: a path, or CredentialPrefix and a credential name
}

// CredentialPrefix marks a server_identity that names a systemd credential
// of the broker unit, not a file. The broker reads it from the directory
// that CREDENTIALS_DIRECTORY names.
const CredentialPrefix = "credential:"

// ServerCredential is the credential name of server_identity, when it
// names one.
func (l Listen) ServerCredential() (string, bool) {
	return strings.CutPrefix(l.ServerIdentity, CredentialPrefix)
}

// validCredentialName says whether name is one file inside the credentials
// directory.
func validCredentialName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsRune(name, '/')
}

// LookupUser resolves a user name to its user ID.
type LookupUser func(name string) (uint32, error)

// SystemUsers looks users up in the user database of this machine.
func SystemUsers(name string) (uint32, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("user %s: user ID %q", name, u.Uid)
	}
	return uint32(uid), nil
}

// LocalCaller reports whether uid may use the broker, with its user name.
// With local_all the name is empty.
func (c *Config) LocalCaller(uid uint32) (string, bool) {
	if c.Callers.LocalAll {
		return "", true
	}
	for _, l := range c.Callers.Local {
		if l.UID == uid {
			return l.User, true
		}
	}
	return "", false
}

// RemoteCaller finds an approved caller by fingerprint (SHA256:hex).
func (c *Config) RemoteCaller(fingerprint string) (RemoteCaller, bool) {
	fp, ok := proto.ParseFingerprint(fingerprint)
	if !ok {
		return RemoteCaller{}, false
	}
	want := proto.FormatFingerprint(fp)
	for _, r := range c.Callers.Remote {
		if r.Fingerprint == want {
			return r, true
		}
	}
	return RemoteCaller{}, false
}

// Load reads and checks the file at path.
func Load(path string, lookup LookupUser) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c, err := Parse(data, lookup)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// file is the TOML layout.
type file struct {
	Environment   string   `toml:"environment"`
	Trace         string   `toml:"trace"`
	Dev           *devFile `toml:"dev"`
	Notifications struct {
		Comparecer string `toml:"comparecer"`
	} `toml:"notifications"`
	Certificates struct {
		Request string `toml:"request"`
	} `toml:"certificates"`
	Callers struct {
		Local    []string     `toml:"local"`
		LocalAll bool         `toml:"local_all"`
		Remote   []remoteFile `toml:"remote"`
	} `toml:"callers"`
	Listen struct {
		Socket         string `toml:"socket"`
		AdminSocket    string `toml:"admin_socket"`
		Network        string `toml:"network"`
		ServerIdentity string `toml:"server_identity"`
	} `toml:"listen"`
	Limits struct {
		RequestsPerMinute *int `toml:"requests_per_minute"`
	} `toml:"limits"`
	Identity struct {
		CensusName *string `toml:"census_name"`
	} `toml:"identity"`
	NIFCheck struct {
		Enabled string `toml:"enabled"`
		PerHour *int   `toml:"per_hour"`
		PerDay  *int   `toml:"per_day"`
	} `toml:"nif_check"`
	Key struct {
		Storage  string `toml:"storage"`
		Approval string `toml:"approval"`
		AuthFile string `toml:"auth_file"`
		Sealed   string `toml:"sealed"`
	} `toml:"key"`
}

type devFile struct {
	Endpoint     string    `toml:"endpoint"`
	CA           string    `toml:"ca"`
	IdentityFile string    `toml:"identity_file"`
	Now          time.Time `toml:"now"`
	AEATTimeout  string    `toml:"aeat_timeout"`
}

type remoteFile struct {
	Name        string `toml:"name"`
	Fingerprint string `toml:"fingerprint"`
	Approved    string `toml:"approved"`
}

// Parse checks a configuration. lookup resolves the local callers.
func Parse(data []byte, lookup LookupUser) (*Config, error) {
	f, err := decode(data)
	if err != nil {
		return nil, err
	}
	c := &Config{Environment: aeat.Environment(f.Environment)}
	checks := []func() error{
		func() error { return c.environment(f) },
		func() error { return c.notifications(f) },
		func() error { return c.certificates(f) },
		func() error { return c.trace(f) },
		func() error { return c.callers(f, lookup) },
		func() error { return c.listen(f) },
		func() error { return c.limits(f) },
		func() error { return c.identity(f) },
		func() error { return c.nifCheck(f) },
		func() error { return c.key(f) },
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return nil, fmt.Errorf("config: %w", err)
		}
	}
	return c, nil
}

// decode reads the TOML layout and refuses unknown keys.
func decode(data []byte) (file, error) {
	var f file
	md, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&f)
	if err != nil {
		return file{}, fmt.Errorf("config: %w", err)
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.String()
		}
		return file{}, fmt.Errorf("config: unknown keys: %s", strings.Join(names, ", "))
	}
	return f, nil
}

func (c *Config) environment(f file) error {
	switch c.Environment {
	case aeat.Production, aeat.Preproduction:
		if f.Dev != nil {
			return fmt.Errorf("[dev] is valid only with environment = %q", aeat.Dev)
		}
		return nil
	case aeat.Dev:
		if !aeat.TestEnvironments() {
			return fmt.Errorf("environment = %q is not allowed in a release build", aeat.Dev)
		}
	default:
		return fmt.Errorf("environment must be %q, %q or %q, not %q", aeat.Production, aeat.Preproduction, aeat.Dev, f.Environment)
	}
	d := f.Dev
	if d == nil {
		return fmt.Errorf("environment = %q needs a [dev] table", aeat.Dev)
	}
	if err := loopbackEndpoint(d.Endpoint); err != nil {
		return err
	}
	if err := absolute("dev.ca", d.CA, true); err != nil {
		return err
	}
	// Without identity_file, the broker uses its systemd credential.
	if err := absolute("dev.identity_file", d.IdentityFile, false); err != nil {
		return err
	}
	c.Dev = &Dev{Endpoint: d.Endpoint, CAFile: d.CA, IdentityFile: d.IdentityFile, Now: d.Now}
	if d.AEATTimeout != "" {
		t, err := time.ParseDuration(d.AEATTimeout)
		if err != nil || t <= 0 {
			return fmt.Errorf("dev.aeat_timeout %q: want a positive duration like \"5s\"", d.AEATTimeout)
		}
		c.Dev.AEATTimeout = t
	}
	return nil
}

// loopbackEndpoint refuses a dev endpoint that is not https on a loopback
// host. internal/aeat checks it again when the client is built.
func loopbackEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("dev.endpoint %q: want https://<loopback host>:<port>", endpoint)
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("dev.endpoint %q: the dev AEAT must be on a loopback address", endpoint)
}

func absolute(key, path string, required bool) error {
	switch {
	case path == "" && required:
		return fmt.Errorf("%s is required", key)
	case path != "" && !filepath.IsAbs(path):
		return fmt.Errorf("%s %q: want an absolute path", key, path)
	}
	return nil
}

func (c *Config) notifications(f file) error {
	switch f.Notifications.Comparecer {
	case ComparecerOff:
	case ComparecerOn:
		c.Comparecer = true
	default:
		return fmt.Errorf("notifications.comparecer must be %q or %q", ComparecerOff, ComparecerOn)
	}
	return nil
}

func (c *Config) certificates(f file) error {
	switch f.Certificates.Request {
	case "", CertificatesRequestOff:
	case CertificatesRequestOn:
		c.CertificatesRequest = true
	default:
		return fmt.Errorf("certificates.request must be %q or %q", CertificatesRequestOff, CertificatesRequestOn)
	}
	return nil
}

func (c *Config) key(f file) error {
	k := f.Key
	c.Key = Key{Storage: k.Storage, Approval: k.Approval, AuthFile: k.AuthFile}
	switch k.Storage {
	case "":
		c.Key.Storage = KeyStorageCredential
	case KeyStorageCredential, KeyStorageTPM, KeyStorageKeychain:
	default:
		return fmt.Errorf("key.storage must be %q, %q or %q", KeyStorageCredential, KeyStorageTPM, KeyStorageKeychain)
	}
	switch k.Approval {
	case "":
		c.Key.Approval = ApprovalAgent
	case ApprovalAgent, ApprovalHuman:
	default:
		return fmt.Errorf("key.approval must be %q or %q", ApprovalAgent, ApprovalHuman)
	}
	switch k.Sealed {
	case "", SealedTPM, SealedHost:
	default:
		return fmt.Errorf("key.sealed must be %q or %q", SealedTPM, SealedHost)
	}
	if c.Key.Approval == ApprovalHuman && c.Key.Storage == KeyStorageCredential {
		return fmt.Errorf("key.approval = %q needs key.storage = %q or %q", ApprovalHuman, KeyStorageTPM, KeyStorageKeychain)
	}
	if k.AuthFile == "" {
		return nil
	}
	if c.Dev == nil || c.Key.Storage != KeyStorageTPM || c.Key.Approval != ApprovalAgent {
		return fmt.Errorf("key.auth_file is for a dev broker with storage = %q and approval = %q only", KeyStorageTPM, ApprovalAgent)
	}
	return absolute("key.auth_file", k.AuthFile, false)
}

func (c *Config) trace(f file) error {
	switch f.Trace {
	case "", TraceOff:
	case TraceOn:
		c.Trace = true
	default:
		return fmt.Errorf("trace must be %q or %q", TraceOff, TraceOn)
	}
	return nil
}

// namePart is one part of a remote caller name, and the form of the host
// and user of an enrollment request.
var namePart = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidNamePart reports whether s is a valid host or user of a remote caller.
func ValidNamePart(s string) bool { return namePart.MatchString(s) }

// validRemoteName accepts "name" or "host/user".
func validRemoteName(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !ValidNamePart(p) {
			return false
		}
	}
	return true
}

func (c *Config) callers(f file, lookup LookupUser) error {
	if f.Callers.LocalAll && len(f.Callers.Local) > 0 {
		return errors.New("callers.local and callers.local_all = true together: keep one")
	}
	c.Callers.LocalAll = f.Callers.LocalAll
	seen := map[string]bool{}
	for _, name := range f.Callers.Local {
		if seen[name] {
			return fmt.Errorf("callers.local: %q appears twice", name)
		}
		seen[name] = true
		uid, err := lookup(name)
		if err != nil {
			return fmt.Errorf("callers.local: user %q: %v", name, err)
		}
		c.Callers.Local = append(c.Callers.Local, LocalCaller{User: name, UID: uid})
	}
	names, fps := map[string]bool{}, map[string]bool{}
	for i, r := range f.Callers.Remote {
		rc, err := checkRemote(r)
		if err != nil {
			return fmt.Errorf("callers.remote[%d]: %w", i, err)
		}
		if names[rc.Name] {
			return fmt.Errorf("callers.remote[%d]: name %q appears twice", i, rc.Name)
		}
		if fps[rc.Fingerprint] {
			return fmt.Errorf("callers.remote[%d]: fingerprint %s appears twice", i, proto.ShortFingerprint(rc.Fingerprint))
		}
		names[rc.Name], fps[rc.Fingerprint] = true, true
		c.Callers.Remote = append(c.Callers.Remote, rc)
	}
	return nil
}

func checkRemote(r remoteFile) (RemoteCaller, error) {
	if !validRemoteName(r.Name) {
		return RemoteCaller{}, fmt.Errorf("name %q: want host/user with letters, digits, '.', '_' or '-'", r.Name)
	}
	fp, ok := proto.ParseFingerprint(r.Fingerprint)
	if !ok {
		return RemoteCaller{}, fmt.Errorf("fingerprint %q: want SHA256:<64 hex digits>", r.Fingerprint)
	}
	if _, err := time.Parse(ApprovedLayout, r.Approved); err != nil {
		return RemoteCaller{}, fmt.Errorf("approved %q: want YYYY-MM-DD", r.Approved)
	}
	return RemoteCaller{Name: r.Name, Fingerprint: proto.FormatFingerprint(fp), Approved: r.Approved}, nil
}

func (c *Config) listen(f file) error {
	l := f.Listen
	c.Listen = Listen{Socket: DefaultSocket, AdminSocket: DefaultAdminSocket, Network: l.Network, ServerIdentity: l.ServerIdentity}
	if l.Socket != "" {
		c.Listen.Socket = l.Socket
	}
	if l.AdminSocket != "" {
		c.Listen.AdminSocket = l.AdminSocket
	}
	for key, path := range map[string]string{"listen.socket": c.Listen.Socket, "listen.admin_socket": c.Listen.AdminSocket} {
		if err := absolute(key, path, true); err != nil {
			return err
		}
	}
	if c.Listen.Socket == c.Listen.AdminSocket {
		return errors.New("listen.socket and listen.admin_socket must differ")
	}
	if l.Network == "" {
		if l.ServerIdentity != "" {
			return errors.New("listen.server_identity is set but listen.network is empty")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(l.Network)
	if err != nil || host == "" {
		return fmt.Errorf("listen.network %q: want ADDRESS:PORT", l.Network)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("listen.network %q: want a port from 1 to 65535", l.Network)
	}
	if name, ok := c.Listen.ServerCredential(); ok {
		if !validCredentialName(name) {
			return fmt.Errorf("listen.server_identity %q: want %sNAME, a file name", l.ServerIdentity, CredentialPrefix)
		}
		return nil
	}
	return absolute("listen.server_identity", l.ServerIdentity, true)
}

func (c *Config) limits(f file) error {
	c.RequestsPerMinute = DefaultRequestsPerMinute
	if r := f.Limits.RequestsPerMinute; r != nil {
		if *r < 1 || *r > MaxRequestsPerMinute {
			return fmt.Errorf("limits.requests_per_minute must be from 1 to %d", MaxRequestsPerMinute)
		}
		c.RequestsPerMinute = *r
	}
	return nil
}

func (c *Config) identity(f file) error {
	if n := f.Identity.CensusName; n != nil {
		name, ok := nif.Name(*n)
		if !ok {
			return fmt.Errorf("identity.census_name: want 1 to %d letters, digits, spaces or .,'-&ºª", nif.MaxNameLength)
		}
		c.CensusName = name
	}
	return nil
}

func (c *Config) nifCheck(f file) error {
	n := f.NIFCheck
	switch n.Enabled {
	case "", NIFCheckOn:
		c.NIFCheck.Enabled = true
	case NIFCheckOff:
	default:
		return fmt.Errorf("nif_check.enabled must be %q or %q", NIFCheckOn, NIFCheckOff)
	}
	c.NIFCheck.PerHour, c.NIFCheck.PerDay = DefaultNIFChecksPerHour, DefaultNIFChecksPerDay
	if n.PerHour != nil {
		c.NIFCheck.PerHour = *n.PerHour
	}
	if n.PerDay != nil {
		c.NIFCheck.PerDay = *n.PerDay
	}
	if c.NIFCheck.PerHour < 1 || c.NIFCheck.PerHour > MaxNIFChecksPerDay {
		return fmt.Errorf("nif_check.per_hour must be from 1 to %d", MaxNIFChecksPerDay)
	}
	if c.NIFCheck.PerDay < c.NIFCheck.PerHour || c.NIFCheck.PerDay > MaxNIFChecksPerDay {
		return fmt.Errorf("nif_check.per_day must be from nif_check.per_hour (%d) to %d", c.NIFCheck.PerHour, MaxNIFChecksPerDay)
	}
	return nil
}
