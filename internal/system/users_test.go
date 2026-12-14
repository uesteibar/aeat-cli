package system

import (
	"reflect"
	"strings"
	"testing"
)

const passwdSample = `root:x:0:0::/root:/usr/bin/bash
bin:x:1:1::/:/usr/bin/nologin
ana:x:1000:1000:Ana:/home/ana:/usr/bin/zsh
agent:x:1001:1001::/home/agent:/bin/bash
backup:x:1002:1002::/home/backup:/sbin/nologin
ghost:x:1003:1003::/home/ghost:/bin/false
nobody:x:65534:65534:Kernel Overflow User:/:/usr/bin/nologin
svc:x:900:900::/var/lib/svc:/bin/sh
big:x:70000:70000::/home/big:/bin/sh
empty:x:1004:1004::/home/empty:
# a comment
broken line
`

func TestParsePasswd(t *testing.T) {
	users, err := ParsePasswd(strings.NewReader(passwdSample))
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 10 {
		t.Fatalf("got %d users, want 10: %+v", len(users), users)
	}
	want := User{Name: "agent", UID: 1001, GID: 1001, Home: "/home/agent", Shell: "/bin/bash"}
	if users[3] != want {
		t.Errorf("users[3] = %+v, want %+v", users[3], want)
	}
}

func TestLoginUsers(t *testing.T) {
	users, err := ParsePasswd(strings.NewReader(passwdSample))
	if err != nil {
		t.Fatal(err)
	}
	defs := ParseLoginDefs(strings.NewReader("# comment\nUID_MIN\t\t\t 1000\nUID_MAX 60000\nGID_MIN 1000\n"))
	var names []string
	for _, u := range LoginUsers(users, defs) {
		names = append(names, u.Name)
	}
	// root, system accounts, nologin, false, an empty shell and a UID past
	// UID_MAX are not users a person logs in as.
	if want := []string{"ana", "agent"}; !reflect.DeepEqual(names, want) {
		t.Errorf("login users = %v, want %v", names, want)
	}
}

func TestLoginDefsDefaults(t *testing.T) {
	defs := ParseLoginDefs(strings.NewReader("UID_MIN junk\n"))
	if defs.UIDMin != DefaultUIDMin || defs.UIDMax != DefaultUIDMax {
		t.Errorf("defaults = %+v", defs)
	}
	defs = ParseLoginDefs(strings.NewReader("UID_MIN 500\n"))
	if defs.UIDMin != 500 {
		t.Errorf("UID_MIN = %d, want 500", defs.UIDMin)
	}
}

const groupSample = `root:x:0:root
wheel:x:998:ana
docker:x:970:ana,agent
disk:x:6:
aeat:x:969:
agent:x:1001:
lxd:x:971:backup
`

func TestParseGroupAndMembership(t *testing.T) {
	groups, err := ParseGroup(strings.NewReader(groupSample))
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 7 {
		t.Fatalf("got %d groups", len(groups))
	}
	agent := User{Name: "agent", UID: 1001, GID: 1001}
	if got, want := GroupsOf(agent, groups), []string{"docker", "agent"}; !reflect.DeepEqual(got, want) {
		t.Errorf("groups of agent = %v, want %v", got, want)
	}
	// The primary group counts even when the user is not listed in it.
	diskUser := User{Name: "d", GID: 6}
	if got, want := GroupsOf(diskUser, groups), []string{"disk"}; !reflect.DeepEqual(got, want) {
		t.Errorf("groups of d = %v, want %v", got, want)
	}
}
