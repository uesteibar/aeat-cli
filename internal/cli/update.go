package cli

import (
	"fmt"
	"runtime"
	"time"

	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	commandUpdate = "update"
	// fixUpdate installs the newest release.
	fixUpdate = "sudo aeat " + commandUpdate
	// updateTimeout bounds each request of aeat update, the download of
	// the binary included.
	updateTimeout = 5 * time.Minute
)

// selfUpdate is aeat update: --check tells without root; the other forms
// change the binary and need root.
func (r *runner) selfUpdate(args []string) outcome {
	u := setup.SelfUpdate{Installed: r.env.Version, Check: r.line.has(flagCheck), Arch: runtime.GOARCH}
	n := 0
	if r.line.has(flagVersion) {
		n = 1
	}
	if o := r.exactArgs(args, n, "aeat update --version vX.Y.Z"); o != nil {
		return *o
	}
	if n == 1 {
		u.Version = args[0]
	}
	if r.line.has(flagFrom) {
		u.From = r.flag(flagFrom)
	}
	if r.line.has(flagChannel) {
		ch, ok := update.ParseChannel(r.flag(flagChannel))
		if !ok {
			return r.usage(r.t.UpdateChannel, flagChannel)
		}
		u.Channel = ch
	}
	rollback := r.line.has(flagRollback)
	for _, pair := range [][2]string{
		{flagRollback, flagCheck}, {flagRollback, flagFrom}, {flagRollback, flagVersion}, {flagRollback, flagChannel},
		{flagCheck, flagFrom}, {flagCheck, flagYes},
	} {
		if r.line.has(pair[0]) && r.line.has(pair[1]) {
			return r.usage(r.t.UpdateApart, pair[0], pair[1])
		}
	}
	run := func(a *admin) (any, error) {
		a.o.Yes = r.line.has(flagYes)
		if rollback {
			return setup.RollBack(r.ctx, a.d, a.o)
		}
		src, err := r.releases()
		if err != nil {
			return nil, err
		}
		u.Source = src
		return setup.RunSelfUpdate(r.ctx, a.d, a.o, u)
	}
	if u.Check {
		return r.onMachine(run)
	}
	return r.asRoot(run)
}

// releases is the release source of aeat update.
func (r *runner) releases() (setup.ReleaseSource, error) {
	if r.env.Releases != nil {
		return r.env.Releases()
	}
	return update.NewSource(updateTimeout)
}

// Commands that never tell of an update: the broker, which calls nothing
// but the AEAT, and the update itself.
var noNotice = map[string]bool{"broker run": true, commandUpdate: true}

// updateCheck asks for the update check; with network the release list
// may be read, which only status and doctor do.
func (r *runner) updateCheck(network bool) update.Result {
	if r.env.Update == nil {
		return update.Result{}
	}
	return r.env.Update(r.ctx, network)
}

// startUpdateCheck runs the check beside the call to the broker, so that
// a slow network adds nothing to it; wait for the result.
func (r *runner) startUpdateCheck() (wait func() update.Result) {
	done := make(chan update.Result, 1)
	go func() { done <- r.updateCheck(true) }()
	return func() update.Result { return <-done }
}

// noticeText is the sentence of a notice.
func (r *runner) noticeText(n *update.Notice) string {
	if n.Security {
		return fmt.Sprintf(r.t.UpdateSecurity, n.Available)
	}
	return fmt.Sprintf(r.t.UpdateAvailable, n.Available)
}

// noticeLines are the notice of status and doctor: an empty line, then the
// notice with the command.
func (r *runner) noticeLines(res update.Result) []string {
	if res.Notice == nil {
		return nil
	}
	r.told = true
	return []string{"", r.out.Warn(r.noticeText(res.Notice)) + "  " + r.out.Hint(fixUpdate)}
}

// securityNotice tells of a security fix on standard error after every
// command, from the cache only, until the machine is updated. Standard
// output, and so --json, stays as it is.
func (r *runner) securityNotice() {
	if r.told || noNotice[r.cmd.path] {
		return
	}
	res := r.updateCheck(false)
	if res.Notice == nil || !res.Notice.Security {
		return
	}
	line := r.errs.Warn(r.noticeText(res.Notice)) + "  " + r.errs.Hint(fixUpdate)
	fmt.Fprintln(r.env.Stderr, r.safe(r.errs, line))
}
