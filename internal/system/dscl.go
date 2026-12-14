package system

import (
	"bufio"
	"context"
	"io"
	"strconv"
	"strings"
)

// macOS keeps its users and groups in Directory Services, not in
// /etc/passwd and /etc/group: dscl reads them.
const (
	CmdDscl       = "/usr/bin/dscl"
	dsclLocal     = "."
	dsclReadAll   = "-readall"
	DsclUsers     = "/Users"
	DsclGroups    = "/Groups"
	dsclRecordEnd = "-"

	attrName    = "RecordName"
	attrUID     = DsclUniqueID
	attrGID     = DsclPrimaryGroupID
	attrHome    = DsclNFSHomeDirectory
	attrShell   = DsclUserShell
	attrMembers = "GroupMembership"
)

// Attributes of a user record that setup writes.
const (
	DsclUniqueID         = "UniqueID"
	DsclPrimaryGroupID   = "PrimaryGroupID"
	DsclNFSHomeDirectory = "NFSHomeDirectory"
	DsclUserShell        = "UserShell"
	DsclPassword         = "Password"
	DsclIsHidden         = "IsHidden"
)

// DarwinLoginDefs is the user ID range of the people of a Mac: macOS gives
// the first person 501.
var DarwinLoginDefs = LoginDefs{UIDMin: 501, UIDMax: DefaultUIDMax}

// dsclRecord is one record of dscl -readall: each attribute and its values.
type dsclRecord map[string][]string

func (r dsclRecord) first(attr string) string {
	if v := r[attr]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (r dsclRecord) id(attr string) (uint32, bool) {
	n, err := strconv.ParseUint(r.first(attr), 10, 32)
	return uint32(n), err == nil
}

// parseDscl reads the output of dscl -readall. A record ends at a line
// with a dash. "Attr: a b" holds the values a and b; a value with a space
// comes on its own line, indented, after "Attr:".
func parseDscl(r io.Reader) ([]dsclRecord, error) {
	var out []dsclRecord
	cur, last := dsclRecord{}, ""
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == dsclRecordEnd:
			out = append(out, cur)
			cur, last = dsclRecord{}, ""
		case strings.HasPrefix(line, " "):
			if last != "" {
				cur[last] = append(cur[last], strings.TrimSpace(line))
			}
		default:
			attr, values, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			last = attr
			cur[attr] = append(cur[attr], strings.Fields(values)...)
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out, sc.Err()
}

// ParseDsclUsers reads dscl . -readall /Users. A record without a name or
// a user ID that is not a number (nobody has -2) is skipped.
func ParseDsclUsers(r io.Reader) ([]User, error) {
	recs, err := parseDscl(r)
	var users []User
	for _, rec := range recs {
		uid, ok1 := rec.id(attrUID)
		gid, ok2 := rec.id(attrGID)
		name := rec.first(attrName)
		if name == "" || !ok1 || !ok2 {
			continue
		}
		users = append(users, User{Name: name, UID: uid, GID: gid, Home: rec.first(attrHome), Shell: rec.first(attrShell)})
	}
	return users, err
}

// ParseDsclGroups reads dscl . -readall /Groups, as ParseDsclUsers.
func ParseDsclGroups(r io.Reader) ([]Group, error) {
	recs, err := parseDscl(r)
	var groups []Group
	for _, rec := range recs {
		gid, ok := rec.id(attrGID)
		name := rec.first(attrName)
		if name == "" || !ok {
			continue
		}
		groups = append(groups, Group{Name: name, GID: gid, Members: rec[attrMembers]})
	}
	return groups, err
}

// DsclReadAll runs dscl . -readall on a directory of records, with only
// the attributes these parsers read.
func DsclReadAll(ctx context.Context, run Runner, dir string) ([]byte, error) {
	args := []string{dsclLocal, dsclReadAll, dir, attrName, attrGID}
	if dir == DsclUsers {
		args = append(args, attrUID, attrHome, attrShell)
	} else {
		args = append(args, attrMembers)
	}
	return run.Run(ctx, nil, CmdDscl, args...)
}
