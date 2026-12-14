package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

const (
	rootOwned  = "root:root 755"
	agentOwned = userAgent + ":" + userAgent
)

// owner gives the owner, the group and the mode of path.
func (b *box) owner(path string) string {
	if b.mac {
		return strings.TrimSpace(b.sh("stat -f '%Su:%Sg %Lp' " + path).stdout)
	}
	return strings.TrimSpace(b.sh("stat -c '%U:%G %a' " + path).stdout)
}

// binaryOwner starts from what an install without sudo left: the folder
// /usr/local/bin and the aeat in it belong to agent. The broker runs that
// file with the certificate, so agent must not be able to change it.
func binaryOwner(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	binDir := filepath.Dir(setup.BinaryPath)
	flags := setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)

	s.note("%s and the aeat in it belong to agent", binDir)
	m.sh("chown " + agentOwned + " " + binDir + " && install -o " + userAgent + " -g " + userAgent + " -m 0775 " + installer + " " + setup.BinaryPath)
	s.check(m.owner(setup.BinaryPath) == agentOwned+" 775", "%s is of agent, mode 775", setup.BinaryPath)

	s.note("setup refuses: agent can change the folder of the binary")
	res := m.setupFrom(setup.BinaryPath, nil, flags...)
	s.failed(res, "setup with a folder of agent")
	s.check(strings.Contains(res.stdout, fmt.Sprintf(i18n.EN.S().BinaryDirOwner, binDir)), "setup names the folder and says why")
	s.check(m.exists(certPath), "the .p12 is kept")
	for _, p := range []string{filepath.Join(setup.UnitDir, brokerUnit), filepath.Join(setup.CredentialDir, setup.CertCredential), setup.ConfigPath} {
		s.check(!m.exists(p), "%s does not exist", p)
	}

	s.note("root takes the folder back; the aeat in it is still of agent, and setup runs from it")
	m.sh("chown root:root " + binDir + " && chmod 0755 " + binDir)
	if !s.ok(m.setupFrom(setup.BinaryPath, []string{password}, flags...), "setup from the binary of agent") {
		m.journal()
		s.fatal("setup failed")
	}
	s.check(m.owner(setup.BinaryPath) == rootOwned, "%s is %s after setup", setup.BinaryPath, rootOwned)
	sums := strings.Fields(m.sh("sha256sum " + installer + " " + setup.BinaryPath).stdout)
	s.check(len(sums) == 4 && sums[0] == sums[2], "%s has the content of the binary that ran setup", setup.BinaryPath)
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists through the broker")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckBinary) == setup.StateOK, "doctor: only root can change the binary")

	s.note("the binary goes back to agent: doctor says so")
	m.sh("chown " + agentOwned + " " + setup.BinaryPath)
	r = s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckBinary) == setup.StateFailed, "doctor: the binary check fails")
	m.aeat(userRoot, "doctor")
}
