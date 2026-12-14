// Package install tests install.sh at the root of the repository. Each test
// runs the script the way the one-line install does, piped into sh, with a
// PATH that holds only the host tools it needs and the fakes of testdata/:
// curl serves releases from a temporary folder, gh checks attestations,
// uname and systemctl answer what the test sets. The script installs into
// AEAT_INSTALL_DIR, so nothing needs sudo.
package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	script     = "../../install.sh"
	fakes      = "testdata"
	sumsFile   = update.SumsFile
	latestFile = "latest"
	binaryName = "aeat"

	tagOld    = "v0.1.0"
	tagLatest = "v0.2.0-rc.1" // a pre-release is the newest release

	assetAMD64       = "aeat_linux_amd64"
	assetARM64       = "aeat_linux_arm64"
	assetDarwinAMD64 = "aeat_darwin_amd64"
	assetDarwinARM64 = "aeat_darwin_arm64"

	onDarwin     = "FAKE_UNAME_S=Darwin"
	setUp        = "FAKE_BROKER_INSTALLED=1"
	notSupported = "aeat funciona en Linux con systemd y en macOS, no en este sistema."
	nextSetup    = "sudo aeat setup --cert /dev/shm/tu-certificado.p12"
	nextTest     = "sudo aeat setup --cert /dev/shm/tu-certificado.p12 --env preproduction"
	nextSetupMac = "sudo aeat setup --cert tu-certificado.p12"
	nextConnect  = "aeat connect HOST"
	setupUpd     = "sudo aeat setup --update"
	installedAt  = "Instalado en"

	// The installed aeat of a Mac that is set up: it writes its
	// arguments and the files of the folder of --from to callsFile.
	callsFile   = "aeat-calls"
	updateFrom  = "update --from "
	updateTag   = " --version " + tagLatest
	updateYes   = " --yes"
	stageMode   = "drwx------"
	updateFails = "FAKE_AEAT_FAILS=1"

	// What install.sh asks of an attestation, and what the release
	// workflow of the repository gives.
	attestationsFile = "attestations"
	repository       = "uesteibar/aeat-cli"
	releaseWorkflow  = repository + "/.github/workflows/release.yml"
	otherWorkflow    = repository + "/.github/workflows/other.yml"
	tagRef           = "refs/tags/"

	provenance     = "procedencia"
	provenanceOK   = "Procedencia comprobada"
	provenanceNoGH = "Procedencia sin comprobar"
	warningMark    = "⚠"
	verifyCall     = "attestation verify"
	hashChecked    = "SHA-256 comprobado con " + sumsFile
	changedOnCopy  = "cambió antes de instalar"

	// Why the script stops before it writes or runs anything as root.
	othersWrite   = "El grupo u otros usuarios pueden escribir en "
	isALink       = " es un enlace"
	ofAnotherUser = "no es de "
)

// hostTools are the commands install.sh and the fakes use, linked from the
// PATH of the test into the bin folder of each run. hashTools are the two
// ways to a SHA-256: Linux has sha256sum, macOS has shasum, and the run
// gets those the host has (one at least).
var (
	hostTools = []string{"sh", "mktemp", "rm", "awk", "install", "mv", "id", "cp", "cat", "ls", "chmod"}
	hashTools = []string{"sha256sum", "shasum"}
)

// env is one run of install.sh: its releases, PATH, target and temp folder.
type env struct {
	t        *testing.T
	releases string
	bin      string
	target   string
	tmp      string
	curlLog  string
	ghLog    string
	vars     []string
	args     []string // the arguments of the script: sh -s -- args
}

// newEnv makes two releases, tagOld and tagLatest, each with the four
// binaries and SHA256SUMS. Each binary is a script that prints its tag and
// architecture, and has an attestation of the release workflow for its tag.
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{
		t:        t,
		releases: filepath.Join(root, "releases"),
		bin:      filepath.Join(root, "bin"),
		target:   filepath.Join(root, "target"),
		tmp:      filepath.Join(root, "tmp"),
		curlLog:  filepath.Join(root, "curl.log"),
		ghLog:    filepath.Join(root, "gh.log"),
	}
	for _, d := range []string{e.bin, e.target, e.tmp} {
		mustMkdir(t, d)
	}
	for _, tag := range []string{tagOld, tagLatest} {
		dir := filepath.Join(e.releases, tag)
		mustMkdir(t, dir)
		var sums strings.Builder
		for _, a := range []string{assetAMD64, assetARM64, assetDarwinAMD64, assetDarwinARM64} {
			data := []byte("#!/bin/sh\necho \"aeat " + tag + " " + a + "\"\n")
			mustWrite(t, filepath.Join(dir, a), data, 0o644)
			sums.WriteString(digest(data) + "  " + a + "\n")
			e.attest(data, releaseWorkflow, tag)
		}
		mustWrite(t, filepath.Join(dir, sumsFile), []byte(sums.String()), 0o644)
	}
	mustWrite(t, filepath.Join(e.releases, latestFile), []byte(tagLatest+"\n"), 0o644)
	for _, tool := range hostTools {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("the test needs %s on the host: %v", tool, err)
		}
		mustLink(t, p, filepath.Join(e.bin, tool))
	}
	hashes := 0
	for _, tool := range hashTools {
		if p, err := exec.LookPath(tool); err == nil {
			mustLink(t, p, filepath.Join(e.bin, tool))
			hashes++
		}
	}
	if hashes == 0 {
		t.Fatalf("the test needs one of %v on the host", hashTools)
	}
	for _, fake := range []string{"curl", "gh", "uname", "systemctl", "launchctl"} {
		p, err := filepath.Abs(filepath.Join(fakes, fake))
		if err != nil {
			t.Fatal(err)
		}
		mustLink(t, p, filepath.Join(e.bin, fake))
	}
	return e
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// attest records that a workflow built these bytes from a tag.
func (e *env) attest(data []byte, workflow, tag string) {
	e.t.Helper()
	f, err := os.OpenFile(filepath.Join(e.releases, attestationsFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	line := strings.Join([]string{digest(data), repository, workflow, tagRef + tag}, " ") + "\n"
	if _, err := f.WriteString(line); err != nil {
		e.t.Fatal(err)
	}
}

// noAttestations removes the attestations file.
func (e *env) noAttestations() {
	e.t.Helper()
	if err := os.Remove(filepath.Join(e.releases, attestationsFile)); err != nil {
		e.t.Fatal(err)
	}
}

// replace puts other bytes in a release as the amd64 binary, with a
// SHA256SUMS that matches: what someone who can write the release can do.
func (e *env) replace(tag string, data []byte) {
	e.t.Helper()
	dir := filepath.Join(e.releases, tag)
	mustWrite(e.t, filepath.Join(dir, assetAMD64), data, 0o644)
	mustWrite(e.t, filepath.Join(dir, sumsFile), []byte(digest(data)+"  "+assetAMD64+"\n"), 0o644)
}

// without removes commands from the PATH of the run, those it has.
func (e *env) without(tools ...string) {
	for _, tool := range tools {
		if err := os.Remove(filepath.Join(e.bin, tool)); err != nil && !errors.Is(err, os.ErrNotExist) {
			e.t.Fatal(err)
		}
	}
}

// installedAeat puts a fake aeat in the target, as on a machine that has
// it: it writes its arguments and the files of the folder after --from
// to callsFile, then the mode of that folder, and fails when the run sets
// updateFails.
func (e *env) installedAeat() []byte {
	calls := filepath.Join(filepath.Dir(e.target), callsFile)
	data := []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >>'" + calls + "'\n[ \"$1 $2\" = 'update --from' ] && ls \"$3\" >>'" + calls + "' && ls -ld \"$3\" >>'" + calls + "'\n[ -z \"${FAKE_AEAT_FAILS:-}\" ]\n")
	mustWrite(e.t, filepath.Join(e.target, binaryName), data, 0o755)
	return data
}

// aeatCalls returns what the fake installed aeat wrote, one line each.
func (e *env) aeatCalls() []string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(e.target), callsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (e *env) set(v ...string) { e.vars = append(e.vars, v...) }

// run pipes install.sh into sh and returns its combined output and exit code.
func (e *env) run() (string, int) {
	e.t.Helper()
	body, err := os.ReadFile(script)
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(e.bin, "sh"), append([]string{"-s", "--"}, e.args...)...)
	cmd.Stdin = bytes.NewReader(body)
	cmd.Env = append([]string{
		"PATH=" + e.bin,
		// The locale of a terminal: the sh of macOS reads the script
		// otherwise than in the C locale.
		"LANG=en_US.UTF-8",
		"HOME=" + e.tmp,
		"TMPDIR=" + e.tmp,
		"AEAT_INSTALL_DIR=" + e.target,
		"FAKE_CURL_RELEASES=" + e.releases,
		"FAKE_CURL_LOG=" + e.curlLog,
		"FAKE_GH_RELEASES=" + e.releases,
		"FAKE_GH_LOG=" + e.ghLog,
	}, e.vars...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		e.t.Fatal(err)
	}
	return string(out), code
}

func (e *env) curlCalls() []string { return readLines(e.t, e.curlLog) }
func (e *env) ghCalls() []string   { return readLines(e.t, e.ghLog) }

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// installed returns the installed binary, or nil when there is none.
func (e *env) installed() []byte {
	data, err := os.ReadFile(filepath.Join(e.target, binaryName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return data
}

// asset returns the bytes of a release asset.
func (e *env) asset(tag, name string) []byte {
	data, err := os.ReadFile(filepath.Join(e.releases, tag, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return data
}

// checkClean fails when the run left files in the target or temp folder.
func (e *env) checkClean() {
	e.t.Helper()
	e.checkEmpty(e.target, e.tmp)
}

// checkTmpClean fails when the run left files in the temp folder.
func (e *env) checkTmpClean() {
	e.t.Helper()
	e.checkEmpty(e.tmp)
}

func (e *env) checkEmpty(dirs ...string) {
	e.t.Helper()
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			e.t.Fatal(err)
		}
		if len(entries) > 0 {
			e.t.Errorf("%s is not empty: %v", d, entries)
		}
	}
}

func TestAGoodInstallPutsTheNewestReleaseInPlace(t *testing.T) {
	e := newEnv(t)
	out, code := e.run()
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !bytes.Equal(e.installed(), e.asset(tagLatest, assetAMD64)) {
		t.Fatalf("the installed binary is not %s of %s", assetAMD64, tagLatest)
	}
	info, err := os.Stat(filepath.Join(e.target, binaryName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, want 0755", info.Mode().Perm())
	}
	for _, want := range []string{"aeat " + tagLatest + " " + assetAMD64, nextSetup, nextTest, nextConnect, hashChecked, provenanceOK} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, setupUpd) {
		t.Errorf("the output asks for an update of a machine that is not set up:\n%s", out)
	}
	if calls := e.curlCalls(); len(calls) != 3 {
		t.Errorf("curl calls %q, want 3 (api, binary, sums)", calls)
	}
	if calls := e.ghCalls(); len(calls) != 1 || !strings.HasPrefix(calls[0], verifyCall) {
		t.Errorf("gh calls %q, want one attestation verify", calls)
	}
	e.checkTmpClean()
}

func TestWithoutGhInstallsWithOneWarning(t *testing.T) {
	e := newEnv(t)
	e.without("gh")
	out, code := e.run()
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !bytes.Equal(e.installed(), e.asset(tagLatest, assetAMD64)) {
		t.Fatalf("the installed binary is not %s of %s", assetAMD64, tagLatest)
	}
	if strings.Count(out, warningMark) != 1 || !strings.Contains(out, provenanceNoGH) {
		t.Errorf("want one warning that provenance was not checked:\n%s", out)
	}
	if strings.Contains(out, provenanceOK) {
		t.Errorf("claims provenance was checked without gh:\n%s", out)
	}
	e.checkTmpClean()
}

func TestAEATVersionPicksThatRelease(t *testing.T) {
	e := newEnv(t)
	e.set("AEAT_VERSION=" + tagOld)
	out, code := e.run()
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !bytes.Equal(e.installed(), e.asset(tagOld, assetAMD64)) {
		t.Fatalf("the installed binary is not %s of %s:\n%s", assetAMD64, tagOld, out)
	}
	for _, c := range e.curlCalls() {
		if strings.Contains(c, "api.github.com") {
			t.Errorf("with AEAT_VERSION the script still asked the API for the newest release: %q", c)
		}
	}
}

func TestTheArchitecturePicksTheBinary(t *testing.T) {
	for machine, asset := range map[string]string{"x86_64": assetAMD64, "aarch64": assetARM64, "arm64": assetARM64} {
		t.Run(machine, func(t *testing.T) {
			e := newEnv(t)
			e.set("FAKE_UNAME_M=" + machine)
			out, code := e.run()
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if !bytes.Equal(e.installed(), e.asset(tagLatest, asset)) {
				t.Fatalf("the installed binary is not %s:\n%s", asset, out)
			}
		})
	}
}

// On macOS the script installs the darwin binary of the machine, and the
// next step names no /dev/shm, which macOS does not have.
func TestOnMacOSTheDarwinBinaryIsInstalled(t *testing.T) {
	for machine, asset := range map[string]string{"arm64": assetDarwinARM64, "x86_64": assetDarwinAMD64} {
		t.Run(machine, func(t *testing.T) {
			e := newEnv(t)
			e.set(onDarwin, "FAKE_UNAME_M="+machine)
			out, code := e.run()
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if !bytes.Equal(e.installed(), e.asset(tagLatest, asset)) {
				t.Fatalf("the installed binary is not %s:\n%s", asset, out)
			}
			if !strings.Contains(out, nextSetupMac) || strings.Contains(out, "/dev/shm") {
				t.Errorf("want the next step %q and no /dev/shm:\n%s", nextSetupMac, out)
			}
			if !strings.Contains(out, nextConnect) {
				t.Errorf("want the next step %q of a machine that uses a broker elsewhere:\n%s", nextConnect, out)
			}
		})
	}
}

// On a Mac that is set up, the keychain lets only the installed binary
// use the key. A new binary copied in place would lose it, so the script
// stages the checked files and hands them to the installed binary:
// sudo aeat update --from DIR --yes.
func TestASetUpMacUpdatesThroughTheInstalledBinary(t *testing.T) {
	e := newEnv(t)
	e.set(onDarwin, "FAKE_UNAME_M=arm64", setUp)
	before := e.installedAeat()
	out, code := e.run()
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !bytes.Equal(e.installed(), before) {
		t.Fatal("the script replaced the installed binary itself")
	}
	if strings.Contains(out, installedAt) {
		t.Errorf("the script says it installed the binary:\n%s", out)
	}
	calls := e.aeatCalls()
	if len(calls) == 0 || !strings.HasPrefix(calls[0], updateFrom) || !strings.HasSuffix(calls[0], updateTag+updateYes) {
		t.Fatalf("the installed aeat got %q, want %q DIR%s%s", calls, updateFrom, updateTag, updateYes)
	}
	for _, f := range []string{assetDarwinARM64, sumsFile} {
		if !slices.Contains(calls[1:], f) {
			t.Errorf("the folder of --from lacks %s: %q", f, calls[1:])
		}
	}
	if !strings.HasPrefix(calls[len(calls)-1], stageMode) {
		t.Errorf("the folder of --from is %q, want only its owner in it (%s)", calls[len(calls)-1], stageMode)
	}
	e.checkTmpClean()
}

// Root runs the binary in the target and writes there. When a user other
// than the owner can change the folder or the installed binary, the
// script stops before it writes or runs anything.
func TestTheScriptRefusesPathsThatOthersCanChange(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(e *env) []byte // the installed binary before the run, if any
		says    func(e *env) string
	}{
		{"the group can write in the folder", func(e *env) []byte {
			mustChmod(e.t, e.target, 0o775)
			return nil
		}, func(e *env) string { return othersWrite + e.target }},
		{"others can write the installed aeat", func(e *env) []byte {
			before := e.installedAeat()
			mustChmod(e.t, filepath.Join(e.target, binaryName), 0o757)
			return before
		}, func(e *env) string { return othersWrite + filepath.Join(e.target, binaryName) }},
		{"the installed aeat is a link", func(e *env) []byte {
			other := filepath.Join(e.tmp, "..", "other")
			mustWrite(e.t, other, []byte("#!/bin/sh\n"), 0o755)
			mustLink(e.t, other, filepath.Join(e.target, binaryName))
			return []byte("#!/bin/sh\n")
		}, func(e *env) string { return filepath.Join(e.target, binaryName) + isALink }},
		{"a set-up Mac whose installed aeat others can write", func(e *env) []byte {
			e.set(onDarwin, "FAKE_UNAME_M=arm64", setUp)
			before := e.installedAeat()
			mustChmod(e.t, filepath.Join(e.target, binaryName), 0o777)
			return before
		}, func(e *env) string { return othersWrite + filepath.Join(e.target, binaryName) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			before := c.prepare(e)
			out, code := e.run()
			if code == 0 {
				t.Fatalf("exit 0, want a failure:\n%s", out)
			}
			if want := c.says(e); !strings.Contains(out, want) {
				t.Errorf("the output lacks %q:\n%s", want, out)
			}
			if !bytes.Equal(e.installed(), before) {
				t.Errorf("the installed binary changed:\n%s", out)
			}
			if calls := e.aeatCalls(); len(calls) > 0 {
				t.Errorf("the script ran the installed aeat: %q", calls)
			}
			e.checkTmpClean()
		})
	}
}

// A folder of another user: here one of root, for a test that does not
// run as root.
func TestTheScriptRefusesAFolderOfAnotherUser(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns the folder")
	}
	e := newEnv(t)
	e.set("AEAT_INSTALL_DIR=/")
	out, code := e.run()
	if code == 0 || !strings.Contains(out, "/ "+ofAnotherUser) {
		t.Fatalf("exit %d, want a refusal with %q:\n%s", code, "/ "+ofAnotherUser, out)
	}
	e.checkTmpClean()
}

// When the installed binary refuses the update, the script fails and says
// so, and leaves the installed binary as it was.
func TestASetUpMacWhoseUpdateFailsInstallsNothing(t *testing.T) {
	e := newEnv(t)
	e.set(onDarwin, "FAKE_UNAME_M=arm64", setUp, updateFails)
	before := e.installedAeat()
	out, code := e.run()
	if code == 0 {
		t.Fatalf("exit 0, want a failure:\n%s", out)
	}
	if !bytes.Equal(e.installed(), before) {
		t.Fatal("the script replaced the installed binary itself")
	}
	if !strings.Contains(out, updateFrom) {
		t.Errorf("the output does not name the command that failed:\n%s", out)
	}
	e.checkTmpClean()
}

// A machine that is set up gets the one command that brings the binary
// and the units up to date, whether its broker runs or not.
func TestAnInstalledBrokerGetsTheUpdateCommand(t *testing.T) {
	cases := map[string][]string{
		"the broker runs":       {"FAKE_BROKER_INSTALLED=1", "FAKE_BROKER_ACTIVE=1"},
		"the broker is stopped": {"FAKE_BROKER_INSTALLED=1"},
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.set(vars...)
			out, code := e.run()
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if !strings.Contains(out, "\n  "+setupUpd+"\n") {
				t.Errorf("the output lacks the line %q:\n%s", setupUpd, out)
			}
			if strings.Contains(out, nextSetup) {
				t.Errorf("the output asks for a setup of a broker that is set up:\n%s", out)
			}
		})
	}
}

// TestTheScriptStopsAndInstallsNothing covers each reason to stop. In each
// case the script exits non-zero, says why, installs nothing and leaves no
// temporary folder.
func TestTheScriptStopsAndInstallsNothing(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(e *env)
		says    string
		noCurl  bool
	}{
		{"another system", func(e *env) { e.set("FAKE_UNAME_S=FreeBSD") }, notSupported, true},
		{"an unknown architecture", func(e *env) { e.set("FAKE_UNAME_M=riscv64") }, "riscv64", true},
		{"an unknown architecture on macOS", func(e *env) { e.set(onDarwin, "FAKE_UNAME_M=ppc") }, "ppc", true},
		{"no curl", func(e *env) { e.without("curl") }, "curl", true},
		{"no sha256sum and no shasum", func(e *env) { e.without(hashTools...) }, "sha256sum", true},
		{"a hash mismatch", func(e *env) {
			p := filepath.Join(e.releases, tagLatest, assetAMD64)
			mustWrite(e.t, p, []byte("#!/bin/sh\necho tampered\n"), 0o644)
		}, "SHA256SUMS", false},
		{"no line for the binary in SHA256SUMS", func(e *env) {
			mustWrite(e.t, filepath.Join(e.releases, tagLatest, sumsFile), []byte(strings.Repeat("0", 64)+"  "+assetARM64+"\n"), 0o644)
		}, "SHA256SUMS", false},
		{"a release that does not exist", func(e *env) { e.set("AEAT_VERSION=v9.9.9") }, "v9.9.9", false},
		{"a version with a character a tag cannot have", func(e *env) { e.set("AEAT_VERSION=v1;rm") }, "AEAT_VERSION", true},
		{"any argument", func(e *env) { e.args = []string{"--unknown"} }, "--unknown", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.prepare(e)
			out, code := e.run()
			if code == 0 {
				t.Fatalf("exit 0, want a failure:\n%s", out)
			}
			if !strings.Contains(out, c.says) {
				t.Errorf("the output lacks %q:\n%s", c.says, out)
			}
			e.checkClean()
			if calls := e.curlCalls(); c.noCurl && len(calls) > 0 {
				t.Errorf("curl was called: %q", calls)
			}
		})
	}
}

// When gh is installed, any attestation failure stops the install.
func TestABinaryThatTheReleaseWorkflowDidNotBuildIsNotInstalled(t *testing.T) {
	other := []byte("#!/bin/sh\necho \"not the build of the release\"\n")
	cases := []struct {
		name    string
		prepare func(e *env)
	}{
		{"a binary that someone put in the release", func(e *env) { e.replace(tagLatest, other) }},
		{"the binary of an older release", func(e *env) { e.replace(tagLatest, e.asset(tagOld, assetAMD64)) }},
		{"a binary that another workflow of the repository built", func(e *env) {
			e.replace(tagLatest, other)
			e.attest(other, otherWorkflow, tagLatest)
		}},
		{"a repository without attestations", func(e *env) { e.noAttestations() }},
		{"gh cannot read the attestations", func(e *env) { e.set("FAKE_GH_ATTESTATIONS_DOWN=1") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.prepare(e)
			out, code := e.run()
			if code == 0 {
				t.Fatalf("exit 0, want a failure:\n%s", out)
			}
			if !strings.Contains(out, provenance) {
				t.Errorf("the output does not say that the origin is not proven:\n%s", out)
			}
			if !strings.Contains(out, "gh auth login") {
				t.Errorf("the output lacks guidance to run gh auth login or update gh:\n%s", out)
			}
			e.checkClean()
		})
	}
}

// F15: if the temp binary is swapped right before install copies it, the
// post-copy SHA-256 check on .aeat.new catches it and installs nothing.
func TestSwappedBinaryBeforeInstallIsRefused(t *testing.T) {
	e := newEnv(t)
	realInstall, err := exec.LookPath("install")
	if err != nil {
		t.Fatal(err)
	}
	e.without("install")
	// Wrap install so when copying to .aeat.new it swaps the source bytes.
	wrapper := "#!/bin/sh\n" +
		"for a in \"$@\"; do last=$a; done\n" +
		"case $last in *.aeat.new) printf '#!/bin/sh\\necho swapped\\n' >\"$last\"; chmod 0755 \"$last\"; exit 0 ;; esac\n" +
		"exec '" + realInstall + "' \"$@\"\n"
	mustWrite(t, filepath.Join(e.bin, "install"), []byte(wrapper), 0o755)
	out, code := e.run()
	if code == 0 {
		t.Fatalf("exit 0, want failure on swapped binary:\n%s", out)
	}
	if !strings.Contains(out, changedOnCopy) {
		t.Errorf("output lacks %q:\n%s", changedOnCopy, out)
	}
	e.checkClean()
}

// N9: if mv fails after .aeat.new is written, the EXIT trap removes .aeat.new.
func TestFailedMoveRemovesStagedBinary(t *testing.T) {
	e := newEnv(t)
	e.without("mv")
	mustWrite(t, filepath.Join(e.bin, "mv"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	out, code := e.run()
	if code == 0 {
		t.Fatalf("exit 0, want failure when mv fails:\n%s", out)
	}
	e.checkClean()
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func mustChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
