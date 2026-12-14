package client_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// refusingSocket is a socket that the kernel refuses to this process and
// that gives write access to its group: the owner bits, which come first,
// are empty. It returns the group of the file.
func refusingSocket(t *testing.T, mode os.FileMode) (string, int) {
	t.Helper()
	path := filepath.Join(shortDir(t), "broker.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, int(info.Sys().(*syscall.Stat_t).Gid)
}

// A caller of the local broker whose session started before the group gets
// another error than a user who is not a caller. Any doubt gives the
// answer of a user who is not a caller.
func TestRefusalOfTheLocalSocket(t *testing.T) {
	const (
		user         = "alice"
		primaryGroup = 4242
		groupMode    = os.FileMode(0o060)
	)
	listed := func(socket string) string {
		return fmt.Sprintf("[callers]\nlocal = [%q]\n[listen]\nsocket = %q\n", user, socket)
	}
	member := func(gid int) string { return fmt.Sprintf("aeat:x:%d:bob,%s\n", gid, user) }

	cases := []struct {
		name    string
		config  func(socket string) string // nil: no configuration file
		groups  func(gid int) string
		inGroup bool // the process has the group already
		mode    os.FileMode
		want    string
	}{
		{"a caller whose session lacks the group", listed, member, false, groupMode, proto.CodeSessionNeedsGroup},
		{"every user is a caller", func(socket string) string {
			return fmt.Sprintf("[callers]\nlocal_all = true\n[listen]\nsocket = %q\n", socket)
		}, member, false, groupMode, proto.CodeSessionNeedsGroup},
		{"not in the list of callers", func(socket string) string {
			return fmt.Sprintf("[callers]\nlocal = [\"bob\"]\n[listen]\nsocket = %q\n", socket)
		}, member, false, groupMode, proto.CodeNotCaller},
		{"a caller that is not in the group", listed, func(gid int) string {
			return fmt.Sprintf("aeat:x:%d:bob\n", gid)
		}, false, groupMode, proto.CodeNotCaller},
		{"the session has the group", listed, member, true, groupMode, proto.CodeNotCaller},
		{"no configuration", nil, member, false, groupMode, proto.CodeNotCaller},
		{"a configuration that does not parse", func(string) string { return "[callers\n" }, member, false, groupMode, proto.CodeNotCaller},
		{"the configuration of another socket", func(string) string { return listed("/run/other/broker.sock") }, member, false, groupMode, proto.CodeNotCaller},
		{"the socket has another group", listed, func(gid int) string {
			return fmt.Sprintf("staff:x:%d:%s\n", gid, user)
		}, false, groupMode, proto.CodeNotCaller},
		{"the group may not use the socket", listed, member, false, 0, proto.CodeNotCaller},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			socket, gid := refusingSocket(t, tc.mode)
			dir := t.TempDir()
			session := &client.Session{
				ConfigPath: filepath.Join(dir, "config.toml"),
				GroupFile:  filepath.Join(dir, "group"),
				User:       func() (string, uint32, error) { return user, primaryGroup, nil },
				Groups: func() ([]int, error) {
					if tc.inGroup {
						return []int{primaryGroup, gid}, nil
					}
					return []int{primaryGroup}, nil
				},
			}
			if tc.config != nil {
				writeFile(t, session.ConfigPath, tc.config(socket))
			}
			writeFile(t, session.GroupFile, tc.groups(gid))

			_, perr := client.Target{Socket: socket, Session: session}.Do(context.Background(), proto.VerbStatus, nil, nil)
			wantCode(t, perr, tc.want)
			if tc.want == proto.CodeSessionNeedsGroup && perr.Caller != user {
				t.Fatalf("caller %q, want %q", perr.Caller, user)
			}
		})
	}
}
