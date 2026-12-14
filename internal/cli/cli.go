// Package cli is the command line of aeat: it reads the arguments, calls
// the broker through internal/client, and prints the answer for people in
// Spanish or English, or as one JSON response with --json.
package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/style"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// Env is what the CLI gets from the process.
type Env struct {
	Args         []string // without the program name
	Getenv       func(string) string
	Stdout       io.Writer
	Stderr       io.Writer
	Version      string
	SystemSocket string                   // empty: the socket of a production installation
	Hostname     func() (string, error)   // nil: os.Hostname
	Now          func() time.Time         // nil: time.Now
	Euid         func() int               // nil: os.Geteuid
	TTY          func() (*os.File, error) // nil: open /dev/tty
	Terminals    func() bool              // nil: whether standard input and output are terminals
	Admin        func() setup.Deps        // nil: this machine, for the admin commands
	// Session explains a local broker socket that refuses the user; nil:
	// the files and the process of this machine.
	Session *client.Session
	// CanBecomeRoot tells whether a local user can become root without a
	// password; nil: its groups on this machine.
	CanBecomeRoot func(ctx context.Context, user string) bool
	// Styled tells whether the text for people gets bold, dim and color;
	// nil: when its stream is a terminal. NO_COLOR and TERM=dumb turn it
	// off either way.
	Styled func() bool
	// Update answers whether a newer release exists: from the cache, and
	// with network from the release list when the cache is a day old.
	// nil: no check.
	Update func(ctx context.Context, network bool) update.Result
	// Releases gives aeat update its release source; nil: GitHub releases.
	Releases func() (setup.ReleaseSource, error)
}

// goos is the system of this machine, for the texts that differ by system.
func (r *runner) goos() string {
	if r.env.Admin != nil {
		return r.env.Admin().System()
	}
	return runtime.GOOS
}

// command is one command of the tree.
type command struct {
	path  string   // "notifications list"
	flags []string // accepted besides commonFlags
	help  string   // in English, without the footer
	run   func(r *runner, args []string) outcome
}

// Groups: a word that only leads to commands.
const (
	groupNotifications = "notifications"
	groupBroker        = "broker"
	groupConfig        = "config"
	groupCallers       = "callers"
	groupTrace         = "trace"
	groupNIF           = "nif"
	groupDeclarations  = "declarations"
	groupCertificates  = "certificates"
	commandHelp        = "help"
	commandSetup       = "setup"
	commandUninstall   = "uninstall"
)

var groupHelp = map[string]string{
	groupNotifications: helpNotifications,
	groupBroker:        helpBroker,
	groupConfig:        helpConfig,
	groupCallers:       helpCallers,
	groupTrace:         helpTrace,
	groupNIF:           helpNIFCheck,
	groupDeclarations:  helpDeclarations,
	groupCertificates:  helpCertificates,
}

var commands = map[string]command{
	"notifications list": {flags: []string{flagPending, flagType, flagFrom, flagTo},
		help: helpList, run: (*runner).list},
	"notifications check":      {flags: []string{flagAll}, help: helpCheck, run: (*runner).check},
	"notifications show":       {help: helpShow, run: (*runner).show},
	"notifications download":   {flags: []string{flagOut}, help: helpDownload, run: (*runner).download},
	"notifications comparecer": {flags: []string{flagOut}, help: helpComparecer, run: (*runner).comparecer},
	"nif check":                {help: helpNIFCheck, run: (*runner).nifCheck},
	"declarations list":        {flags: declarationsListFlags, help: helpDeclarations, run: (*runner).declarationsList},
	commandDeclarationsReceipt: {flags: declarationsReceiptFlags, help: helpDeclarations, run: (*runner).declarationsReceipt},
	commandCertificatesRequest: {flags: certificatesRequestFlags, help: helpCertificates, run: (*runner).certificatesRequest},
	commandCertificatesDownload: {flags: certificatesDownloadFlags, help: helpCertificates,
		run: (*runner).certificatesDownload},
	"certificates types": {help: helpCertificates, run: (*runner).certificatesTypes},
	"status":             {help: helpStatus, run: (*runner).status},
	"policy":             {help: helpPolicy, run: (*runner).policy},
	"lock":               {help: helpLock, run: (*runner).lock},
	"connect":            {flags: []string{flagNoWait}, help: helpConnect, run: (*runner).connect},
	"lang":               {help: helpLang, run: (*runner).langCommand},
	"version":            {help: helpVersion, run: (*runner).version},
	"agent-guide":        {help: helpAgentGuide, run: (*runner).agentGuide},
	"broker run":         {flags: []string{flagConfig}, help: helpBroker, run: (*runner).brokerRun},
	"setup": {flags: slices.Concat(setupFlags, devFlags, devFrames, []string{flagEnv, flagCensusName}),
		help: helpSetup, run: (*runner).setupCommand},
	"config set":      {help: helpConfig, run: (*runner).configSet},
	"callers add":     {flags: []string{flagAcceptRootRisk}, help: helpCallers, run: (*runner).callersAdd},
	"callers remove":  {help: helpCallers, run: (*runner).callersRemove},
	"callers list":    {help: helpCallers, run: (*runner).callersList},
	"callers approve": {help: helpCallers, run: (*runner).callersApprove},
	"trace export":    {flags: []string{flagSince, flagOut}, help: helpTrace, run: (*runner).traceExport},
	"uninstall":       {flags: []string{flagYes}, help: helpUninstall, run: (*runner).uninstall},
	"doctor":          {flags: []string{flagVerbose}, help: helpDoctor, run: (*runner).doctor},
	"security": {flags: []string{flagLevers, flagPalancas, flagRoot},
		help: helpSecurity, run: (*runner).security},
	commandUpdate: {flags: []string{flagCheck, flagFrom, flagVersion, flagRollback, flagYes, flagChannel},
		help: helpUpdate, run: (*runner).selfUpdate},
}

// runner holds one run of the CLI.
type runner struct {
	ctx    context.Context
	env    Env
	line   commandLine
	cmd    command
	lang   i18n.Lang
	source i18n.Source
	t      *i18n.Text
	json   bool
	target client.Target // the broker of the last call, for the error texts
	exit   int
	out    style.Style // standard output
	errs   style.Style // standard error
	width  int         // columns of standard output; 0: no limit

	// approval is the password the person typed, for every call of this
	// run; remember is --remember in seconds.
	approval *proto.Approval
	remember int

	// told: the output already shows the update notice.
	told bool
}

// Run runs the command line and returns the exit code.
func Run(ctx context.Context, env Env) int {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.Hostname == nil {
		env.Hostname = os.Hostname
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	r := &runner{ctx: ctx, env: env, line: parse(env.Args)}
	r.json = r.line.has(flagJSON)
	r.out, r.errs, r.width = styles(env)
	langErr := r.chooseLanguage()
	r.print(r.dispatch(langErr))
	r.securityNotice()
	return r.exit
}

// dispatch finds the command and runs it. Problems are reported in this
// order: an unknown command, an unknown language, then
// --help, then the flags, then the arguments of the command.
func (r *runner) dispatch(langErr *outcome) outcome {
	words := r.line.words
	if len(words) == 0 {
		switch {
		case langErr != nil:
			return *langErr
		case r.line.has(flagHelp) || r.line.has(flagH):
		case r.line.has(flagVersion) || r.line.err != nil:
			r.cmd = commands["version"] // path "": the root, where --version is a flag
			return r.checked(nil)
		}
		return r.help(helpRoot)
	}
	if words[0] == commandHelp {
		if langErr != nil {
			return *langErr
		}
		return r.helpOf(words[1:])
	}
	cmd, args, ok := find(words)
	if !ok {
		if group, isGroup := groupHelp[words[0]]; isGroup && len(words) == 1 {
			if langErr != nil {
				return *langErr
			}
			return r.help(group + helpFooter)
		}
		return r.unknownCommand(words)
	}
	if langErr != nil {
		return *langErr
	}
	r.cmd = cmd
	if r.line.has(flagHelp) || r.line.has(flagH) {
		return r.help(cmd.help + helpFooter)
	}
	return r.checked(args)
}

// find resolves the words to a command and its arguments.
func find(words []string) (command, []string, bool) {
	if _, isGroup := groupHelp[words[0]]; isGroup {
		if len(words) < 2 {
			return command{}, nil, false
		}
		path := words[0] + " " + words[1]
		c, ok := commands[path]
		c.path = path
		return c, words[2:], ok
	}
	c, ok := commands[words[0]]
	c.path = words[0]
	return c, words[1:], ok
}

// helpOf answers aeat help [COMMAND|TOPIC].
func (r *runner) helpOf(words []string) outcome {
	if len(words) == 0 {
		return r.help(helpRoot)
	}
	if topic, isTopic := helpTopics[words[0]]; isTopic && len(words) == 1 {
		return r.help(topic())
	}
	if group, isGroup := groupHelp[words[0]]; isGroup && len(words) == 1 {
		return r.help(group + helpFooter)
	}
	cmd, _, ok := find(words)
	if !ok {
		return r.unknownCommand(words)
	}
	return r.help(cmd.help + helpFooter)
}

// unknownPath names an unknown command: the group and the next word, or
// the first word.
func unknownPath(words []string) string {
	if _, isGroup := groupHelp[words[0]]; isGroup && len(words) > 1 {
		return strings.Join(words[:2], " ")
	}
	return words[0]
}

// checked checks the flags against the command, then runs it.
func (r *runner) checked(args []string) outcome {
	name := "aeat"
	if r.cmd.path != "" {
		name += " " + r.cmd.path
	}
	flagFailed := func(e flagError) outcome {
		o := r.usageLine(e.line(r, name))
		if e.kind == unknownFlag {
			fix := sprintf(fixCommandHelp, name)
			if r.cmd.path == commandSetup && strings.TrimPrefix(e.flag, "--") == commandUninstall {
				fix = fixUninstall // uninstall is a command, not a flag of setup
			}
			o = o.briefly(sprintf(r.t.UnknownFlagSay, e.flag), fix)
		}
		return o
	}
	if e := r.line.err; e != nil {
		return flagFailed(*e)
	}
	for flag := range r.line.flags {
		if !slices.Contains(commonFlags, flag) && !slices.Contains(r.cmd.flags, flag) &&
			!(r.cmd.path == "" && flag == flagVersion) &&
			!(flag == flagRemember && signingCommands[r.cmd.path]) {
			return flagFailed(flagError{unknownFlag, flag})
		}
	}
	if r.line.has(flagRemember) {
		v := r.flag(flagRemember)
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d > proto.MaxRememberSeconds*time.Second {
			return r.usage(r.t.BadRemember, v)
		}
		r.remember = int(d / time.Second)
	}
	return r.cmd.run(r, args)
}

// signingCommands use the key of the certificate. When the broker asks
// for a password at each use, they read it from the terminal, and they
// take --remember.
var signingCommands = map[string]bool{
	"notifications list": true, "notifications check": true, "notifications show": true,
	"notifications download": true, "notifications comparecer": true, "nif check": true,
	"declarations list": true, commandDeclarationsReceipt: true,
	commandCertificatesRequest: true, commandCertificatesDownload: true,
}

// help prints a help text: always text, always on standard output.
func (r *runner) help(text string) outcome {
	r.json = false
	return outcome{text: text}
}

func (r *runner) flag(name string) string { return r.line.flags[name] }

// exactArgs checks the number of arguments of a command.
func (r *runner) exactArgs(args []string, n int, usage string) *outcome {
	if len(args) < n {
		o := r.missingArg(usage)
		return &o
	}
	if len(args) > n {
		o := r.extraArg(args[n])
		return &o
	}
	return nil
}

// briefly gives an error its short form for people.
func (o outcome) briefly(say, fix string) outcome {
	o.say, o.fix = say, fix
	return o
}

// commandHelp is the help command of the current command.
func (r *runner) commandHelp() string {
	name := "aeat"
	if r.cmd.path != "" {
		name += " " + r.cmd.path
	}
	return sprintf(fixCommandHelp, name)
}

func (r *runner) missingArg(usage string) outcome {
	return r.usage(r.t.MissingArg, usage).briefly(r.t.MissingArgSay, r.commandHelp())
}

func (r *runner) extraArg(arg string) outcome {
	return r.usageLine(sprintf(r.t.ExtraArg, arg, "aeat "+r.cmd.path)).briefly(sprintf(r.t.ExtraArgSay, arg), r.commandHelp())
}

func (r *runner) unknownCommand(words []string) outcome {
	p := unknownPath(words)
	return r.usage(r.t.UnknownCommand, p).briefly(sprintf(r.t.UnknownCommandSay, p), fixHelp)
}

// outDir is --out, or the current folder; it must exist.
func (r *runner) outDir() (string, *outcome) {
	dir := r.flag(flagOut)
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		o := r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
		return "", &o
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		o := r.usage(r.t.NoOutDir, dir)
		return "", &o
	}
	return dir, nil
}

func (r *runner) fileExists(path string) outcome {
	return r.usage(r.t.FileExists, path).briefly(sprintf(r.t.FileExistsSay, path), "")
}

// usage is a usage error: exit 2, code invalid_argument.
func (r *runner) usage(format string, args ...any) outcome {
	return r.usageLine(sprintf(format, args...))
}

func (r *runner) usageLine(line string) outcome {
	return outcome{err: &proto.Error{Code: proto.CodeInvalidArgument}, lines: []string{line}}
}
