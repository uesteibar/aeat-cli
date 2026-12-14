package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/sede"
)

// Flags of the command line. One table for every command, so a flag
// always takes a value or never does; each command then says which flags
// it accepts.
const (
	flagJSON    = "--json"
	flagHelp    = "--help"
	flagH       = "-h"
	flagLang    = "--lang"
	flagVersion = "--version"
	flagPending = "--pending"
	flagType    = "--type"
	flagFrom    = "--from"
	flagTo      = "--to"
	flagOut     = "--out"
	flagNoWait  = "--no-wait"
	flagConfig  = "--config"
	flagAll     = "--all"
	flagModel   = "--model"
	flagYear    = "--year"
	flagPeriod  = "--period"

	flagCensusName = "--census-name"
	endOfFlags     = "--"

	// aeat certificates.
	flagDate           = "--date"
	flagPurpose        = "--" + sede.FlagPurpose
	flagCountry        = "--" + sede.FlagCountry
	flagEUCountry      = "--" + sede.FlagEUCountry
	flagEpigrafe       = "--" + sede.FlagEpigrafe
	flagSection        = "--" + sede.FlagSection
	flagHistory        = "--" + sede.FlagHistory
	flagNoRecipients   = "--" + sede.FlagNoRecipients
	flagContractorNIF  = "--" + sede.FlagContractorNIF
	flagContractorName = "--" + sede.FlagContractorName

	// aeat setup and the admin commands.
	flagCert           = "--cert"
	flagHere           = "--here"
	flagDedicated      = "--dedicated"
	flagListen         = "--listen"
	flagCaller         = "--caller"
	flagAllUsers       = "--all-users"
	flagComparecer     = "--comparecer"
	flagCertificates   = "--certificates"
	flagYesDeleteCert  = "--yes-delete-cert"
	flagNoTPM          = "--no-tpm"
	flagAcceptRootRisk = "--accept-root-risk"
	flagUpdate         = "--update"
	flagTPMKey         = "--tpm-key"
	flagApproval       = "--approval"
	flagYes            = "--yes"
	flagSince          = "--since"

	// Keeps the password of the certificate in the broker for a while.
	flagRemember = "--remember"

	// aeat security.
	flagLevers   = "--levers"
	flagPalancas = "--palancas"
	flagRoot     = "--root"

	// aeat doctor.
	flagVerbose = "--verbose"

	// aeat update; it also takes --from, --yes and --version, whose tag is
	// the word after it.
	flagCheck    = "--check"
	flagRollback = "--rollback"
	flagChannel  = "--channel"

	// Hidden: the AEAT environment of setup (production or preproduction).
	flagEnv = "--env"
	// Only in builds with the aeattesthook tag: a fake AEAT for the system
	// tests.
	flagDevEndpoint    = "--dev-endpoint"
	flagDevCA          = "--dev-ca"
	flagDevNow         = "--dev-now"
	flagDevAEATTimeout = "--dev-aeat-timeout"
	// Only in builds with the aeattesthook tag: a file that gets the text
	// of the Charm front end, for just ui-demo.
	flagDevFrames = "--dev-frames"
)

var takesValue = map[string]bool{
	flagJSON: false, flagHelp: false, flagH: false, flagVersion: false,
	flagPending: false, flagNoWait: false, flagAll: false,
	flagLang: true, flagType: true, flagFrom: true, flagTo: true, flagOut: true, flagConfig: true,
	flagCert: true, flagHere: false, flagDedicated: false, flagListen: true, flagCaller: true,
	flagAllUsers: false, flagComparecer: true, flagCertificates: true, flagYesDeleteCert: false, flagNoTPM: false,
	flagAcceptRootRisk: false, flagUpdate: false, flagTPMKey: false, flagYes: false, flagSince: true,
	flagLevers: false, flagPalancas: false, flagRoot: false, flagVerbose: false, flagRemember: true, flagApproval: true,
	flagCheck: false, flagRollback: false, flagChannel: true,
	flagEnv:   true,
	flagModel: true, flagYear: true, flagPeriod: true, flagCensusName: true,
	flagDate: true, flagPurpose: true, flagCountry: true, flagEUCountry: true, flagEpigrafe: true,
	flagSection: true, flagHistory: false, flagNoRecipients: false, flagContractorNIF: true, flagContractorName: true,
}

// devFlags point setup at a fake AEAT, and devFrames records the screen of
// setup. A release build has neither: there they are unknown flags.
var (
	devFlags  = devOnly(flagDevEndpoint, flagDevCA, flagDevNow, flagDevAEATTimeout)
	devFrames = devOnly(flagDevFrames)
)

func devOnly(flags ...string) []string {
	if !devHooks {
		return nil
	}
	return flags
}

func init() {
	for _, f := range slices.Concat(devFlags, devFrames) {
		takesValue[f] = true
	}
}

// repeatable flags keep every value; the others keep the last one.
var repeatable = map[string]bool{flagCaller: true}

// commonFlags are accepted by every command.
var commonFlags = []string{flagJSON, flagHelp, flagH, flagLang}

// flagError is the first problem of the command line. Its text depends on
// the language and the command, known only after parsing.
type flagError struct {
	kind flagProblem
	flag string
}

type flagProblem int

const (
	unknownFlag flagProblem = iota + 1
	missingValue
	unexpectedValue
)

// line is the explanation for people.
func (e flagError) line(r *runner, command string) string {
	switch e.kind {
	case missingValue:
		return fmt.Sprintf(r.t.MissingValue, e.flag)
	case unexpectedValue:
		return fmt.Sprintf(r.t.FlagNoValue, e.flag)
	default:
		return fmt.Sprintf(r.t.UnknownFlag, e.flag, command)
	}
}

// commandLine is a parsed command line: the words, then the flags.
type commandLine struct {
	words []string
	flags map[string]string
	multi map[string][]string // the values of repeatable flags
	err   *flagError
}

func (c commandLine) has(flag string) bool {
	_, ok := c.flags[flag]
	return ok
}

// parse reads --name value and --name=value anywhere; "--" ends the flags.
// It keeps the first problem and goes on, so --json and --lang still count
// for the error message.
func parse(args []string) commandLine {
	c := commandLine{flags: map[string]string{}, multi: map[string][]string{}}
	fail := func(kind flagProblem, flag string) {
		if c.err == nil {
			c.err = &flagError{kind, flag}
		}
	}
	set := func(name, value string) {
		c.flags[name] = value
		if repeatable[name] {
			c.multi[name] = append(c.multi[name], value)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == endOfFlags {
			c.words = append(c.words, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			c.words = append(c.words, a)
			continue
		}
		name, value, inline := strings.Cut(a, "=")
		valued, known := takesValue[name]
		switch {
		case !known:
			fail(unknownFlag, name)
		case !valued && inline:
			fail(unexpectedValue, name)
		case !valued:
			c.flags[name] = ""
		case inline:
			set(name, value)
		case i+1 < len(args):
			i++
			set(name, args[i])
		default:
			fail(missingValue, name)
		}
	}
	return c
}
