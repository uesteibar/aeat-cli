package cli

import (
	"context"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/style"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	markSkipped = "– "
	bullet      = "• "
	linkMark    = "→ "
	wrapWidth   = 78
)

// doctorResult is the JSON result of aeat doctor.
type doctorResult struct {
	setup.Report
	Failed   int `json:"failed"`
	Warnings int `json:"warnings"`
	// Update is the update notice of this CLI, or null.
	Update *update.Notice `json:"update"`
}

// remote is the address of the broker device this user is connected to.
func (r *runner) remote() string {
	t, perr := client.Locator{Getenv: r.env.Getenv, SystemSocket: r.env.SystemSocket}.Locate()
	if perr != nil {
		return ""
	}
	return t.Address
}

// doctor runs as any user. With sudo it also checks what needs root. It
// exits 0 whenever it could run: the result says what it found.
func (r *runner) doctor(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	d, err := r.machine()
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	wait := r.startUpdateCheck()
	remote := r.remote()
	in, _ := setup.Survey(d, remote)
	root := r.euid() == 0
	if root && in.Settings.AdminSocket != "" {
		d.Broker = setup.AdminSocket{Path: in.Settings.AdminSocket}
	}
	rep := setup.Doctor(r.ctx, d, setup.DoctorOptions{Lang: r.lang, Root: root, Remote: remote,
		Status: func(context.Context) (proto.StatusResult, *proto.Error) {
			var st proto.StatusResult
			_, perr := r.call(proto.VerbStatus, nil, &st)
			return st, perr
		}})
	upd := wait()
	res := doctorResult{Report: rep, Failed: rep.Count(setup.StateFailed), Warnings: rep.Count(setup.StateWarning),
		Update: upd.Notice}
	o := outcome{result: res}
	if !r.json {
		o.text = r.doctorText(forScreen(rep), in, remote, r.line.has(flagVerbose), upd)
	}
	return o
}

// updateLines are the update notice of doctor, and the line of a build
// from source.
func (r *runner) updateLines(upd update.Result) []string {
	lines := r.noticeLines(upd)
	if upd.Dev {
		lines = append(lines, "", r.out.Dim(sprintf(r.t.UpdateDev, r.env.Version)))
	}
	return lines
}

// doctorText heads with what doctor found, then lists only the checks that
// failed or warn, each with its reason dim and its fix. --verbose lists
// every check, the role of the machine and the raw errors.
func (r *runner) doctorText(rep setup.Report, in setup.Installation, remote string, verbose bool, upd update.Result) string {
	s := r.lang.Sec()
	failed, warned := rep.Count(setup.StateFailed), rep.Count(setup.StateWarning)
	head := s.AllGood
	if failed+warned > 0 {
		var found []string
		if failed > 0 {
			found = append(found, r.lang.Problems(failed))
		}
		if warned > 0 {
			found = append(found, r.lang.Warnings(warned))
		}
		head = strings.Join(found, ", ")
	}
	ran := len(rep.Checks) - rep.Count(setup.StateSkipped)
	lines := []string{r.out.Bold(head) + r.out.Dim(" · "+r.lang.Checks(ran))}
	if verbose && rep.Role != setup.RoleNone {
		lines = append(lines, "", r.out.Dim(r.installationLine(in, remote)))
	}
	width := r.proseWidth()
	var body []string
	for _, c := range rep.Checks {
		if !verbose && (c.State == setup.StateOK || c.State == setup.StateSkipped) {
			continue
		}
		text := c.Text
		if c.Detail != "" && !verbose {
			text += s.DetailHidden
		}
		body = append(body, r.checkLine(c.State, text))
		for _, l := range style.Wrap(c.Reason, width, resultIndent) {
			body = append(body, r.out.Dim(l))
		}
		if isCommand(c.Fix) {
			body = append(body, resultIndent+r.out.Hint(c.Fix))
		} else {
			body = append(body, style.Wrap(c.Fix, width, resultIndent)...)
		}
		if c.Detail != "" && verbose {
			for _, l := range strings.Split(strings.TrimRight(c.Detail, "\n"), "\n") {
				body = append(body, resultIndent+r.out.Dim(l))
			}
		}
	}
	if len(body) > 0 {
		lines = append(append(lines, ""), body...)
	}
	lines = append(lines, r.updateLines(upd)...)
	// The risks that stay open are not checks: they show whenever there
	// are some, so that a clean report never hides them.
	if len(rep.Risks) > 0 {
		lines = append(lines, "", r.out.Bold(s.OpenRisks))
		for _, risk := range rep.Risks {
			wrapped := style.Wrap(risk, width, resultIndent+resultIndent)
			if len(wrapped) == 0 {
				continue
			}
			wrapped[0] = resultIndent + bullet + strings.TrimLeft(wrapped[0], " ")
			lines = append(lines, wrapped...)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// checkLine is a check with its mark.
func (r *runner) checkLine(state setup.CheckState, text string) string {
	switch state {
	case setup.StateOK:
		return r.out.OK(text)
	case setup.StateWarning:
		return r.out.Warn(text)
	case setup.StateFailed:
		return r.out.Fail(text)
	}
	return r.out.Dim(markSkipped) + text
}

// isCommand: a fix that is only a command to run gets the arrow; a fix in
// words stays a sentence.
func isCommand(fix string) bool {
	return (strings.HasPrefix(fix, "sudo aeat ") || strings.HasPrefix(fix, "aeat ")) && !strings.Contains(fix, ". ") && !strings.HasSuffix(fix, ".")
}

// proseWidth is the width of the sentences of doctor and security: the
// terminal, at most wrapWidth.
func (r *runner) proseWidth() int {
	if r.width > 0 && r.width < wrapWidth {
		return r.width
	}
	return wrapWidth
}

// installationLine names the role of this machine and its levers.
func (r *runner) installationLine(in setup.Installation, remote string) string {
	s := r.lang.Sec()
	if in.Role == setup.RoleNone {
		return s.RoleNone
	}
	return sprintf(s.ThisInstallation, setup.RoleText(r.lang, in.Role, remote), setup.LeversText(r.lang, in))
}

// securitySection is a section of aeat security in JSON.
type securitySection struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Text  []string      `json:"text"`
	Links []i18nLinkOut `json:"links,omitempty"`
}

type i18nLinkOut struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type installationOut struct {
	Role       setup.Role   `json:"role"`
	Levers     setup.Levers `json:"levers"`
	Comparecer string       `json:"comparecer,omitempty"`
	// Certificates is the switch certificates.request of a broker here.
	Certificates string `json:"certificates,omitempty"`
	// Key is where the private key of a broker here is: credential or tpm.
	Key string `json:"key,omitempty"`
	// Approval is how a broker here authorizes the key: agent or human.
	Approval string `json:"approval,omitempty"`
}

// approvalMode is key.approval of a broker configuration: agent when the
// file has none. Empty without a configuration.
func approvalMode(in setup.Installation) string {
	switch {
	case keyStorage(in) == "":
		return ""
	case in.Settings.Approval == config.ApprovalHuman:
		return config.ApprovalHuman
	}
	return config.ApprovalAgent
}

// keyStorage is key.storage of a broker configuration: credential when the
// file has none. Empty without a configuration.
func keyStorage(in setup.Installation) string {
	switch {
	case in.Role != setup.RoleHere && in.Role != setup.RoleDevice:
		return ""
	case in.Settings.KeyStorage == "":
		return config.KeyStorageCredential
	}
	return in.Settings.KeyStorage
}

// certificatesSwitch is the value of certificates.request in a broker
// configuration: off when the file has none. Empty without a configuration.
func certificatesSwitch(st config.Settings) string {
	if st.Comparecer == "" {
		return ""
	}
	if st.CertificatesRequest == "" {
		return config.CertificatesRequestOff
	}
	return st.CertificatesRequest
}

type securityResult struct {
	Sections     []securitySection `json:"sections"`
	Installation installationOut   `json:"installation"`
}

// security explains plan section 9. It reads the configuration, which
// everyone can read, and calls nothing.
func (r *runner) security(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	d, err := r.machine()
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	remote := r.remote()
	in, _ := setup.Survey(d, remote)
	levers := r.line.has(flagLevers) || r.line.has(flagPalancas)
	rootOnly := r.line.has(flagRoot)
	res := securityResult{Installation: installationOut{
		Role: in.Role, Levers: in.Levers, Comparecer: in.Settings.Comparecer, Certificates: certificatesSwitch(in.Settings),
		Key: keyStorage(in), Approval: approvalMode(in),
	}}
	var shown []i18n.Section
	for _, sec := range r.lang.SectionsFor(d.System()) {
		if (levers || rootOnly) && !(levers && sec.ID == i18n.SectionLevers) && !(rootOnly && sec.ID == i18n.SectionRoot) {
			continue
		}
		shown = append(shown, sec)
		out := securitySection{ID: sec.ID, Title: sec.Title, Text: sec.Text}
		for _, l := range sec.Links {
			out.Links = append(out.Links, i18nLinkOut{Title: l.Title, URL: l.URL})
		}
		res.Sections = append(res.Sections, out)
	}
	return outcome{result: res, text: r.securityText(shown, in, remote, !levers && !rootOnly)}
}

func (r *runner) securityText(sections []i18n.Section, in setup.Installation, remote string, all bool) string {
	s := r.lang.Sec()
	var b strings.Builder
	wrap := func(text string) {
		for _, line := range style.Wrap(text, wrapWidth, "") {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString(s.Title + "\n")
	if all {
		wrap(s.Intro)
	}
	for _, sec := range sections {
		b.WriteString("\n" + sec.Title + "\n")
		for i, p := range sec.Text {
			if i > 0 {
				b.WriteString("\n")
			}
			wrap(p)
		}
		// What holds for this machine stands apart from the text above.
		switch sec.ID {
		case i18n.SectionTPMHere:
			if k := keyStorage(in); k != "" {
				state := s.KeyHereExport
				switch {
				case k == config.KeyStorageTPM:
					state = s.KeyHereInside
				case k == config.KeyStorageCredential && in.Settings.KeySealed == config.SealedHost:
					state = s.KeyHereHost
				case k == config.KeyStorageCredential && in.Settings.KeySealed == "":
					state = s.KeyHereUnknown
				}
				b.WriteString("\n")
				wrap(state)
			}
		case i18n.SectionAgent:
			if a := approvalMode(in); a != "" {
				permanent, eachUse := s.HerePermanent, s.HereEachUse
				// The key of this machine is in a keychain, not in a TPM.
				if in.Settings.KeyStorage == config.KeyStorageKeychain {
					permanent, eachUse = s.MacHerePermanent, s.MacHereEachUse
				}
				state := permanent
				if a == config.ApprovalHuman {
					state = eachUse
				}
				b.WriteString("\n")
				wrap(state)
			}
		case i18n.SectionComparecer:
			if in.Settings.Comparecer != "" {
				state := s.Off
				if in.Settings.Comparecer == config.ComparecerOn {
					state = s.On
				}
				b.WriteString("\n")
				wrap(sprintf(s.ComparecerState, state))
			}
		case i18n.SectionCertificates:
			if v := certificatesSwitch(in.Settings); v != "" {
				state := s.Off
				if v == config.CertificatesRequestOn {
					state = s.On
				}
				b.WriteString("\n")
				wrap(sprintf(s.CertificatesState, state))
			}
		case i18n.SectionLevers:
			b.WriteString("\n")
			wrap(r.installationLine(in, remote))
			if in.Levers.Isolate != setup.LeverOn {
				wrap(s.Lever1How)
			}
			if in.Levers.Move != setup.LeverOn {
				wrap(s.Lever2How)
			}
		}
		for _, l := range sec.Links {
			b.WriteString(indent + linkMark + l.Title + ": " + l.URL + "\n")
		}
	}
	return b.String()
}
