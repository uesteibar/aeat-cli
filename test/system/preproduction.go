package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const (
	envFlag     = "--env"
	traceExport = "/root/aeat-trace"
	modeDir     = "700"
	modeFile    = "600"
	grepNoMatch = 1
	traceExt    = ".txt"
	// pdfBase64Head is how "%PDF-" starts in base64.
	pdfBase64Head = "JVBERi0"
	// pdfBase64Sample is the number of base64 characters of the
	// downloaded PDF that the export must not hold.
	pdfBase64Sample = 64
)

// preproduction sets the broker up for the AEAT test environment and keeps
// a SOAP trace of a list and a download. The aeat of this machine sends
// pre-production to the fake.
func preproduction(s *sc) {
	m := s.machine("", machineOptions{fake: true, testHook: true})
	f := m.startFake()
	m.standInForPreproduction(f)
	m.cert(fakeaeat.ClientRSA)
	res := m.setup([]string{password}, "--cert", certPath, "--here", "--yes-delete-cert",
		envFlag, string(aeat.Preproduction), "--caller", userAgent, "--comparecer", comparecerOn)
	if !s.ok(res, "setup --env preproduction") {
		m.journal()
		s.fatal("setup failed")
	}
	s.check(strings.Contains(res.stdout, i18n.EN.Preproduction()), "setup shows %q", i18n.EN.Preproduction())
	conf := m.sh("cat " + setup.ConfigPath)
	s.check(strings.Contains(conf.stdout, `environment = "preproduction"`) && !strings.Contains(conf.stdout, "[dev]"),
		"the config names pre-production and has no [dev]")
	m.calls(f)

	s.ok(m.aeat(userRoot, "config", "set", setup.KeyTrace, config.TraceOn), "root switches the trace on")
	r := s.doctorReport(m, userAgent)
	s.check(checkState(r, setup.CheckEnvironment) == setup.StateWarning && checkState(r, setup.CheckTrace) == setup.StateWarning,
		"doctor warns about the environment and the trace")
	d := m.calls(f)

	list := m.aeat(userAgent, "notifications", "list", jsonFlag)
	s.ok(list, "list")
	var lr proto.ListResult
	if s.decode(list, &lr) {
		s.check(lr.Environment == string(aeat.Preproduction), "list.environment is %s", aeat.Preproduction)
	}
	out := "/home/" + userAgent + "/out"
	m.as(userAgent, "mkdir", "-p", out)
	s.ok(m.aeat(userAgent, "notifications", "download", itemCommunication, "--out", out), "download a communication")
	n := m.calls(f)
	s.check(n[soap.ServiceAcceso] == 1, "one Acceso call reached the fake")
	calls := 0
	for _, c := range []map[soap.Service]int{d, n} {
		for _, k := range c {
			calls += k
		}
	}

	dir := m.modes(setup.TraceDir)
	s.check(dir[setup.TraceDir] == modeDir, "%s has mode %s", setup.TraceDir, modeDir)
	files := filesOf(dir, setup.TraceDir)
	s.check(len(files) == calls, "%d trace files, one for each call", len(files))
	s.check(allModes(dir, files, modeFile), "each trace file has mode %s", modeFile)
	s.check(m.as(userAgent, "ls", setup.TraceDir).code != proto.ExitOK, "the agent cannot read the trace")
	acceso := ""
	for _, name := range files {
		if strings.Contains(filepath.Base(name), "-"+string(soap.ServiceAcceso)+"-") {
			acceso = name
		}
	}
	s.check(acceso != "", "a trace file names the Acceso call")

	res = m.aeat(userRoot, "trace", "export", "--out", traceExport, jsonFlag)
	s.ok(res, "trace export")
	var ex setup.TraceExported
	if s.decode(res, &ex) {
		s.check(ex.Folder == traceExport && ex.Files == calls, "%d files exported to %s", ex.Files, ex.Folder)
	}
	exported := m.modes(traceExport)
	s.check(exported[traceExport] == modeDir, "%s has mode %s", traceExport, modeDir)
	names := filesOf(exported, traceExport)
	s.check(len(names) == calls+1, "the export holds the %d files and %s", calls, setup.TraceReadme)
	s.check(allModes(exported, names, modeFile), "each exported file has mode %s", modeFile)
	// A PDF in a response is base64: its head is pdfBase64Head there.
	s.check(m.sh("grep -rlE '%PDF|"+pdfBase64Head+"|PRIVATE KEY|BEGIN [A-Z ]*-----' "+traceExport).code == grepNoMatch,
		"the export holds no PDF, as it is or in base64, no key and no certificate in PEM")
	pdf := filepath.Join(out, itemCommunication+".pdf")
	encoded := strings.TrimSpace(m.sh(fmt.Sprintf("base64 -w0 %s | head -c %d", pdf, pdfBase64Sample)).stdout)
	if s.check(len(encoded) == pdfBase64Sample, "base64 of the downloaded PDF") {
		s.check(m.sh("grep -rlF "+encoded+" "+traceExport).code == grepNoMatch,
			"the export holds no base64 of the downloaded PDF")
	}
	// Out of the transcript: grep exits 1 when nothing matches.
	found, err := m.quiet("grep", "-rlF", password, traceExport)
	s.check(err != nil && strings.TrimSpace(found) == "", "the export holds no password")
	sum := m.as(userAgent, "sha256sum", pdf)
	if hash, _, ok := strings.Cut(sum.stdout, " "); s.check(ok && hash != "", "hash of the downloaded PDF") {
		s.check(m.sh("grep -rlF "+hash+" "+traceExport).code == proto.ExitOK,
			"the export names the downloaded PDF by its SHA-256 instead of its content")
	}

	s.ok(m.aeat(userRoot, "config", "set", setup.KeyTrace, config.TraceOff), "root switches the trace off")
	s.ok(m.aeat(userAgent, "notifications", "list"), "list")
	m.calls(f)
	after := filesOf(m.modes(setup.TraceDir), setup.TraceDir)
	s.check(len(after) == len(files), "no trace file after the trace is off")

	s.ok(m.aeat(userRoot, "uninstall", "--yes"), "root uninstalls")
	for _, p := range []string{setup.StateDir, setup.PrivateStateDir} {
		s.check(!m.exists(p), "%s is gone, and the trace with it", p)
	}
	s.check(m.exists(filepath.Join(traceExport, setup.TraceReadme)), "the export stays: it is root's, not the broker's")
}

// modes are the permission bits of dir and of the files in it, by path,
// as root.
func (b *box) modes(dir string) map[string]string {
	res := b.sh("stat -c '%a %n' " + dir + " " + dir + "/*")
	modes := map[string]string{}
	for line := range strings.Lines(res.stdout) {
		mode, path, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok {
			modes[path] = mode
		}
	}
	return modes
}

// filesOf are the .txt files in modes: in the trace folder, one for each
// call; in an export, those and the README.
func filesOf(modes map[string]string, dir string) []string {
	var files []string
	for path := range modes {
		if filepath.Dir(path) == dir && filepath.Ext(path) == traceExt {
			files = append(files, path)
		}
	}
	return files
}

func allModes(modes map[string]string, paths []string, want string) bool {
	for _, p := range paths {
		if modes[p] != want {
			return false
		}
	}
	return len(paths) > 0
}
