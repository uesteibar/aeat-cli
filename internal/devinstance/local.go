package devinstance

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

// ServerKeyName is the common name of the server key of an instance.
const ServerKeyName = "aeat-broker dev"

// envCredentials is where systemd tells a service its credentials.
const envCredentials = "CREDENTIALS_DIRECTORY"

// brokerEnv is the environment of a spawned broker of the instance in d,
// on top of PATH and HOME: the state directory systemd would give it.
func brokerEnv(d Dir) []string {
	return []string{broker.EnvState + "=" + d.State()}
}

// Local is an instance that runs in this process, for tests.
type Local struct {
	Dir     Dir
	Fake    *fakeaeat.Server
	Broker  *broker.Broker
	Network string           // ADDRESS:PORT of the network listener; empty: none
	preprod *aeat.TestTarget // set for a pre-production instance
	audit   *os.File
	log     *os.File
	cancel  context.CancelFunc
	done    chan error
}

// StartLocal writes an instance into dir and runs it. identity names the
// client of kit that the broker uses (fakeaeat.ClientRSA, ...). A network
// address with port 0 gets a free port.
func StartLocal(dir string, kit *fakeaeat.Kit, identity string, s Settings) (l *Local, err error) {
	d := Dir(dir)
	fo := fakeaeat.Options{PKI: kit.PKI, Revoked: kit.Revoked()}
	if s.Preproduction {
		// Pre-production has no fixed date: the broker uses the real
		// clock, so the data of the fake moves to today.
		fo.Scenario = fakeaeat.Default().MovedTo(time.Now())
	}
	fake, err := fakeaeat.Start(fo)
	if err != nil {
		return nil, err
	}
	l = &Local{Dir: d, Fake: fake}
	started := l // a failed return sets l to nil
	defer func() {
		if err != nil {
			started.Close()
		}
	}()
	id, err := KitIdentity(kit, identity)
	if err != nil {
		return nil, err
	}
	f := Fake{Endpoint: fake.URL(), CA: kit.Manifest.CA, Now: fake.Now()}
	if s, err = Write(d, id, f, s); err != nil {
		return nil, err
	}
	l.Network = s.Network
	if s.Preproduction {
		ca, err := os.ReadFile(kit.Manifest.CA)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return nil, fmt.Errorf("devinstance: %s: no CA", kit.Manifest.CA)
		}
		l.preprod = &aeat.TestTarget{Endpoint: fake.URL(), RootCAs: pool}
	}
	if l.audit, err = os.OpenFile(d.Audit(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return nil, err
	}
	if l.log, err = os.OpenFile(d.BrokerLog(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return nil, err
	}
	if err := l.startBroker(); err != nil {
		return nil, err
	}
	return l, nil
}

// startBroker runs the broker of the instance and waits until it serves.
func (l *Local) startBroker() error {
	opts := broker.Options{
		ConfigPath: l.Dir.Config(),
		// No credentials or activation from the test process.
		Getenv: func(name string) string {
			if name == broker.EnvState {
				return l.Dir.State()
			}
			return ""
		},
		Audit:   l.audit,
		Log:     l.log,
		Version: "dev",
	}
	if l.preprod != nil {
		// Pre-production has no [dev]: the identity is a credential.
		opts.Getenv = func(name string) string {
			switch name {
			case envCredentials:
				return l.Dir.Credentials()
			case broker.EnvState:
				return l.Dir.State()
			}
			return ""
		}
		opts.AEATTestTarget = l.preprod
	}
	b, err := broker.New(opts)
	if err != nil {
		return err
	}
	l.Broker = b
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.done = cancel, make(chan error, 1)
	ready := make(chan struct{})
	go func() { l.done <- b.Run(ctx, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-l.done:
		l.done <- err
		return fmt.Errorf("devinstance: broker: %w", err)
	}
	return nil
}

// stopBroker stops the broker of the instance, if it runs.
func (l *Local) stopBroker() error {
	if l.cancel == nil {
		return nil
	}
	l.cancel()
	err := <-l.done
	l.cancel, l.done = nil, nil
	return err
}

// SetNow moves the clock of the instance to now: the clock of the fake
// AEAT, and the [dev] now of the broker, which restarts to read it.
func (l *Local) SetNow(now time.Time) error {
	l.Fake.SetClock(now)
	if err := setConfigNow(l.Dir, now); err != nil {
		return err
	}
	if err := l.stopBroker(); err != nil {
		return err
	}
	return l.startBroker()
}

// KitIdentity is the identity PEM of the client of kit named identity
// (fakeaeat.ClientRSA, ...).
func KitIdentity(kit *fakeaeat.Kit, identity string) ([]byte, error) {
	c, ok := kit.Clients[identity]
	if !ok {
		return nil, fmt.Errorf("devinstance: no client %q in the kit", identity)
	}
	return IdentityPEM(c.Chain(), c.Key)
}

// Write writes the files of an instance into d: the identity of the broker
// (a PEM from IdentityPEM), its server key when s.Network is set, its
// configuration, and the client directory that points the CLI to its
// socket. It returns s with the free port of the network listener.
func Write(d Dir, identity []byte, f Fake, s Settings) (Settings, error) {
	if err := os.MkdirAll(d.Client(), 0o700); err != nil {
		return s, err
	}
	if err := writePrivate(d.Identity(), identity); err != nil {
		return s, err
	}
	if s.Preproduction {
		if err := os.MkdirAll(d.Credentials(), 0o700); err != nil {
			return s, err
		}
		if err := writePrivate(filepath.Join(d.Credentials(), broker.CredentialName), identity); err != nil {
			return s, err
		}
	}
	if s.Network != "" {
		addr, err := FreePort(s.Network)
		if err != nil {
			return s, err
		}
		s.Network = addr
		key, err := selfsigned.Generate(ServerKeyName, time.Now())
		if err != nil {
			return s, err
		}
		if err := writePrivate(d.ServerKey(), key); err != nil {
			return s, err
		}
	}
	me, err := user.Current()
	if err != nil {
		return s, err
	}
	if s.CensusName == "" {
		s.CensusName = fakeCensusName(identity)
	}
	if err := writePrivate(d.Config(), BrokerConfig(d, f, s, me.Username)); err != nil {
		return s, err
	}
	return s, client.WriteSocketConfig(d.Client(), d.Socket())
}

// Close stops the broker and the fake.
func (l *Local) Close() error {
	errs := []error{l.stopBroker()}
	if l.Fake != nil {
		errs = append(errs, l.Fake.Close())
	}
	for _, f := range []*os.File{l.audit, l.log} {
		if f != nil {
			errs = append(errs, f.Close())
		}
	}
	return errors.Join(errs...)
}

// FreePort replaces port 0 of a loopback address with a free port. Another
// process may take the port before the broker listens on it: the broker
// then fails to start, and the instance with it.
func FreePort(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("devinstance: %s is not a loopback address", addr)
	}
	if port != "0" {
		return addr, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}
