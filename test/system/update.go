package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// The fake release server of the update scenarios runs on the loopback
// of the machine: each folder of releaseRoot is a release. aeat built
// with the test hook reads its releases from the server that
// update.HookFile names, and checks their SHA-256 as a release build.
const (
	releaseRoot   = optDir + "/releases" // macOS keeps / read-only: no /srv
	releaseUnit   = "aeat-fake-release"
	releaseMode   = "release"
	fromFolder    = "/root/aeat-release"
	newerNotes    = "Better notices.\nA second line of notes."
	securityNotes = "Fixes a problem of the socket.\nSecurity: yes"
	brokenRelease = "#!/bin/sh\n" +
		"if [ \"$1\" = --version ]; then echo 'aeat " + newerVersion + "'; exit 0; fi\n" +
		"echo 'a broken release' >&2; exit 1\n"
)

var catalogEN = i18n.EN.T()

// startReleases starts the fake release server and waits for its hook.
func (b *box) startReleases() {
	b.s.note("the fake release server starts on the loopback of %s and writes %s", b.label, update.HookFile)
	_, err := b.quiet("mkdir", "-p", releaseRoot)
	b.s.must(err, "make "+releaseRoot)
	b.s.must(b.background(releaseUnit, releasesLog, fakeBinary, releaseMode, "--dir", releaseRoot, "--hook", update.HookFile),
		"start the fake release server")
	deadline := time.Now().Add(fakeTimeout)
	for {
		out, err := b.quiet("cat", update.HookFile)
		var h update.Hook
		if err == nil && json.Unmarshal([]byte(out), &h) == nil && h.API != "" {
			b.s.printf("fake release server: %s\n", h.API)
			return
		}
		if time.Now().After(deadline) {
			b.s.fatal("the fake release server wrote no hook in %s", fakeTimeout)
		}
		time.Sleep(waitStep)
	}
}

// publish puts a release folder of the host on the release server as tag,
// in place of any release of that tag.
func (b *box) publish(tag, dir string) {
	dst := releaseRoot + "/" + tag
	_, err := b.quiet("rm", "-rf", dst)
	b.s.must(err, "remove "+dst)
	b.s.must(b.copyIn(dir, dst), "publish "+tag)
	b.s.note("the release server publishes %s", tag)
}

// version is what aeat at path says with --version.
func (b *box) version(path string) string {
	out, _ := b.quiet(path, "--version")
	return strings.TrimPrefix(strings.TrimSpace(out), "aeat ")
}

// checking runs aeat as user with the update check on.
func (b *box) checking(user string, args ...string) result {
	return b.as(user, append([]string{"env", "-u", update.EnvNoCheck, "aeat", langFlag, lang}, args...)...)
}

// markInstallSh writes the marker that install.sh writes.
func (b *box) markInstallSh() {
	b.sh("install -d -m 0755 " + setup.LibDir + " && echo " + setup.MarkerInstallSh + " > " + setup.MarkerPath + " && chmod 0644 " + setup.MarkerPath)
}

// kept is the content of what aeat update never touches: the
// configuration, the policy, the callers, the key and the approval.
func (b *box) kept() string {
	out, err := b.quiet("sh", "-c", "find "+setup.ConfigDir+" "+setup.CredentialDir+" "+setup.KeyDir+
		" -type f -exec sha256sum {} + | sort")
	b.s.must(err, "hash the configuration")
	return out
}

// olderInstalled is a machine set up with aeat olderVersion as install.sh
// put it there before the marker, and the fake release server.
func (s *sc) olderInstalled() *box {
	m := s.machine("", machineOptions{fake: true, bin: s.bins.older})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	if !s.ok(m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...), "setup of "+olderVersion) {
		m.journal()
		s.fatal("setup failed")
	}
	m.startReleases()
	return m
}

// cliOnly is a machine with aeat olderVersion installed by root and no
// broker, and the fake release server.
func (s *sc) cliOnly() *box {
	m := s.machine("", machineOptions{fake: true, bin: s.bins.older})
	m.sh("install -m 0755 " + installer + " " + setup.BinaryPath)
	m.startReleases()
	return m
}

// updateRefused checks that aeat update --json failed with code.
func (s *sc) updateRefused(res result, code, what string) bool {
	got := ""
	if res.resp != nil && res.resp.Error != nil {
		got = res.resp.Error.Code
	}
	return s.check(res.code != proto.ExitOK && got == code, "%s: exit %d, error.code %s (want %s)", what, res.code, got, code)
}

// release writes a release folder of bin and lets change alter it.
func (s *sc) release(bin, notes string, change func(dir string)) string {
	dir := s.hostRelease(bin, notes)
	if change != nil {
		change(dir)
	}
	return dir
}

// writeHost writes a file of a release folder.
func (s *sc) writeHost(path string, data []byte, mode os.FileMode) {
	s.must(os.WriteFile(path, data, mode), "write "+path)
}

// hostFile writes a file into the binaries folder of the host.
func (s *sc) hostFile(name, content string) string {
	p := filepath.Join(s.bins.dir, name)
	s.writeHost(p, []byte(content), 0o755)
	return p
}

// updates: the release server has a newer version; anyone may ask, root
// installs it with sudo aeat update, and --rollback brings the older back.
func updates(s *sc) {
	m := s.olderInstalled()
	m.publish(newerVersion, s.release(s.bins.newer, newerNotes, nil))
	before := m.kept()
	s.check(!m.exists(setup.MarkerPath), "an install from before the marker: no %s", setup.MarkerPath)

	s.note("anyone may ask whether a new version is out: no root, nothing changes")
	res := m.aeat(userAgent, "update", "--check")
	s.ok(res, "aeat update --check as "+userAgent)
	s.check(strings.Contains(res.stdout+res.stderr, newerVersion), "update --check names %s", newerVersion)
	s.check(m.version(setup.BinaryPath) == olderVersion, "aeat is still %s", olderVersion)

	s.note("without a terminal, sudo aeat update needs --yes")
	res = m.aeat(userRoot, "update", jsonFlag)
	s.updateRefused(res, proto.CodeInvalidArgument, "update without a terminal and without --yes")
	s.check(m.version(setup.BinaryPath) == olderVersion, "aeat is still %s", olderVersion)

	s.note("sudo aeat update --yes: the verified release, its notes, setup --update and the self-test")
	res = m.aeat(userRoot, "update", "--yes")
	if !s.ok(res, "sudo aeat update --yes") {
		m.journal()
		s.fatal("the update failed")
	}
	out := res.stdout + res.stderr
	s.check(strings.Contains(out, "Better notices.") && strings.Contains(out, olderVersion+" → "+newerVersion),
		"update shows the notes and %s → %s", olderVersion, newerVersion)
	s.check(m.version(setup.BinaryPath) == newerVersion, "%s is %s", setup.BinaryPath, newerVersion)
	s.check(m.owner(setup.BinaryPath) == rootOwned, "%s is %s", setup.BinaryPath, rootOwned)
	s.check(m.version(setup.PreviousPath) == olderVersion, "%s is %s", setup.PreviousPath, olderVersion)
	marker, _ := m.quiet("cat", setup.MarkerPath)
	s.check(marker == setup.MarkerInstallSh+"\n", "the old install got the marker %s", setup.MarkerInstallSh)
	files, _ := m.quiet("ls", "-A", setup.LibDir)
	want := []string{filepath.Base(setup.PreviousPath), filepath.Base(setup.MarkerPath)}
	s.check(strings.Join(strings.Fields(files), " ") == strings.Join(want, " "),
		"%s holds %v only: %q", setup.LibDir, want, strings.Fields(files))
	s.check(m.kept() == before, "the configuration, policy, callers, key and approval did not change")
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), userAgent+" lists through the broker")
	var st proto.StatusResult
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &st) {
		s.check(st.Version == newerVersion, "the broker runs %s: %s", newerVersion, st.Version)
	}

	s.note("up to date: update --check says so and changes nothing")
	var got setup.SelfUpdated
	if s.decode(m.aeat(userAgent, "update", "--check", jsonFlag), &got) {
		s.check(got == setup.SelfUpdated{From: newerVersion, To: newerVersion, Channel: update.Stable},
			"update --check --json: %+v", got)
	}

	s.note("sudo aeat update --rollback brings %s back", olderVersion)
	if s.decode(m.aeat(userRoot, "update", "--rollback", "--yes", jsonFlag), &got) {
		s.check(got.From == newerVersion && got.To == olderVersion && got.Changed, "update --rollback --json: %+v", got)
	}
	s.check(m.version(setup.BinaryPath) == olderVersion, "%s is %s", setup.BinaryPath, olderVersion)
	s.check(m.version(setup.PreviousPath) == newerVersion, "%s is %s", setup.PreviousPath, newerVersion)
	s.check(m.kept() == before, "the configuration, policy, callers, key and approval did not change")
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), userAgent+" lists through the broker after the rollback")
}

// updateRollback: a release that installs but fails its setup --update is
// rolled back, and the older broker runs again.
func updateRollback(s *sc) {
	m := s.olderInstalled()
	m.markInstallSh()
	m.publish(newerVersion, s.release(s.hostFile("aeat-broken", brokenRelease), "", nil))
	before := m.kept()
	res := m.aeat(userRoot, "update", "--yes", jsonFlag)
	s.updateRefused(res, setup.CodeRolledBack, "an update whose setup --update fails")
	s.check(strings.Contains(res.stdout+res.stderr, "aeat "+olderVersion+" is back"), "update says that %s is back", olderVersion)
	s.check(m.version(setup.BinaryPath) == olderVersion, "%s is %s again", setup.BinaryPath, olderVersion)
	s.check(m.kept() == before, "the configuration, policy, callers, key and approval did not change")
	active, _ := m.quiet("systemctl", "is-active", setup.SocketUnit)
	s.check(strings.TrimSpace(active) == "active", "the socket of the broker is active")
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), userAgent+" lists through the broker of "+olderVersion)
}

// updateBadHash: releases that fail their hash or version check change
// nothing and leave nothing on disk.
func updateBadHash(s *sc) {
	m := s.cliOnly()
	cases := []struct {
		what   string
		change func(dir string)
	}{
		{update.SumsFile + " does not list the binary", func(dir string) {
			p := filepath.Join(dir, update.SumsFile)
			s.writeHost(p, []byte(strings.Repeat("0", 64)+"  other\n"), 0o644)
		}},
		{"a binary that is not the one of " + update.SumsFile, func(dir string) {
			older, err := os.ReadFile(s.bins.older)
			s.must(err, "read "+s.bins.older)
			s.writeHost(filepath.Join(dir, releaseAsset), older, 0o755)
		}},
	}
	for _, c := range cases {
		s.note("%s", c.what)
		m.publish(newerVersion, s.release(s.bins.newer, newerNotes, c.change))
		res := m.aeat(userRoot, "update", "--yes", jsonFlag)
		s.updateRefused(res, setup.CodeUnverified, c.what)
		s.check(m.version(setup.BinaryPath) == olderVersion, "%s is still %s", setup.BinaryPath, olderVersion)
		s.check(!m.exists(setup.LibDir), "nothing written: no %s", setup.LibDir)
	}
}

// updateFromDir: a release folder copied to the machine installs with no
// release server; a tampered folder is refused.
func updateFromDir(s *sc) {
	m := s.cliOnly()
	s.note("the release server stops: %s names a server that no longer answers", update.HookFile)
	_, err := m.quiet("systemctl", "stop", releaseUnit)
	s.must(err, "stop the release server")

	tampered := fromFolder + "-tampered"
	for dst, dir := range map[string]string{fromFolder: s.release(s.bins.newer, "", nil), tampered: s.release(s.bins.newer, "", nil)} {
		_, err := s.docker("cp", dir, m.name+":"+dst)
		s.must(err, "copy a release folder to "+dst)
	}
	m.sh("printf x >> " + tampered + "/" + releaseAsset)

	res := m.aeat(userRoot, "update", "--from", tampered, "--yes", jsonFlag)
	s.updateRefused(res, setup.CodeUnverified, "update --from a tampered folder")
	s.check(m.version(setup.BinaryPath) == olderVersion, "%s is still %s", setup.BinaryPath, olderVersion)

	var got setup.SelfUpdated
	if s.decode(m.aeat(userRoot, "update", "--from", fromFolder, "--yes", jsonFlag), &got) {
		s.check(got.From == olderVersion && got.To == newerVersion && got.Changed, "update --from --json: %+v", got)
	}
	s.check(m.version(setup.BinaryPath) == newerVersion, "%s is %s", setup.BinaryPath, newerVersion)

	res = m.aeat(userRoot, "update", "--from", fromFolder, "--yes", jsonFlag)
	s.updateRefused(res, setup.CodeInvalidRelease, "update --from the installed version again")
}

// updateNotice: status tells of a new version once a day from a cache of
// the user; a security release is told after every command on standard
// error; both switches turn the check off.
func updateNotice(s *sc) {
	m := s.olderInstalled()
	m.publish(newerVersion, s.release(s.bins.newer, newerNotes, nil))
	cache, _ := update.CachePath(func(k string) string {
		if k == "HOME" {
			return "/home/" + userAgent
		}
		return ""
	})
	notice := strings.TrimSuffix(catalogEN.UpdateAvailable, "%s") + newerVersion
	security := strings.TrimSuffix(catalogEN.UpdateSecurity, "%s") + newerVersion

	s.note("status asks the release server and tells of %s", newerVersion)
	res := m.checking(userAgent, "status")
	s.ok(res, "status with the check on")
	s.check(strings.Contains(res.stdout, notice) && strings.Contains(res.stdout, "sudo aeat update"),
		"status: %q and the command", notice)
	mode, _ := m.quiet("stat", "-c", "%a %U", cache)
	s.check(strings.TrimSpace(mode) == "600 "+userAgent, "the cache %s is 600 and of %s: %q", cache, userAgent, strings.TrimSpace(mode))
	var st struct {
		Update *update.Notice `json:"update"`
	}
	if s.decode(m.checking(userAgent, "status", jsonFlag), &st) {
		s.check(st.Update != nil && *st.Update == update.Notice{Available: newerVersion}, "status --json: update %+v", st.Update)
	}
	res = m.checking(userAgent, "notifications", "list", jsonFlag)
	s.ok(res, "a list with the check on")
	s.check(!strings.Contains(res.stderr, newerVersion), "a release without Security: yes is told by status and doctor only")

	s.note("a security release: after every command, on standard error only")
	m.publish(newerVersion, s.release(s.bins.newer, securityNotes, nil))
	m.sh("rm " + cache)
	res = m.checking(userAgent, "status")
	s.check(strings.Count(res.stdout+res.stderr, security) == 1, "status tells of the security release once")
	res = m.checking(userAgent, "notifications", "list", jsonFlag)
	s.ok(res, "a list after the security release")
	s.check(strings.Contains(res.stderr, security), "standard error: %q", security)
	s.check(!strings.Contains(res.stdout, newerVersion), "standard output, the JSON, does not tell of it")

	s.note("%s=1 turns the check off for one user: no notice, no request", update.EnvNoCheck)
	m.sh("rm " + cache)
	res = m.aeat(userAgent, "status")
	s.check(!strings.Contains(res.stdout+res.stderr, newerVersion), "status without a notice")
	s.check(!m.exists(cache), "no cache: the release server was not asked")

	s.note("sudo aeat config set %s off turns it off for the machine", setup.KeyUpdateCheck)
	s.ok(m.aeat(userRoot, "config", "set", setup.KeyUpdateCheck, setup.UpdateCheckOff), "config set "+setup.KeyUpdateCheck+" off")
	if s.decode(m.checking(userAgent, "status", jsonFlag), &st) {
		s.check(st.Update == nil, "status --json: update is null")
	}
	s.check(!m.exists(cache), "no cache: the release server was not asked")
}
