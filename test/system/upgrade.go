package main

import (
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// sandboxProperty is a directive of the service unit that no other
// directive turns on: systemd shows it off once the line is gone.
const (
	savedUnits      = "/root/units-of-this-version"
	sandboxProperty = "MemoryDenyWriteExecute"
	updateFlag      = "--update"
	dropInFolder    = ".d" // after the name of a unit
	dropInName      = "override.conf"
)

// same reports whether two files have the same content.
func (b *box) same(one, other string) bool {
	out, err := b.quiet("sha256sum", one, other)
	sums := strings.Fields(out)
	return err == nil && len(sums) == 4 && sums[0] == sums[2]
}

// sandbox reads a property of the broker service as systemd applies it.
func (b *box) sandbox(property string) string {
	return strings.TrimSpace(b.sh("systemctl show --property " + property + " --value " + brokerUnit).stdout)
}

// upgrade starts from an installation of an older version: a service unit
// with less sandbox, and a binary of agent. The new binary alone changes
// neither. One command, sudo aeat setup --update, brings both to this
// version and restarts the broker.
func upgrade(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	if !s.ok(m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...), "setup") {
		m.journal()
		s.fatal("setup failed")
	}
	m.markInstallSh() // as install.sh leaves it
	units := []string{setup.SocketUnit, setup.AdminSocketUnit, setup.ServiceUnit}
	service := filepath.Join(setup.UnitDir, setup.ServiceUnit)

	s.note("the installation becomes one of an older version: less sandbox in the service unit, a binary of agent")
	m.sh("mkdir " + savedUnits + " && cd " + setup.UnitDir + " && cp " + strings.Join(units, " ") + " " + savedUnits)
	m.sh("sed -i '/^" + sandboxProperty + "=/d' " + service + " && systemctl daemon-reload && systemctl restart " + brokerUnit)
	m.sh("chown " + agentOwned + " " + setup.BinaryPath)
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists through the broker with the older unit")
	s.check(m.sandbox(sandboxProperty) == "no", "the broker runs without %s", sandboxProperty)
	old := m.brokerPID()

	s.note("doctor warns about the units and fails the binary; setup without a terminal names the command")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckUnits) == setup.StateWarning, "doctor: the units are not those of this version")
	s.check(checkState(r, setup.CheckBinary) == setup.StateFailed, "doctor: the binary check fails")
	res := m.aeat(userRoot, "setup")
	s.refused(res, proto.CodeInvalidArgument, "setup again without a terminal")
	s.check(strings.Contains(res.stdout+res.stderr, i18n.EN.S().UnitsOutdated), "setup says that the units are of an older version")

	s.note("one command brings the binary and the units to this version")
	if !s.ok(m.aeat(userRoot, "setup", updateFlag), "sudo aeat setup --update") {
		m.journal()
		s.fatal("the update failed")
	}
	for _, u := range units {
		s.check(m.same(filepath.Join(savedUnits, u), filepath.Join(setup.UnitDir, u)), "%s is the unit that this version writes", u)
	}
	s.check(m.owner(setup.BinaryPath) == rootOwned, "%s is %s", setup.BinaryPath, rootOwned)
	s.check(m.sandbox(sandboxProperty) == "yes", "the broker runs with %s", sandboxProperty)
	now := m.brokerPID()
	s.check(now != "" && now != old, "the broker restarted (PID %s, before %s)", now, old)
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists through the broker")
	r = s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckUnits) == setup.StateOK, "doctor: the units are those of this version")
	s.check(checkState(r, setup.CheckBinary) == setup.StateOK, "doctor: only root can change the binary")
	s.check(checkState(r, setup.CheckDropIns) == setup.StateOK, "doctor: no drop-in file")

	s.note("an update of a machine that is up to date changes no file")
	s.ok(m.aeat(userRoot, "setup", updateFlag), "sudo aeat setup --update again")
	for _, u := range units {
		s.check(m.same(filepath.Join(savedUnits, u), filepath.Join(setup.UnitDir, u)), "%s is still the unit that this version writes", u)
	}
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists through the broker after the second update")

	s.note("a drop-in takes sandbox away and changes no unit file; doctor names it")
	dropIn := filepath.Join(setup.UnitDir, setup.ServiceUnit+dropInFolder, dropInName)
	m.sh("mkdir " + filepath.Dir(dropIn) + " && printf '[Service]\\n" + sandboxProperty + "=no\\n' > " + dropIn +
		" && systemctl daemon-reload && systemctl restart " + brokerUnit)
	s.check(m.sandbox(sandboxProperty) == "no", "the broker runs without %s", sandboxProperty)
	s.check(m.same(filepath.Join(savedUnits, setup.ServiceUnit), service), "%s is still the unit that this version writes", setup.ServiceUnit)
	r = s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckUnits) == setup.StateOK, "doctor: the units are those of this version")
	s.check(checkState(r, setup.CheckDropIns) == setup.StateWarning, "doctor warns about the drop-in")
	s.check(strings.Contains(checkText(r, setup.CheckDropIns), dropIn), "doctor names %s", dropIn)
}
