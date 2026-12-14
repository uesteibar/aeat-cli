package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// The NIF check counts its calls for the whole broker, over one hour and
// one day, in NIFChecksFile of the state directory, so that a restart does
// not reset the limits. Without a state directory (dev) it counts in
// memory only.
const (
	NIFChecksFile     = "nif-checks.json"
	nifChecksFileMode = 0o600
	nifCheckHour      = time.Hour
	nifCheckDay       = 24 * time.Hour
)

// The fix for a broker with the NIF check off.
const nifCheckOnCommand = "sudo aeat config set nif_check on"

// nifChecks is the record of the NIF checks of the last day.
type nifChecks struct {
	mu     sync.Mutex
	path   string // "": memory only
	loaded bool
	times  []time.Time
}

type nifChecksFile struct {
	Checks []time.Time `json:"checks"`
}

func newNIFChecks(getenv func(string) string) *nifChecks {
	return newCounter(getenv, NIFChecksFile)
}

// newCounter counts calls in file of the state directory, or in memory
// without one. The certificate requests use one too.
func newCounter(getenv func(string) string, file string) *nifChecks {
	state, _, _ := strings.Cut(getenv(EnvState), ":")
	if state == "" {
		return &nifChecks{loaded: true}
	}
	return &nifChecks{path: filepath.Join(state, file)}
}

// take records one check at now when both limits allow it. Otherwise it
// returns the time when the next check is allowed.
func (n *nifChecks) take(now time.Time, perHour, perDay int) (retryAt time.Time, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.load(); err != nil {
		return time.Time{}, err
	}
	n.times = slices.DeleteFunc(n.times, func(t time.Time) bool { return !t.After(now.Add(-nifCheckDay)) })
	if wait := freeAt(n.times, now, nifCheckDay, perDay); !wait.IsZero() {
		retryAt = wait
	}
	if wait := freeAt(n.times, now, nifCheckHour, perHour); wait.After(retryAt) {
		retryAt = wait
	}
	if !retryAt.IsZero() {
		return retryAt, nil
	}
	n.times = append(n.times, now)
	return time.Time{}, n.save()
}

// giveBack drops the check that take recorded at at: it did not count.
func (n *nifChecks) giveBack(at time.Time) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	i := slices.IndexFunc(n.times, at.Equal)
	if i < 0 {
		return nil
	}
	n.times = slices.Delete(n.times, i, i+1)
	return n.save()
}

// freeAt is when a window of length d ending at now holds fewer than limit
// checks; zero when it already does. times is sorted.
func freeAt(times []time.Time, now time.Time, d time.Duration, limit int) time.Time {
	from := now.Add(-d)
	in := times[len(times)-countAfter(times, from):]
	if len(in) < limit {
		return time.Time{}
	}
	return in[len(in)-limit].Add(d)
}

func countAfter(times []time.Time, from time.Time) int {
	n := 0
	for _, t := range times {
		if t.After(from) {
			n++
		}
	}
	return n
}

func (n *nifChecks) load() error {
	if n.loaded {
		return nil
	}
	b, err := os.ReadFile(n.path)
	if errors.Is(err, fs.ErrNotExist) {
		n.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	var f nifChecksFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s: %w", n.path, err)
	}
	slices.SortFunc(f.Checks, func(a, b time.Time) int { return a.Compare(b) })
	n.times, n.loaded = f.Checks, true
	return nil
}

// save writes the file whole and renames it into place.
func (n *nifChecks) save() error {
	if n.path == "" {
		return nil
	}
	b, err := json.Marshal(nifChecksFile{Checks: n.times})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(n.path), traceDirMode); err != nil {
		return err
	}
	tmp := n.path + ".tmp"
	if err := os.WriteFile(tmp, b, nifChecksFileMode); err != nil {
		return err
	}
	return os.Rename(tmp, n.path)
}

// nifCheck is nif.check: one NIF and name against the census of the AEAT,
// within the policy and the limits of the broker. The audit log has the
// masked NIF and the result; never the full NIF or the name.
func (b *Broker) nifCheck(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	if !cfg.NIFCheck.Enabled {
		e := proto.Errorf(proto.CodeNotAllowed, "the NIF check is off on this broker; the administrator turns it on with: %s", nifCheckOnCommand)
		e.Detail = proto.DetailNIFChecks
		return nil, e
	}
	var args proto.NIFCheckArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	if !nif.Check(args.NIF) {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "nif must be a NIF, NIE or CIF with its right control character")
	}
	name, ok := nif.Name(args.Name)
	if !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "name must have 1 to %d letters, digits, spaces or .,'-&ºª", nif.MaxNameLength)
	}
	rec.NIF = nif.Mask(args.NIF)
	if cfg.Environment == aeat.Preproduction {
		return nil, notInPreproduction("the NIF check")
	}
	now := b.opts.Clock()
	retryAt, err := b.nifChecks.take(now, cfg.NIFCheck.PerHour, cfg.NIFCheck.PerDay)
	if err != nil {
		b.log.Printf("nif check: the count of checks: %v", err)
		return nil, proto.Errorf(proto.CodeInternal, "the broker cannot read or keep its count of NIF checks")
	}
	if !retryAt.IsZero() {
		e := proto.Errorf(proto.CodeRateLimited, "the NIF checks of this broker are spent (%d an hour, %d a day); next one at %s",
			cfg.NIFCheck.PerHour, cfg.NIFCheck.PerDay, moment(retryAt))
		e.Detail, e.RetryAt, e.RetryAfterSeconds = proto.DetailNIFChecks, moment(retryAt), retryAfterSeconds(retryAt.Sub(now))
		return nil, e
	}
	res, perr := b.vnif(ctx, cfg, args.NIF, name)
	if perr != nil {
		return nil, perr
	}
	rec.NIFResult = res.Result
	return res, nil
}

// censusName is admin.census_name: setup checks the holder NIF with the
// name of the certificate once. It is not a caller's check: the limits
// and the switch of nif.check do not apply.
func (b *Broker) censusName(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.CensusNameArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	name, ok := nif.Name(args.Name)
	if !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "name must have 1 to %d letters, digits, spaces or .,'-&ºª", nif.MaxNameLength)
	}
	if cfg.Environment == aeat.Preproduction {
		return nil, notInPreproduction("the NIF check")
	}
	res, perr := b.vnif(ctx, cfg, b.holder, name)
	if perr != nil {
		return nil, perr
	}
	rec.NIFResult = res.Result
	return res, nil
}

func (b *Broker) vnif(ctx context.Context, cfg *config.Config, n, name string) (proto.NIFCheckResult, *proto.Error) {
	callCtx, cancel := context.WithTimeout(ctx, aeatTimeout(cfg))
	defer cancel()
	resp, err := b.aeat.VNif(callCtx, soap.VNifRequest{NIF: n, Name: name})
	if err != nil {
		return proto.NIFCheckResult{}, aeatError(err, "")
	}
	res := proto.NIFCheckResult{NIF: nif.Mask(n)}
	switch resp.Result {
	case soap.VNifIdentified:
		res.Result, res.CensusName = proto.NIFIdentified, resp.Name
	case soap.VNifNotIdentified:
		res.Result = proto.NIFNotIdentified
	case soap.VNifSimilar:
		res.Result, res.CensusName = proto.NIFSimilar, resp.Name
	}
	return res, nil
}

func notInPreproduction(what string) *proto.Error {
	return proto.Errorf(proto.CodeNotInPreproduction, "%s is not available in pre-production: the AEAT has no such service there; nothing was sent", what)
}
