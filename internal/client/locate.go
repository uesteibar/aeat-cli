// Package client is the CLI side of the protocol: it finds the broker,
// calls it over the Unix socket or over mutual TLS, and enrolls a caller
// key with a remote broker. Its errors are *proto.Error, with the codes of
// docs/json-contract.md.
package client

import (
	"bytes"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// EnvConfigDir names the configuration directory of the CLI. When it is
// set, the CLI never falls back to the system socket: a test instance
// cannot reach the real broker by mistake.
const EnvConfigDir = "AEAT_CONFIG_DIR"

// Files in the configuration directory of a user.
const (
	BrokerFile    = "broker.toml"  // where the broker is, and its pinned key
	ConnectFile   = "connect.toml" // the broker key seen while a request waits
	CallerKeyFile = "caller.key"   // the key of this user for a remote broker
)

// DefaultPort is the port of the network listener when an address has none.
const DefaultPort = "7443"

const (
	dirMode  = 0o700
	fileMode = 0o600
)

// Target is a broker to call.
type Target struct {
	Dir         string // the configuration directory of the user
	Socket      string // a Unix socket, or
	Address     string // HOST:PORT of a remote broker
	Fingerprint string // the pinned key of the remote broker, SHA256:<hex>
	Name        string // the caller name the remote broker gave this key
	System      bool   // Socket is the system socket, found without broker.toml
	// Session is what explains a Socket that refuses the user; nil: the
	// files and the process of this machine.
	Session *Session
}

// Locator finds the broker of the user.
type Locator struct {
	Getenv       func(string) string
	SystemSocket string   // empty: config.DefaultSocket
	Session      *Session // for the Socket of the target; see Target.Session
}

// ConfigDir is AEAT_CONFIG_DIR, else ~/.config/aeat. It is empty when
// neither is known.
func ConfigDir(getenv func(string) string) string {
	if dir := getenv(EnvConfigDir); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	if home := getenv("HOME"); home != "" {
		return filepath.Join(home, ".config", "aeat")
	}
	return ""
}

// Locate looks in this order: AEAT_CONFIG_DIR/broker.toml (and nothing else
// when AEAT_CONFIG_DIR is set), ~/.config/aeat/broker.toml, the system
// socket.
func (l Locator) Locate() (Target, *proto.Error) {
	t, perr := l.locate()
	t.Session = l.Session
	return t, perr
}

func (l Locator) locate() (Target, *proto.Error) {
	dir := ConfigDir(l.Getenv)
	if dir != "" {
		t, found, perr := readBrokerFile(dir)
		if perr != nil || found {
			return t, perr
		}
	}
	if l.Getenv(EnvConfigDir) != "" {
		return Target{}, noBroker("no broker is set up: %s does not exist", filepath.Join(dir, BrokerFile))
	}
	system := l.SystemSocket
	if system == "" {
		system = config.DefaultSocket
	}
	// Any error but "does not exist" is left to the call: a socket the user
	// may not reach is a refusal, not a missing broker.
	if _, err := os.Stat(system); errors.Is(err, fs.ErrNotExist) {
		return Target{}, noBroker("no broker is set up: no %s and no %s", filepath.Join(dir, BrokerFile), system)
	}
	return Target{Dir: dir, Socket: system, System: true}, nil
}

// noBroker is not_set_up when nothing is configured, so the CLI can tell it
// from a configuration that is broken.
func noBroker(format string, args ...any) *proto.Error {
	e := proto.Errorf(proto.CodeNotSetUp, format, args...)
	e.Detail = proto.DetailNoBroker
	return e
}

// brokerFile is broker.toml: either socket, or address with fingerprint.
type brokerFile struct {
	Socket      string `toml:"socket,omitempty"`
	Address     string `toml:"address,omitempty"`
	Fingerprint string `toml:"fingerprint,omitempty"`
	Name        string `toml:"name,omitempty"`
}

// connectFile is connect.toml: the broker key seen at the first request,
// and the code of the request that waits.
type connectFile struct {
	Address     string `toml:"address"`
	Fingerprint string `toml:"fingerprint"`
	Code        string `toml:"code,omitempty"`
}

func readBrokerFile(dir string) (Target, bool, *proto.Error) {
	path := filepath.Join(dir, BrokerFile)
	var f brokerFile
	found, err := readTOML(path, &f)
	if err != nil {
		return Target{}, found, proto.Errorf(proto.CodeNotSetUp, "%s: %v", path, err)
	}
	if !found {
		return Target{}, false, nil
	}
	t := Target{Dir: dir, Socket: f.Socket, Address: f.Address, Name: f.Name}
	switch {
	case f.Socket != "" && (f.Address != "" || f.Fingerprint != "" || f.Name != ""):
		err = errors.New("socket goes alone, without address, fingerprint or name")
	case f.Socket != "" && !filepath.IsAbs(f.Socket):
		err = errors.New("socket must be an absolute path")
	case f.Socket != "":
	case f.Address == "":
		err = errors.New("it needs socket, or address with fingerprint")
	case !validAddress(f.Address):
		err = errors.New("address must be HOST:PORT")
	default:
		fp, ok := proto.ParseFingerprint(f.Fingerprint)
		if !ok {
			err = errors.New("fingerprint must be SHA256: and 64 hex digits")
		}
		t.Fingerprint = proto.FormatFingerprint(fp)
	}
	if err != nil {
		return Target{}, true, proto.Errorf(proto.CodeNotSetUp, "%s: %v", path, err)
	}
	return t, true, nil
}

func readConnectFile(dir string) (connectFile, bool, *proto.Error) {
	path := filepath.Join(dir, ConnectFile)
	var f connectFile
	found, err := readTOML(path, &f)
	if err == nil && found {
		if _, ok := proto.ParseFingerprint(f.Fingerprint); !ok || !validAddress(f.Address) {
			err = errors.New("it needs address (HOST:PORT) and fingerprint (SHA256:<hex>)")
		}
		if code, ok := proto.NormalizeCode(f.Code); f.Code != "" {
			f.Code = code
			if !ok {
				err = errors.New("code must be 8 letters and digits, as XXXX-XXXX")
			}
		}
	}
	if err != nil {
		return f, found, proto.Errorf(proto.CodeInvalidArgument, "%s: %v; delete it and connect again", path, err)
	}
	return f, found, nil
}

// readTOML decodes a file strictly. A missing file is not an error.
func readTOML(path string, v any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	md, err := toml.NewDecoder(bytes.NewReader(data)).Decode(v)
	if err != nil {
		return true, err
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.String()
		}
		return true, errors.New("unknown keys: " + strings.Join(names, ", "))
	}
	return true, nil
}

// WriteSocketConfig makes dir point the CLI at a broker on a Unix socket.
func WriteSocketConfig(dir, socket string) error {
	if !filepath.IsAbs(socket) {
		return errors.New("client: the socket path must be absolute")
	}
	return writeTOML(dir, BrokerFile, brokerFile{Socket: socket})
}

// writeTOML replaces dir/name atomically with a file only the user reads.
func writeTOML(dir, name string, v any) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(v); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// NormalizeAddress checks an address as a person types it and adds the
// default port: "broker.example" becomes "broker.example:7443".
func NormalizeAddress(s string) (string, *proto.Error) {
	addr := strings.TrimSpace(s)
	if _, _, err := net.SplitHostPort(addr); err != nil {
		if ip := net.ParseIP(addr); ip != nil || validHost(addr) {
			addr = net.JoinHostPort(addr, DefaultPort)
		}
	}
	if !validAddress(addr) {
		return "", proto.Errorf(proto.CodeInvalidArgument, "%q is not an address: use HOST or HOST:PORT", s)
	}
	return addr, nil
}

func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return false
	}
	return net.ParseIP(host) != nil || validHost(host)
}

// validHost accepts a DNS name: labels of letters, digits and dashes.
func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(h, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}
