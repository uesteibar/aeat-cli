package system

import (
	"reflect"
	"strings"
	"testing"
)

// dsclUsersSample is the shape of dscl . -readall /Users on macOS: records
// apart by a dash, a value with a space on its own indented line.
const dsclUsersSample = `NFSHomeDirectory: /var/empty
PrimaryGroupID: -2
RecordName: nobody
UniqueID: -2
UserShell: /usr/bin/false
-
NFSHomeDirectory: /var/root /private/var/root
PrimaryGroupID: 0
RecordName:
 root
 BUILTIN\Local System
UniqueID: 0
UserShell: /bin/sh
-
NFSHomeDirectory:
 /Users/Ana Garcia
PrimaryGroupID: 20
RecordName: ana
UniqueID: 501
UserShell: /bin/zsh
-
NFSHomeDirectory: /Users/agent
PrimaryGroupID: 20
RecordName: agent
UniqueID: 502
UserShell: /bin/bash
-
NFSHomeDirectory: /var/empty
PrimaryGroupID: 451
RecordName: _aeat
UniqueID: 451
UserShell: /usr/bin/false
-
RecordName: broken
`

const dsclGroupsSample = `GroupMembership: root ana
PrimaryGroupID: 80
RecordName: admin
-
PrimaryGroupID: 452
RecordName: aeat
-
GroupMembership: agent
PrimaryGroupID: 20
RecordName: staff
`

func TestParseDsclUsers(t *testing.T) {
	users, err := ParseDsclUsers(strings.NewReader(dsclUsersSample))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range users {
		names = append(names, u.Name)
	}
	if want := []string{"root", "ana", "agent", "_aeat"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %q, want %q (a negative id or no id is skipped)", names, want)
	}
	want := User{Name: "ana", UID: 501, GID: 20, Home: "/Users/Ana Garcia", Shell: "/bin/zsh"}
	if users[1] != want {
		t.Errorf("users[1] = %+v, want %+v", users[1], want)
	}
	login := LoginUsers(users, DarwinLoginDefs)
	if len(login) != 2 || login[0].Name != "ana" || login[1].Name != "agent" {
		t.Errorf("login users = %+v, want ana and agent", login)
	}
}

func TestParseDsclGroups(t *testing.T) {
	groups, err := ParseDsclGroups(strings.NewReader(dsclGroupsSample))
	if err != nil {
		t.Fatal(err)
	}
	want := []Group{
		{Name: "admin", GID: 80, Members: []string{"root", "ana"}},
		{Name: "aeat", GID: 452},
		{Name: "staff", GID: 20, Members: []string{"agent"}},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("groups = %+v, want %+v", groups, want)
	}
}
