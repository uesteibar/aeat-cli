package setup

import (
	"context"
	"os/user"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// Machine reads the state of this machine. It changes nothing.
type Machine interface {
	SystemdVersion(ctx context.Context) (int, error)
	TPM(ctx context.Context) error
	RootEncryption() (system.Encryption, error)
	FileSystemOf(path string) (system.FileSystem, error)
	LoginUsers() ([]system.User, error)
	LookupUser(name string) (system.User, bool, error)
	// Invoker is the person who ran setup, not root under sudo.
	Invoker() (*user.User, error)
	Groups() ([]system.Group, error)
	RootRisk(ctx context.Context, u system.User) system.RootRisk
	// GroupRisk is RootRisk without the sudo rules, which need root.
	GroupRisk(ctx context.Context, u system.User) system.RootRisk
	Tailscale(ctx context.Context) (system.Tailscale, error)
	LocalAddresses() ([]string, error)
	SSHRunning(ctx context.Context) (bool, error)
	AuthorizedKeys(home string) int
	TailscaleSSH(ctx context.Context) (bool, error)
}

// Local is the Machine of this host.
type Local struct{ Host system.Host }

func (l Local) SystemdVersion(ctx context.Context) (int, error) { return l.Host.SystemdVersion(ctx) }
func (l Local) TPM(ctx context.Context) error                   { return l.Host.TPM(ctx) }
func (Local) RootEncryption() (system.Encryption, error)        { return system.RootEncryptionHere() }
func (Local) FileSystemOf(path string) (system.FileSystem, error) {
	return system.FileSystemOf(path)
}
func (Local) LoginUsers() ([]system.User, error) { return system.Users() }
func (Local) LookupUser(name string) (system.User, bool, error) {
	return system.LookupUser(name)
}
func (Local) Groups() ([]system.Group, error) { return system.Groups() }

// RootRisk reads the groups again, so a change made by setup counts.
func (l Local) RootRisk(ctx context.Context, u system.User) system.RootRisk {
	groups, err := system.Groups()
	if err != nil {
		return system.RootRisk{User: u.Name, SudoErr: err}
	}
	return l.Host.RootPaths(ctx, u, groups)
}

func (l Local) GroupRisk(ctx context.Context, u system.User) system.RootRisk {
	groups, err := system.Groups()
	if err != nil {
		return system.RootRisk{User: u.Name, SudoErr: err}
	}
	return system.RootRisk{User: u.Name, Paths: l.Host.GroupPaths(ctx, u, groups)}
}

func (l Local) Tailscale(ctx context.Context) (system.Tailscale, error) {
	return l.Host.Tailscale(ctx)
}
func (Local) LocalAddresses() ([]string, error)                { return system.LocalAddresses() }
func (l Local) SSHRunning(ctx context.Context) (bool, error)   { return l.Host.SSHRunning(ctx) }
func (Local) AuthorizedKeys(home string) int                   { return system.AuthorizedKeys(home) }
func (l Local) TailscaleSSH(ctx context.Context) (bool, error) { return l.Host.TailscaleSSH(ctx) }

// Broker is the admin side of the installed broker. The verbs that call
// the AEAT take the password of a broker that asks for one at each use,
// or nil.
type Broker interface {
	Selftest(ctx context.Context, a *proto.Approval) (proto.SelftestResult, *proto.Error)
	Status(ctx context.Context) (proto.StatusResult, *proto.Error)
	Reload(ctx context.Context) *proto.Error
	Pending(ctx context.Context) (proto.PendingResult, *proto.Error)
	CensusName(ctx context.Context, name string, a *proto.Approval) (proto.NIFCheckResult, *proto.Error)
}

// AdminSocket calls the broker through its admin socket, as root.
type AdminSocket struct{ Path string }

// Admin is the broker at the default admin socket.
func Admin() AdminSocket { return AdminSocket{Path: config.DefaultAdminSocket} }

func (a AdminSocket) target() client.Target { return client.Target{Socket: a.Path} }

func (a AdminSocket) Selftest(ctx context.Context, approval *proto.Approval) (proto.SelftestResult, *proto.Error) {
	var r proto.SelftestResult
	_, err := a.target().DoApproved(ctx, proto.VerbAdminSelftest, nil, approval, &r)
	return r, err
}

func (a AdminSocket) Status(ctx context.Context) (proto.StatusResult, *proto.Error) {
	var r proto.StatusResult
	_, err := a.target().Do(ctx, proto.VerbStatus, nil, &r)
	return r, err
}

func (a AdminSocket) Reload(ctx context.Context) *proto.Error {
	var r proto.ReloadResult
	_, err := a.target().Do(ctx, proto.VerbAdminReload, nil, &r)
	return err
}

// CensusName checks the holder NIF with name at the census, once.
func (a AdminSocket) CensusName(ctx context.Context, name string, approval *proto.Approval) (proto.NIFCheckResult, *proto.Error) {
	var r proto.NIFCheckResult
	_, err := a.target().DoApproved(ctx, proto.VerbAdminCensusName, proto.CensusNameArgs{Name: name}, approval, &r)
	return r, err
}

// Pending lists the requests of agent machines that wait for approval, and
// the places that unfinished requests hold.
func (a AdminSocket) Pending(ctx context.Context) (proto.PendingResult, *proto.Error) {
	return client.Pending(ctx, a.Path)
}
