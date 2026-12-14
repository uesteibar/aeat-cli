package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Exit codes of aeat notifications check.
const (
	exitNothingNew = 0
	exitNewItems   = 10
)

// Reasons of a reported item.
const (
	reasonNew      = "new"
	reasonExpiring = "expiring"
	reasonSeen     = "seen"
)

// The pending items of the default scenario: notification 1 (last day
// 9 Dec 2026), notification 2 (rejected), communications 4 and 5.
var pendingIDs = []string{pendingN, rejectedN, pendingC, "0000000000005"}

type checkResult struct {
	Pending int         `json:"pending"`
	Items   []checkItem `json:"items"`
}

type checkItem struct {
	Reason string `json:"reason"`
	proto.Item
}

func runCheck(t *testing.T, c *caller, want int, args ...string) checkResult {
	t.Helper()
	r := c.run(append([]string{"notifications", "check", "--json"}, args...)...)
	wantExit(t, r, want)
	return decodeResult[checkResult](t, r.response(t))
}

func reasons(res checkResult) map[string]string {
	m := map[string]string{}
	for _, it := range res.Items {
		m[it.ID] = it.Reason
	}
	return m
}

func TestCheckReportsOnlyItemsNotSeenBefore(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())

	first := runCheck(t, c, exitNewItems)
	if first.Pending != len(pendingIDs) || len(first.Items) != len(pendingIDs) {
		t.Fatalf("first check: %+v", first)
	}
	for _, id := range pendingIDs {
		if reasons(first)[id] != reasonNew {
			t.Fatalf("first check: %s is not new: %+v", id, first)
		}
	}
	second := runCheck(t, c, exitNothingNew)
	if second.Pending != len(pendingIDs) || len(second.Items) != 0 {
		t.Fatalf("second check: %+v", second)
	}
	if n := accesoCalls(l); n != 0 {
		t.Fatalf("check called Acceso %d times", n)
	}
	info, err := os.Stat(filepath.Join(l.Dir.Client(), "seen.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("seen.json mode %v", info.Mode().Perm())
	}
}

func TestCheckAllReportsEveryPendingItem(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	runCheck(t, c, exitNewItems)
	all := runCheck(t, c, exitNothingNew, "--all")
	if len(all.Items) != len(pendingIDs) {
		t.Fatalf("--all: %+v", all)
	}
	for _, id := range pendingIDs {
		if reasons(all)[id] != reasonSeen {
			t.Fatalf("--all: %s: %+v", id, all)
		}
	}
}

func TestCheckReportsAnExpiringItemAgainOnce(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	runCheck(t, c, exitNewItems)

	// 7 Dec: notification 1 has 2 days left.
	if err := l.SetNow(time.Date(2026, 12, 7, 10, 0, 0, 0, time.FixedZone("CET", 3600))); err != nil {
		t.Fatal(err)
	}
	again := runCheck(t, c, exitNewItems)
	if len(again.Items) != 1 || again.Items[0].ID != pendingN || again.Items[0].Reason != reasonExpiring {
		t.Fatalf("expiring: %+v", again)
	}
	if d := again.Items[0].Deadline; d == nil || d.LastDay != "2026-12-09" || d.DaysLeft != 2 {
		t.Fatalf("deadline: %+v", again.Items[0].Deadline)
	}
	runCheck(t, c, exitNothingNew)
	all := runCheck(t, c, exitNothingNew, "--all")
	if reasons(all)[pendingN] != reasonSeen {
		t.Fatalf("--all after the expiring report: %+v", all)
	}
	if n := accesoCalls(l); n != 0 {
		t.Fatalf("check called Acceso %d times", n)
	}
}

func TestCheckText(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	r := c.run("notifications", "check", "--lang", "en")
	wantExit(t, r, exitNewItems)
	for _, id := range pendingIDs {
		if !strings.Contains(r.out, id) {
			t.Fatalf("first check does not name %s:\n%s", id, r.out)
		}
	}
	r = c.run("notifications", "check", "--lang", "en")
	wantExit(t, r, exitNothingNew)
	if slices.ContainsFunc(pendingIDs, func(id string) bool { return strings.Contains(r.out, id) }) {
		t.Fatalf("second check names an item:\n%s", r.out)
	}
}

func TestCheckRefusesADamagedState(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	path := filepath.Join(l.Dir.Client(), "seen.json")
	damaged := []byte("{not json")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	r := c.run("notifications", "check", "--json")
	wantExit(t, r, proto.ExitInternal)
	if got, _ := os.ReadFile(path); string(got) != string(damaged) {
		t.Fatalf("check rewrote a damaged state: %q", got)
	}
	if len(l.Fake.Calls()) != 0 {
		t.Fatal("check called the AEAT with a damaged state")
	}
}

func TestAFailedCheckMarksNothingSeen(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	if err := l.Fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultHTTP500, Count: 1}); err != nil {
		t.Fatal(err)
	}
	r := c.run("notifications", "check", "--json")
	wantExit(t, r, proto.ExitAEAT)
	if e := r.response(t).Error; e == nil || e.Code != proto.CodeAEATError && e.Code != proto.CodeAEATUnreachable {
		t.Fatalf("failed check: %s", r.out)
	}
	if res := runCheck(t, c, exitNewItems); len(res.Items) != len(pendingIDs) {
		t.Fatalf("after a failed check: %+v", res)
	}
}
