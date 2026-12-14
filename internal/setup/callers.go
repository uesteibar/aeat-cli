package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// errCallers marks a choice of callers that the person must redo.
var errCallers = errors.New("callers refused")

// chooseCallers sets the local callers from the flags or from the list.
// A user that can become root without a password needs the person's
// consent: --accept-root-risk, or a yes when it is chosen in the list.
func (s *session) chooseCallers(ctx context.Context) error {
	switch {
	case s.o.AllUsers:
		s.allUsers = true
	case len(s.o.Callers) > 0:
		names, err := s.checkCallers(ctx, s.o.Callers, func(u string) string { return fmt.Sprintf(s.t.RootRiskHintFlags, u) })
		if err != nil {
			return refuse("%v", err)
		}
		s.callers = names
	case s.o.Location == LocationDedicated:
		return nil
	default:
		if err := s.askCallers(ctx, nil, false); err != nil {
			return err
		}
	}
	s.showCallers()
	return nil
}

func (s *session) showCallers() {
	switch {
	case s.allUsers:
		s.line(MarkOK, s.t.CallersChosenAll)
	case len(s.callers) == 0:
		s.line(MarkOK, s.t.CallersChosenNone)
	default:
		s.line(MarkOK, fmt.Sprintf(s.t.CallersChosen, strings.Join(s.callers, listSeparator)))
	}
}

// askCallers shows the list until the answer is acceptable. marked are
// the callers marked when it opens.
func (s *session) askCallers(ctx context.Context, marked []string, all bool) error {
	q, err := s.callersQuestion(ctx, marked, all)
	if err != nil {
		return err
	}
	for {
		a, err := s.d.UI.Ask(ctx, q)
		if err != nil {
			return err
		}
		if slices.Contains(a.Values, ValueAll) {
			s.allUsers, s.callers = true, nil
			return nil
		}
		if len(a.Values) == 0 {
			s.line(MarkFailed, s.t.CallersNone)
			continue
		}
		names, err := s.checkCallers(ctx, a.Values, nil)
		if errors.Is(err, errCallers) {
			continue
		}
		if err != nil {
			return err
		}
		s.allUsers, s.callers = false, names
		return nil
	}
}

func (s *session) callersQuestion(ctx context.Context, marked []string, all bool) (Question, error) {
	users, err := s.d.Machine.LoginUsers()
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.UsersUnreadable, err))
		return Question{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	q := Question{
		ID: QuestionCallers, Kind: AskMulti, Step: s.step(), Text: s.t.CallersQuestion, Hint: s.t.CallersHint,
		Empty: s.t.CallersNone,
	}
	for _, u := range users {
		opt := Option{Value: u.Name, Label: u.Name, Note: strconv.FormatUint(uint64(u.UID), 10), Marked: slices.Contains(marked, u.Name)}
		r := s.d.Machine.RootRisk(ctx, u)
		switch _, short := s.rootReason(r); {
		case r.Exposed():
			opt.Warning = fmt.Sprintf(s.t.CallerRootRisk, short)
		case r.Sudo == system.SudoPassword:
			opt.Warning = s.t.CallerSudoPassword
		case dockerIdle(r):
			opt.Warning = s.t.CallerDockerIdle
		}
		q.Options = append(q.Options, opt)
	}
	q.Options = append(q.Options, Option{Value: ValueAll, Label: s.t.CallersAll, All: true, Marked: all})
	return q, nil
}

// checkCallers checks that each user exists, and that one that can become
// root without a password is allowed: by the flag, or else by the
// person's answer when there is no hint. hint gives the fix of a refusal
// for the user. A no is errCallers, as a refusal is.
func (s *session) checkCallers(ctx context.Context, names []string, hint func(user string) string) ([]string, error) {
	var out []string
	s.exposed = nil
	for _, name := range names {
		if slices.Contains(out, name) {
			continue
		}
		u, ok, err := s.d.Machine.LookupUser(name)
		if err != nil {
			s.line(MarkFailed, fmt.Sprintf(s.t.UsersUnreadable, err))
			return nil, err
		}
		if !ok {
			s.line(MarkFailed, fmt.Sprintf(s.t.NoSuchUser, name))
			return nil, fmt.Errorf("%w: no user %q", errCallers, name)
		}
		if err := s.checkRootRisk(ctx, u, hint); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, nil
}

func (s *session) checkRootRisk(ctx context.Context, u system.User, hint func(user string) string) error {
	r := s.d.Machine.RootRisk(ctx, u)
	long, short := s.rootReason(r)
	switch {
	case r.Exposed() && s.o.AcceptRootRisk:
		s.line(MarkWarning, fmt.Sprintf(s.t.RootRisk, u.Name, long))
		s.exposed = append(s.exposed, u.Name)
	case r.Exposed() && hint == nil:
		yes, err := s.allowRootRisk(ctx, u.Name, short)
		if err != nil {
			return err
		}
		if !yes {
			return fmt.Errorf("%w: %s not allowed", errCallers, u.Name)
		}
		s.exposed = append(s.exposed, u.Name)
	case r.Exposed():
		s.line(MarkFailed, fmt.Sprintf(s.t.RootRisk, u.Name, long), hint(u.Name))
		return fmt.Errorf("%w: %s can become root", errCallers, u.Name)
	case r.Sudo == system.SudoPassword:
		s.line(MarkWarning, fmt.Sprintf(s.t.RootSudoPassword, u.Name))
	case dockerIdle(r):
		s.line(MarkWarning, u.Name+": "+s.t.CallerDockerIdle)
	}
	if r.SudoErr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.SudoUnknown, u.Name))
	}
	return nil
}

// allowRootRisk says what choosing a user that can become root means and
// asks whether to allow it anyway, No by default (design, section 4).
func (s *session) allowRootRisk(ctx context.Context, name, reason string) (bool, error) {
	title := fmt.Sprintf(s.t.RootRiskTitle, name)
	s.show(Event{Kind: KindLine, Mark: MarkWarning, Text: title + " (" + reason + ").", Strong: title,
		Lines: []string{fmt.Sprintf(s.t.RootRiskWhy, name)}})
	a, err := s.d.UI.Ask(ctx, Question{
		ID: QuestionRootRisk, Kind: AskConfirm, Text: fmt.Sprintf(s.t.RootRiskAllow, name), Yes: s.t.Yes, No: s.t.No,
	})
	return a.Yes, err
}
