package devinstance

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/p12"
)

const (
	readyTimeout = 30 * time.Second
	stopTimeout  = 10 * time.Second
	pollInterval = 50 * time.Millisecond
	logTailLines = 15
	// maxSocketPath keeps socket paths inside sun_path: 108 bytes on
	// Linux, 104 on macOS.
	maxSocketPath = 100
)

// Binaries are the programs of a process instance.
type Binaries struct {
	Aeat string `json:"aeat"`
	Fake string `json:"fake"`
}

// Process is one process of an instance.
type Process struct {
	PID  int      `json:"pid"`
	Args []string `json:"args"`
}

// Ports of an instance, all on 127.0.0.1 and chosen by the OS.
type Ports struct {
	FakeService int `json:"fake_service"`
	FakeControl int `json:"fake_control"`
	Network     int `json:"network,omitempty"`
}

// Manifest describes a process instance. Up writes it to manifest.json in
// the instance directory; Down stops only the processes it names.
type Manifest struct {
	ID          string    `json:"id"`
	Dir         string    `json:"dir"`
	Revision    string    `json:"revision"`
	Dirty       bool      `json:"dirty"`
	Started     time.Time `json:"started"`
	Identity    string    `json:"identity"` // client of the fake test PKI the broker uses
	Comparecer  string    `json:"comparecer"`
	Ports       Ports     `json:"ports"`
	Socket      string    `json:"socket"`
	AdminSocket string    `json:"admin_socket"`
	Network     string    `json:"network,omitempty"` // ADDRESS:PORT of the network listener
	Config      string    `json:"config"`
	ClientDir   string    `json:"client_dir"` // AEAT_CONFIG_DIR of the CLI
	FakeService string    `json:"fake_service_url"`
	FakeControl string    `json:"fake_control_url"`
	Bin         Binaries  `json:"bin"`
	Fake        Process   `json:"fake"`
	Broker      Process   `json:"broker"`
}

// Options of Up.
type Options struct {
	Dir      Dir // created when missing; must not hold a manifest
	ID       string
	Bin      Binaries
	Identity string // client of the fake test PKI; empty: fakeaeat.ClientRSA
	Settings Settings
	Revision string
	Dirty    bool
}

// child is a process started by Up. done closes when it exits: a
// goroutine waits for it, so it never stays a zombie of this process.
type child struct {
	Process
	done chan struct{}
}

// Up starts the fake AEAT and a broker in development mode as processes
// of their own session, waits until both answer, and writes the manifest.
// The broker takes its identity from the test PKI the fake creates. On an
// error the processes it started are stopped and the directory stays, with
// the logs.
func Up(ctx context.Context, o Options) (m *Manifest, err error) {
	d := o.Dir
	if len(d.AdminSocket()) > maxSocketPath {
		return nil, fmt.Errorf("devinstance: %s is too long for a socket path", d.AdminSocket())
	}
	if _, err := os.Stat(d.Manifest()); err == nil {
		return nil, fmt.Errorf("devinstance: %s exists: the instance is up, or was not taken down", d.Manifest())
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return nil, err
	}
	if o.Identity == "" {
		o.Identity = fakeaeat.ClientRSA
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()

	var started []*child
	defer func() {
		if err != nil {
			for _, c := range started {
				_ = stop(c.Process, string(d))
			}
		}
	}()
	fake, err := spawn(o.Bin.Fake, []string{"--dir", d.Fake()}, d.FakeLog(), d.FakeLog())
	if err != nil {
		return nil, err
	}
	started = append(started, fake)
	fm, err := waitFake(ctx, d, fake)
	if err != nil {
		return nil, err
	}
	id, err := fakeIdentity(fm, o.Identity)
	if err != nil {
		return nil, err
	}
	s, err := Write(d, id, Fake{Endpoint: fm.ServiceURL, CA: fm.CA, Now: fakeaeat.Default().Now}, o.Settings)
	if err != nil {
		return nil, err
	}
	broker, err := spawn(o.Bin.Aeat, brokerArgs(d), d.Audit(), d.BrokerLog(), brokerEnv(d)...)
	if err != nil {
		return nil, err
	}
	started = append(started, broker)
	if err := waitBroker(ctx, d, broker); err != nil {
		return nil, err
	}

	comparecer := s.Comparecer
	if comparecer == "" {
		comparecer = config.ComparecerOff
	}
	m = &Manifest{
		ID: o.ID, Dir: string(d), Revision: o.Revision, Dirty: o.Dirty, Started: time.Now().UTC(),
		Identity: o.Identity, Comparecer: comparecer,
		Socket: d.Socket(), AdminSocket: d.AdminSocket(), Network: s.Network, Config: d.Config(), ClientDir: d.Client(),
		FakeService: fm.ServiceURL, FakeControl: fm.ControlURL,
		Bin: o.Bin, Fake: fake.Process, Broker: broker.Process,
	}
	if m.Ports.FakeService, err = urlPort(fm.ServiceURL); err != nil {
		return nil, err
	}
	if m.Ports.FakeControl, err = urlPort(fm.ControlURL); err != nil {
		return nil, err
	}
	if s.Network != "" {
		if m.Ports.Network, err = addrPort(s.Network); err != nil {
			return nil, err
		}
	}
	if err := writeManifest(d, m); err != nil {
		return nil, err
	}
	return m, nil
}

// spawn starts bin in a session of its own, so it outlives the command that
// started it, with standard output and error appended to the two logs.
func spawn(bin string, args []string, stdout, stderr string, env ...string) (*child, error) {
	out, err := os.OpenFile(stdout, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	errf := out
	if stderr != stdout {
		if errf, err = os.OpenFile(stderr, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
			return nil, err
		}
		defer errf.Close()
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = out, errf
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{Process: Process{PID: cmd.Process.Pid, Args: append([]string{bin}, args...)}, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(c.done)
	}()
	return c, nil
}

// waitFake waits for the manifest of the fake.
func waitFake(ctx context.Context, d Dir, fake *child) (*fakeaeat.Manifest, error) {
	path := filepath.Join(d.Fake(), fakeaeat.ManifestFile)
	for {
		if m, err := fakeaeat.ReadManifest(path); err == nil {
			return m, nil
		}
		if err := wait(ctx, fake, d.FakeLog()); err != nil {
			return nil, fmt.Errorf("devinstance: fake AEAT: %w", err)
		}
	}
}

// waitBroker waits until the admin socket answers. The admin socket does
// not count against the rate limit of the callers.
func waitBroker(ctx context.Context, d Dir, broker *child) error {
	for {
		if _, perr := client.Pending(ctx, d.AdminSocket()); perr == nil {
			return nil
		}
		if err := wait(ctx, broker, d.BrokerLog()); err != nil {
			return fmt.Errorf("devinstance: broker: %w", err)
		}
	}
}

// wait sleeps one poll interval. It fails when c exited or ctx ended.
func wait(ctx context.Context, c *child, log string) error {
	select {
	case <-c.done:
		return fmt.Errorf("exited; %s ends with:\n%s", log, tail(log))
	case <-ctx.Done():
		return fmt.Errorf("not ready after %s; %s ends with:\n%s", readyTimeout, log, tail(log))
	case <-time.After(pollInterval):
		return nil
	}
}

// fakeIdentity reads the .p12 of a client of the fake and returns it as the
// identity PEM of the broker.
func fakeIdentity(m *fakeaeat.Manifest, name string) ([]byte, error) {
	c, ok := m.Clients[name]
	if !ok {
		return nil, fmt.Errorf("devinstance: the fake has no client %q", name)
	}
	data, err := os.ReadFile(c.P12)
	if err != nil {
		return nil, err
	}
	id, err := p12.Load(data, []byte(m.Password), time.Now())
	if err != nil {
		return nil, fmt.Errorf("devinstance: client %q: %w", name, err)
	}
	return IdentityPEM(id.Chain, id.Signer)
}

func urlPort(raw string) (int, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(u.Port())
}

func addrPort(addr string) (int, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(port)
}

func writeManifest(d Dir, m *Manifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.Manifest() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.Manifest())
}

// ReadManifest reads the manifest of the instance in d.
func ReadManifest(d Dir) (*Manifest, error) {
	b, err := os.ReadFile(d.Manifest())
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("devinstance: %s: %w", d.Manifest(), err)
	}
	if m.Dir != string(d) {
		return nil, fmt.Errorf("devinstance: %s names another directory, %s", d.Manifest(), m.Dir)
	}
	return &m, nil
}

// Down stops the broker, then the fake, of the manifest. It signals a PID
// only while that process still runs a command line inside the instance
// directory, so a PID that the system gave to another process is left
// alone.
func Down(m *Manifest) error {
	return errors.Join(stop(m.Broker, m.Dir), stop(m.Fake, m.Dir))
}

func stop(p Process, dir string) error {
	if p.PID <= 0 {
		return nil
	}
	cmdline, running := commandLine(p.PID)
	if !running {
		return nil
	}
	if !strings.Contains(cmdline, dir) {
		return fmt.Errorf("devinstance: PID %d runs %q, not a process of %s: left alone", p.PID, cmdline, dir)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if err := syscall.Kill(p.PID, sig); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return nil
			}
			return err
		}
		for deadline := time.Now().Add(stopTimeout); time.Now().Before(deadline); time.Sleep(pollInterval) {
			if !alive(p.PID) {
				return nil
			}
		}
	}
	return fmt.Errorf("devinstance: PID %d did not stop", p.PID)
}

// commandLine is the command line of a running process, from ps.
func commandLine(pid int) (string, bool) {
	out, err := exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// tail returns the last lines of a log.
func tail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "  (" + err.Error() + ")"
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, "  "+sc.Text())
		if len(lines) > logTailLines {
			lines = lines[1:]
		}
	}
	return strings.Join(lines, "\n")
}
