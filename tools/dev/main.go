// Command dev runs development instances: a fake AEAT and a broker in
// development mode, each a process of its own, with every file in
// .dev/instances/<id>/. Nothing runs as root and nothing is written outside
// that directory.
//
//	just up [--id ID] [--comparecer on|off] [--rate N] [--identity NAME] [--no-network]
//	just cli ID -- ARGS...     the real CLI against the instance
//	just approve ID [CODE]     list the pending requests, or approve one
//	just down ID [--keep]      stop the processes of the manifest
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// InstancesDir holds the instances, under the root of the repository.
const InstancesDir = ".dev/instances"

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
	binDir    = "bin"
	// networkAny asks for a free loopback port for the network listener.
	networkAny = "127.0.0.1:0"
	idBytes    = 3
)

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)

const usage = `usage:
  dev up [--id ID] [--comparecer on|off] [--rate N] [--identity NAME] [--no-network]
  dev cli ID [--] ARGS...
  dev approve ID [CODE]
  dev down ID [--keep]
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(exitError)
	}
	os.Exit(run(ctx, root, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, root string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	var err error
	switch args[0] {
	case "up":
		err = up(ctx, root, args[1:], stdout)
	case "cli":
		return cli(ctx, root, args[1:], stderr)
	case "approve":
		err = approve(ctx, root, args[1:], stdout)
	case "down":
		err = down(root, args[1:], stdout)
	default:
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	var ue usageError
	switch {
	case errors.As(err, &ue):
		fmt.Fprintf(stderr, "dev: %s\n%s", ue, usage)
		return exitUsage
	case err != nil:
		fmt.Fprintln(stderr, "dev:", err)
		return exitError
	}
	return exitOK
}

type usageError string

func (e usageError) Error() string { return string(e) }

func instanceDir(root, id string) (devinstance.Dir, error) {
	if !validID.MatchString(id) {
		return "", usageError(fmt.Sprintf("bad instance id %q: lowercase letters, digits and -, at most 24", id))
	}
	return devinstance.Dir(filepath.Join(root, InstancesDir, id)), nil
}

func up(ctx context.Context, root string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("id", "", "instance id (default: random)")
	comparecer := fs.String("comparecer", config.ComparecerOff, "on or off")
	rate := fs.Int("rate", 0, "requests per minute for each caller (default: the broker default)")
	identity := fs.String("identity", fakeaeat.ClientRSA, "client of the fake test PKI the broker uses: rsa, ecdsa or revoked")
	noNetwork := fs.Bool("no-network", false, "no network listener")
	if err := fs.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fs.NArg() > 0 {
		return usageError("up takes no arguments")
	}
	if *comparecer != config.ComparecerOn && *comparecer != config.ComparecerOff {
		return usageError("--comparecer is on or off")
	}
	if *id == "" {
		b := make([]byte, idBytes)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		*id = hex.EncodeToString(b)
	}
	d, err := instanceDir(root, *id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(string(d)); err == nil {
		return fmt.Errorf("%s exists: take it down first (just down %s)", d, *id)
	}
	rev, dirty, version := devinstance.Revision(root)
	bin, err := devinstance.Build(ctx, root, filepath.Join(string(d), binDir), version)
	if err != nil {
		return err
	}
	s := devinstance.Settings{Comparecer: *comparecer, Rate: *rate}
	if !*noNetwork {
		s.Network = networkAny
	}
	m, err := devinstance.Up(ctx, devinstance.Options{
		Dir: d, ID: *id, Bin: bin, Identity: *identity, Settings: s, Revision: rev, Dirty: dirty,
	})
	if err != nil {
		return fmt.Errorf("%w\nthe logs stay in %s; remove it with: just down %s", err, d, *id)
	}
	state := "clean"
	if m.Dirty {
		state = "dirty"
	}
	fmt.Fprintf(stdout, "instance %s is up (revision %s, %s)\n", m.ID, m.Revision, state)
	fmt.Fprintf(stdout, "  dir        %s\n", m.Dir)
	fmt.Fprintf(stdout, "  fake AEAT  %s, control %s (PID %d)\n", m.FakeService, m.FakeControl, m.Fake.PID)
	fmt.Fprintf(stdout, "  broker     %s (PID %d), comparecer %s\n", m.Socket, m.Broker.PID, m.Comparecer)
	if m.Network != "" {
		fmt.Fprintf(stdout, "  network    %s\n", m.Network)
	}
	fmt.Fprintf(stdout, "  manifest   %s\n", d.Manifest())
	fmt.Fprintf(stdout, "\n  just cli %s -- notifications list\n  just down %s\n", m.ID, m.ID)
	return nil
}

func manifest(root, id string) (*devinstance.Manifest, error) {
	d, err := instanceDir(root, id)
	if err != nil {
		return nil, err
	}
	m, err := devinstance.ReadManifest(d)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no instance %s (no %s)", id, d.Manifest())
	}
	return m, err
}

// cli runs the aeat binary of the instance with AEAT_CONFIG_DIR set to its
// client directory, and returns its exit code.
func cli(ctx context.Context, root string, args []string, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	m, err := manifest(root, args[0])
	if err != nil {
		fmt.Fprintln(stderr, "dev:", err)
		return exitError
	}
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	cmd := exec.CommandContext(ctx, m.Bin.Aeat, rest...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// No update check: the instance of just dev never calls GitHub.
	cmd.Env = append(os.Environ(), client.EnvConfigDir+"="+m.ClientDir, update.EnvNoCheck+"=1")
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		fmt.Fprintln(stderr, "dev:", err)
		return exitError
	}
	return exitOK
}

// approve lists the pending enrollment requests of an instance, or approves
// the one with CODE, through its admin socket.
func approve(ctx context.Context, root string, args []string, stdout io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return usageError("approve takes ID and an optional CODE")
	}
	m, err := manifest(root, args[0])
	if err != nil {
		return err
	}
	if len(args) == 1 {
		pending, perr := client.Pending(ctx, m.AdminSocket)
		if perr != nil {
			return perr
		}
		if len(pending.Requests) == 0 {
			fmt.Fprintln(stdout, "no pending requests")
		}
		for _, p := range pending.Requests {
			fmt.Fprintf(stdout, "%s  %s/%s from %s  %s  expires %s\n", p.Code, p.Host, p.User, p.Address, p.Fingerprint, p.ExpiresAt)
		}
		return nil
	}
	r, perr := client.Approve(ctx, client.Approval{AdminSocket: m.AdminSocket, ConfigPath: m.Config}, args[1])
	if perr != nil {
		return perr
	}
	fmt.Fprintf(stdout, "approved %s/%s (%s)\n", r.Host, r.User, r.Fingerprint)
	return nil
}

func down(root string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("down", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	keep := fs.Bool("keep", false, "keep the directory and its logs")
	if len(args) == 0 {
		return usageError("down takes ID")
	}
	id := args[0]
	if err := fs.Parse(args[1:]); err != nil {
		return usageError(err.Error())
	}
	m, err := manifest(root, id)
	if err != nil {
		return err
	}
	if err := devinstance.Down(m); err != nil {
		return err
	}
	if *keep {
		fmt.Fprintf(stdout, "instance %s is down; its files stay in %s (just down %s removes them)\n", id, m.Dir, id)
		return nil
	}
	if err := os.RemoveAll(m.Dir); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "instance %s is down and removed\n", id)
	return nil
}
