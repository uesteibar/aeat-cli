package client

import (
	"context"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// CodeDeclined: the administrator did not confirm an approval. It never
// comes from the broker.
const CodeDeclined = "declined"

// Approval is how an administrator approves an enrollment request: through
// the admin socket, then a write of the configuration file. sudo aeat
// callers approve runs it as root; the dev tool runs it as the user of a
// dev instance.
type Approval struct {
	AdminSocket string
	ConfigPath  string
	Today       time.Time                       // the approved date; zero: now
	Confirm     func(proto.PendingRequest) bool // nil: approve without asking
	Lookup      config.LookupUser               // nil: config.SystemUsers
}

// Pending lists the enrollment requests that wait for approval, and the
// places that unfinished requests hold.
func Pending(ctx context.Context, adminSocket string) (proto.PendingResult, *proto.Error) {
	var res proto.PendingResult
	if perr := adminCall(ctx, adminSocket, proto.VerbAdminPending, nil, &res); perr != nil {
		return proto.PendingResult{}, perr
	}
	return res, nil
}

func adminCall(ctx context.Context, socket, verb string, args, result any) *proto.Error {
	_, perr := Target{Socket: socket}.Do(ctx, verb, args, result)
	if perr != nil && perr.Code == proto.CodeNotCaller {
		perr.Code = proto.CodeNotAdmin
	}
	return perr
}

// Approve finds the request with code, asks Confirm, approves it on the
// broker, adds the key to the configuration and reloads the broker. A code
// that two requests share approves nothing: that is what an attacker who
// searched for a matching key would cause.
func Approve(ctx context.Context, a Approval, code string) (proto.PendingRequest, *proto.Error) {
	norm, ok := proto.NormalizeCode(code)
	if !ok {
		return proto.PendingRequest{}, proto.Errorf(proto.CodeInvalidArgument, "a request code has 8 characters, like K7QF-2M9D")
	}
	pending, perr := Pending(ctx, a.AdminSocket)
	if perr != nil {
		return proto.PendingRequest{}, perr
	}
	var r proto.PendingRequest
	matches := 0
	for _, p := range pending.Requests {
		if p.Code == norm {
			r, matches = p, matches+1
		}
	}
	switch {
	case matches == 0:
		return r, proto.Errorf(proto.CodeNotFound, "no pending request with the code %s", norm)
	case matches > 1:
		return proto.PendingRequest{}, proto.Errorf(proto.CodeInvalidArgument,
			"%d requests have the code %s: approve none, and run aeat connect again on that machine in 15 minutes", matches, norm)
	}
	lookup := a.Lookup
	if lookup == nil {
		lookup = config.SystemUsers
	}
	cfg, err := config.Load(a.ConfigPath, lookup)
	if err != nil {
		return r, proto.Errorf(proto.CodeInternal, "read the configuration: %v", err)
	}
	name := r.Host + "/" + r.User
	if rc, ok := cfg.RemoteCaller(r.Fingerprint); ok {
		return r, proto.Errorf(proto.CodeInvalidArgument, "the key is already in the configuration as %s; reload the broker", rc.Name)
	}
	for _, rc := range cfg.Callers.Remote {
		if rc.Name == name {
			return r, proto.Errorf(proto.CodeInvalidArgument, "the configuration already has a caller named %s; remove it first", name)
		}
	}
	if a.Confirm != nil && !a.Confirm(r) {
		return r, &proto.Error{Code: CodeDeclined, Message: "the request was not approved"}
	}

	var got proto.PendingRequest
	if perr := adminCall(ctx, a.AdminSocket, proto.VerbAdminApprove, proto.ApproveArgs{Code: norm}, &got); perr != nil {
		return r, perr
	}
	if got.Fingerprint != r.Fingerprint {
		return r, proto.Errorf(proto.CodeInternal, "the request changed while it was confirmed; nothing was added, run aeat connect again on that machine")
	}
	today := a.Today
	if today.IsZero() {
		today = time.Now()
	}
	rc := config.RemoteCaller{Name: name, Fingerprint: r.Fingerprint, Approved: today.Format(config.ApprovedLayout)}
	if err := config.AddRemoteCaller(a.ConfigPath, rc, lookup); err != nil {
		return r, proto.Errorf(proto.CodeInternal, "add the caller to the configuration: %v", err)
	}
	var rr proto.ReloadResult
	if perr := adminCall(ctx, a.AdminSocket, proto.VerbAdminReload, nil, &rr); perr != nil {
		perr.Message = "the caller is in the configuration, but the broker did not reload it: " + perr.Message
		return r, perr
	}
	return r, nil
}
