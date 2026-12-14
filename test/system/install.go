package main

import (
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/fakerelease"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// The one-line install, as a user with sudo and a password runs it.
const (
	installScript   = "install.sh"
	fakeCurl        = "test/install/testdata/curl"
	fakeGH          = "test/install/testdata/gh"
	fakeBinDir      = optDir + "/fakebin"
	fakeBinNoGH     = optDir + "/fakebin-nogh"
	releasesDir     = optDir + "/releases"
	releaseTag      = "v0.0.0-sys.1"
	installedBinary = "/usr/local/bin/aeat"
	curlLog         = "/tmp/curl.log"
	ghLog           = "/tmp/gh.log"
	sudoersAgent    = "/etc/sudoers.d/" + userAgent
	agentPassword   = "aeat-sys-sudo-pw" // the account password of agent in the container only
	sudoPrompt      = "password for " + userAgent
	sudoWhy         = "hace falta sudo"

	// The origin check of install.sh. The fake gh reads the attestations
	// of the repository from a file; a line has the hash of a binary and
	// what install.sh asks about its build.
	attestations    = releasesDir + "/attestations"
	releaseBuild    = "uesteibar/aeat-cli uesteibar/aeat-cli/.github/workflows/release.yml refs/tags/" + releaseTag
	originUnproven  = "No se pudo comprobar la procedencia"
	originProven    = "Procedencia comprobada"
	originSkipped   = "⚠ Procedencia sin comprobar"
	homeBinDir      = "/home/" + userAgent + "/bin"
	installDirVar   = "AEAT_INSTALL_DIR"
	releaseBinaries = "aeat_linux_*"
	hashProven      = "SHA-256 comprobado con " + update.SumsFile
	nextUpdate      = "sudo aeat update"
	binDirNotRoot   = "/usr/local/bin no es de root"
)

// oneLine is the one-line install as agent with the fake curl (and fake gh
// when binDir holds it): install.sh through a pipe into sh.
func oneLine(binDir string, vars ...string) string {
	return "setpriv --reuid=" + userAgent + " --regid=" + userAgent + " --init-groups" +
		" env HOME=/home/" + userAgent + " PATH=" + binDir + ":/usr/local/bin:/usr/bin" +
		" FAKE_CURL_RELEASES=" + releasesDir + " FAKE_CURL_LOG=" + curlLog +
		" FAKE_GH_RELEASES=" + releasesDir + " FAKE_GH_LOG=" + ghLog + " " + strings.Join(vars, " ") +
		" sh -c 'cat " + optDir + "/" + installScript + " | sh'"
}

// installOneLine serves the aeat of this checkout as the newest release
// through the fake curl, then pipes install.sh into sh as agent in a pseudo
// terminal. sudo must read the password from the terminal, not from the
// pipe that holds the script.
func installOneLine(s *sc) {
	m := s.machine("", machineOptions{})
	s.note("agent may use sudo with its password")
	m.sh("echo '" + userAgent + ":" + agentPassword + "' | chpasswd && echo '" + userAgent + " ALL=(ALL) ALL' > " + sudoersAgent +
		" && chmod 0440 " + sudoersAgent + " && sudo -l -U " + userAgent)

	s.note("a release %s with the aeat of this checkout and SHA256SUMS, served by the fake curl", releaseTag)
	release := releasesDir + "/" + releaseTag
	m.sh("mkdir -p " + fakeBinDir + " " + fakeBinNoGH + " " + release)
	for src, dst := range map[string]string{
		installScript:                         optDir + "/" + installScript,
		fakeCurl:                              fakeBinDir + "/curl",
		fakeGH:                                fakeBinDir + "/gh",
		s.hostRelease(s.bins.aeat, "") + "/.": release,
	} {
		_, err := s.docker("cp", src, m.name+":"+dst)
		s.must(err, "copy "+filepath.Base(src))
	}
	m.sh("cp " + fakeBinDir + "/curl " + fakeBinNoGH + "/curl" +
		" && cd " + release + " && rm -f " + fakerelease.NotesFile + " && cat " + update.SumsFile +
		" && echo " + releaseTag + " > " + releasesDir + "/latest && chmod -R a+rX " + optDir)

	s.note("with gh installed and no attestation: the install refuses and asks for no password")
	refusal := m.sh(oneLine(fakeBinDir))
	s.check(refusal.code != 0 && strings.Contains(refusal.stderr, originUnproven),
		"with gh and without an attestation the install stops and says that the origin is not proven")
	s.check(!m.exists(installedBinary), "%s is not there after the refused install", installedBinary)

	s.note("without gh, into a folder of agent: one warning, goes on with HTTPS and SHA-256")
	noGH := m.sh(oneLine(fakeBinNoGH, installDirVar+"="+homeBinDir))
	s.check(noGH.code == 0 && strings.Count(noGH.stderr, originSkipped) == 1 &&
		!strings.Contains(noGH.stdout, originProven), "without gh the install exits 0 with one warning line")
	s.check(m.same(installer, homeBinDir+"/aeat"), "%s/aeat is the binary of the release", homeBinDir)
	s.check(!m.exists(installedBinary), "%s is still not there", installedBinary)

	s.note("the release workflow attests the binaries of %s", releaseTag)
	m.sh("cd " + release + " && for f in " + releaseBinaries + "; do echo \"$(sha256sum $f | cut -d' ' -f1) " + releaseBuild +
		"\"; done > " + attestations + " && chmod a+r " + attestations + " && cat " + attestations)

	s.note("agent owns the folder of the binary: the install stops before sudo")
	m.sh("chown " + userAgent + " " + filepath.Dir(installedBinary) + " && stat -c '%U:%G %a' " + filepath.Dir(installedBinary))
	notRoot := m.sh(oneLine(fakeBinDir))
	s.check(notRoot.code != 0 && strings.Contains(notRoot.stderr, binDirNotRoot) && !strings.Contains(notRoot.stdout+notRoot.stderr, sudoWhy),
		"the install stops, says that %s is not of root, and asks for no password", filepath.Dir(installedBinary))
	s.check(!m.exists(installedBinary), "%s is not there after the refused install", installedBinary)
	m.sh("chown root " + filepath.Dir(installedBinary))

	s.note("agent runs the one-line install with gh present")
	line := oneLine(fakeBinDir)
	c, code := m.record(line, []keystroke{{wait: sudoPrompt, keys: agentPassword + keyEnter}})
	screen := stripANSI(c.raw())
	s.printf("root@%s$ %s\n%s[exit %d]\n", m.label, line, screen, code)
	s.check(code == 0, "the install exits 0")
	s.check(strings.Contains(screen, originProven) && !strings.Contains(screen, originSkipped),
		"the install checks the attestation of the binary")
	s.check(strings.Contains(screen, hashProven), "the install checks SHA-256 with %s", update.SumsFile)
	s.check(strings.Contains(screen, nextUpdate), "the install names %q for the next versions", nextUpdate)
	why, prompt := strings.Index(screen, sudoWhy), strings.Index(screen, sudoPrompt)
	s.check(why >= 0 && prompt > why, "the script says why it needs sudo before sudo asks for the password")
	s.check(!strings.Contains(screen, agentPassword), "the password does not show on the terminal")

	s.note("the installed binary")
	res := m.sh("stat -c '%U:%G %a' " + installedBinary + " && sha256sum " + installer + " " + installedBinary)
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	s.check(res.code == 0 && len(lines) == 3 && lines[0] == "root:root 755" &&
		strings.Fields(lines[1])[0] == strings.Fields(lines[2])[0],
		"%s is the binary of the release, root:root 755", installedBinary)
	marker := m.sh("stat -c '%U:%G %a' " + setup.MarkerPath + " && cat " + setup.MarkerPath)
	s.check(marker.code == 0 && marker.stdout == "root:root 644\n"+setup.MarkerInstallSh+"\n",
		"%s says %s, root:root 644: aeat update may change this binary", setup.MarkerPath, setup.MarkerInstallSh)
	want, err := m.quiet(installer, "--version")
	s.must(err, "the version of the release binary")
	got := m.as(userAgent, "aeat", "--version")
	s.check(got.code == 0 && got.stdout == want, "aeat --version from /usr/local/bin, as agent")
	calls := m.sh("cat " + ghLog)
	s.check(strings.Count(calls.stdout, "attestation verify") == 3, "gh checked the attestation in the three installs where gh was installed")
}
