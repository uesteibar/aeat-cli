package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/style"
)

// seenFile keeps, in the config dir of the user, the pending items that
// aeat notifications check has already reported.
const (
	seenFile    = "seen.json"
	seenVersion = 1
	seenMode    = 0o600
	seenDirMode = 0o700
)

// expiringDays: a notification whose last day is at most this many days
// away is expiring, and check reports it once more.
const expiringDays = 3

// Why check reports an item.
const (
	reasonNew      = "new"      // not reported before
	reasonExpiring = "expiring" // reported before, now expiring
	reasonSeen     = "seen"     // reported before; only with --all
)

// checkResult is the JSON result of aeat notifications check.
type checkResult struct {
	Pending int         `json:"pending"` // pending items now
	Items   []checkItem `json:"items"`   // the items reported
}

type checkItem struct {
	Reason string `json:"reason"`
	proto.Item
}

// seenState is the content of seenFile.
type seenState struct {
	V     int                 `json:"v"`
	Items map[string]seenItem `json:"items"`
}

type seenItem struct {
	Expiring bool `json:"expiring,omitempty"` // reported while expiring
}

// check lists the pending items and reports the ones this user has not
// seen, and the ones that are now expiring. It only lists: it never
// downloads and never opens. The state changes only after the list
// succeeds.
func (r *runner) check(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	dir := client.ConfigDir(r.env.Getenv)
	if dir == "" {
		return r.internal(r.t.Internal, errors.New("no HOME and no "+client.EnvConfigDir))
	}
	path := filepath.Join(dir, seenFile)
	seen, err := readSeen(path)
	if err != nil {
		return r.internal(sprintf(r.t.SeenBroken, path), err)
	}
	var list proto.ListResult
	resp, perr := r.call(proto.VerbList, proto.ListArgs{Pending: true}, &list)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	res := checkResult{Pending: len(list.Items), Items: []checkItem{}}
	next := seenState{V: seenVersion, Items: map[string]seenItem{}}
	review := 0
	for _, it := range list.Items {
		before, known := seen.Items[it.ID]
		expiring := it.Deadline != nil && it.Deadline.DaysLeft >= 0 && it.Deadline.DaysLeft <= expiringDays
		reason := reasonSeen
		switch {
		case !known:
			reason = reasonNew
		case expiring && !before.Expiring:
			reason = reasonExpiring
		}
		next.Items[it.ID] = seenItem{Expiring: expiring || before.Expiring}
		if reason != reasonSeen {
			review++
		}
		if reason != reasonSeen || r.line.has(flagAll) {
			res.Items = append(res.Items, checkItem{Reason: reason, Item: it})
		}
	}
	if err := writeSeen(path, next); err != nil {
		return r.internal(sprintf(r.t.SeenBroken, path), err)
	}
	o := outcome{result: res, text: r.checkText(forScreen(res), review), warnings: resp.Warnings}
	if review > 0 {
		o.exit = proto.ExitNew
	}
	return o
}

// internal is an error of this CLI: the line first, then the detail.
func (r *runner) internal(first string, err error) outcome {
	e := proto.Errorf(proto.CodeInternal, "%v", err)
	return outcome{err: e, lines: []string{first, err.Error()}}
}

// Columns of the check table.
const (
	checkColType    = 2
	checkColSubject = 4
)

// checkText heads with what to review, then the items: those with a
// deadline first, the closest first. The JSON keeps the order of the list.
func (r *runner) checkText(res checkResult, review int) string {
	t := r.t
	head := r.out.Bold(sprintf(t.CheckToReview, review))
	if review == 0 {
		head = r.out.Bold(t.CheckNothingNew)
	}
	if len(res.Items) == 0 {
		return head + "\n"
	}
	items := slices.Clone(res.Items)
	slices.SortStableFunc(items, func(a, b checkItem) int {
		switch {
		case a.Deadline == nil && b.Deadline == nil:
			return 0
		case a.Deadline == nil:
			return 1
		case b.Deadline == nil:
			return -1
		}
		return cmp.Compare(a.Deadline.DaysLeft, b.Deadline.DaysLeft)
	})
	rows := make([][]string, len(items))
	for i, it := range items {
		rows[i] = []string{it.ID, r.reason(it.Reason), r.kind(it.Type), r.lastDay(it.Item), it.Subject}
	}
	table := r.out.Table(style.Table{
		Header: []string{t.ColID, t.ColReason, t.ColType, t.ColLastDay, t.ColSubject},
		Rows:   rows,
		Width:  r.width,
		Fit:    checkColSubject,
		Drop:   []int{checkColType},
		Want:   subjectWant,
	})
	return head + "\n\n" + strings.Join(table, "\n") + "\n"
}

func (r *runner) reason(s string) string {
	switch s {
	case reasonNew:
		return r.t.ReasonNew
	case reasonExpiring:
		return r.t.ReasonExpiring
	}
	return r.t.ReasonSeen
}

// readSeen reads the state; a missing file is an empty state.
func readSeen(path string) (seenState, error) {
	s := seenState{V: seenVersion, Items: map[string]seenItem{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	if s.V != seenVersion {
		return s, fmt.Errorf("version %d, want %d", s.V, seenVersion)
	}
	if s.Items == nil {
		s.Items = map[string]seenItem{}
	}
	return s, nil
}

// writeSeen replaces the state at once: a new file in the same folder,
// then a rename. Only the items still pending stay in it.
func writeSeen(path string, s seenState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, seenDirMode); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+seenFile+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(seenMode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
