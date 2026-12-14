package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// demos run only when named: they record, they do not belong to all.
var demos = []scenario{
	{"ui-demo", "Flow A in the Charm interface, recorded in a pseudo terminal", uiDemo},
}

// The recording of ui-demo.
const (
	demoCols    = 120
	demoRows    = 50
	demoTerm    = "xterm-256color"
	demoCert    = "/dev/shm/mi-certificado.p12" // a tmpfs, as in flow A
	demoFrames  = "/tmp/frames.txt"
	uiDir       = "ui" // beside system in .verify
	castFile    = "flow-a-es.cast"
	framesFile  = "flow-a-es-frames.txt"
	momentsFile = "flow-a-es-moments.txt"
	castVersion = 2
	castOutput  = "o"
	// keyPause is the time a person takes to read a question.
	keyPause = 700 * time.Millisecond
	// Keys as a terminal sends them in raw mode.
	keyEnter = "\r"
	keySpace = " "
	keyLeft  = "\x1b[D"
	keyCtrlC = "\x03"
	// exitInterrupted is the exit code of setup stopped with Ctrl-C.
	exitInterrupted = 130
)

// keystroke is what the demo types once wait shows on the screen.
type keystroke struct {
	wait, keys string
}

// uiDemo answers every question of flow A in Spanish with the keys of a
// person, in a pseudo terminal of demoCols columns, and keeps the cast
// and the text of the screen in .verify/ui/.
func uiDemo(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.sh(fmt.Sprintf("cp %s/%s.p12 %s", fakeDir, fakeaeat.ClientRSA, demoCert))
	t := i18n.ES.S()
	steps := []keystroke{
		{t.LanguageQuestion, keyEnter},
		{t.CertPathQuestion, demoCert + keyEnter},
		{t.ApprovalQuestion, keyEnter},
		{t.LocationQuestion, keyEnter},
		{t.CallersQuestion, keySpace + keyEnter},
		{t.ComparecerQuestion, keyEnter},
		{t.CertificatesQuestion, keyEnter},
		{fmt.Sprintf(t.PasswordPrompt, filepath.Base(demoCert)), password + keyEnter},
	}
	args := append([]string{installer, "setup", "--dev-frames", demoFrames}, devFlags(f)...)
	line := fmt.Sprintf("stty cols %d rows %d && exec %s", demoCols, demoRows, quote(args))

	s.note("Ctrl-C at a question stops setup in raw mode")
	stop := []keystroke{steps[0], steps[1], {t.ApprovalQuestion, keyCtrlC}}
	c, code := m.record(line, stop)
	s.check(code == exitInterrupted, "Ctrl-C exits %d (got %d)", exitInterrupted, code)
	s.check(strings.Contains(stripANSI(c.raw()), t.Interrupted), "the screen says %q", t.Interrupted)
	s.check(m.exists(demoCert) && !m.exists(config.DefaultPath), "the .p12 is still there and nothing was installed")

	s.note("flow A to the end")
	c, code = m.record(line, steps)
	frames, err := m.quiet("cat", demoFrames)
	s.must(err, "read the frames")
	s.printf("root@%s$ %s   (in a pseudo terminal of %d columns; the harness types the keys)\n%s[exit %d]\n",
		m.label, quote(args), demoCols, frames, code)

	s.check(code == 0, "setup finished")
	for _, k := range steps {
		s.check(strings.Contains(frames, k.wait), "the screen asked %q", k.wait)
	}
	s.check(strings.Contains(frames, fmt.Sprintf(t.ApprovalChosen, t.ApprovalPermanent)), "Enter kept the permanent authorization")
	s.check(strings.Contains(frames, fmt.Sprintf(t.CallersChosen, userAgent)), "space marked agent")
	s.check(strings.Contains(frames, fmt.Sprintf(t.CertificatesChosen, t.ComparecerDenied)), "Enter kept certificate requests off (default No)")
	welcome, aha := moments(frames, t)
	s.check(strings.Contains(welcome, i18n.Tagline), "the welcome ends on the tagline")
	s.check(strings.Contains(aha, t.Reached) && strings.Contains(aha, t.Deleted), "the aha moment ends on the count and the deletion")
	plain := stripANSI(c.raw())
	s.check(strings.Contains(plain, fmt.Sprintf(t.Deleting, "")), "the path dissolved on the screen before the deletion line")
	s.check(strings.Contains(strings.ReplaceAll(plain, "\r", ""), "\n"+strings.Join(setup.AgentText(t, false), "\n")+"\n"), "the text for the agent is on the screen as is, to copy")
	s.check(!strings.Contains(c.raw(), password) && !strings.Contains(frames, password), "the password never reached the screen")

	dir := filepath.Join(filepath.Dir(filepath.Dir(s.dir)), uiDir, filepath.Base(s.dir))
	s.must(os.MkdirAll(dir, 0o700), "create "+dir)
	s.must(c.save(filepath.Join(dir, castFile)), "write the cast")
	s.must(os.WriteFile(filepath.Join(dir, framesFile), []byte(frames), 0o600), "write the frames")
	s.must(os.WriteFile(filepath.Join(dir, momentsFile), []byte(welcome+"\n"+aha), 0o600), "write the moments")
	s.note("cast and frames in %s", dir)
}

// moments cuts the final frames of the welcome and of the aha moment out
// of the text of the screen.
func moments(frames string, t *i18n.Setup) (welcome, aha string) {
	welcome, _, _ = strings.Cut(frames, t.LanguageQuestion)
	if i := strings.Index(frames, t.Reached); i >= 0 {
		aha = frames[i:]
		if j := strings.Index(aha, t.Deleted); j >= 0 {
			aha = aha[:j+len(t.Deleted)] + "\n"
		}
	}
	return strings.TrimRight(welcome, "\n› ") + "\n", aha
}

// record runs line as root in a pseudo terminal of TERM demoTerm, types
// each keystroke once its text shows, and returns what the terminal got.
func (b *box) record(line string, steps []keystroke) (*cast, int) {
	ctx, cancel := context.WithTimeout(b.s.ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", "--interactive", "--env", "TERM="+demoTerm, b.name,
		"script", "--quiet", "--return", "--flush", "--command", line, "/dev/null")
	stdin, err := cmd.StdinPipe()
	b.s.must(err, "stdin of script")
	c := &cast{start: time.Now(), reply: stdin}
	cmd.Stdout, cmd.Stderr = c, c
	b.s.must(cmd.Start(), "start script")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	seen := 0
	for {
		select {
		case err := <-done:
			var ee *exec.ExitError
			switch {
			case errors.As(err, &ee):
				return c, ee.ExitCode()
			case err != nil:
				b.s.fatal("run setup: %v", err)
			}
			return c, 0
		case <-time.After(waitStep):
			if len(steps) == 0 {
				continue
			}
			plain := stripANSI(c.raw())
			if i := strings.Index(plain[seen:], steps[0].wait); i >= 0 {
				seen += i + len(steps[0].wait)
				time.Sleep(keyPause)
				_, _ = io.WriteString(stdin, steps[0].keys)
				steps = steps[1:]
			}
		}
	}
}

// ansi matches the control sequences of a terminal.
var ansi = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[()][0-9A-Z]|[0-9=>A-Za-z])`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// A terminal answers the Primary Device Attributes request (DA1). The
// interface waits for that answer when it ends, so that no late reply is
// left for the next reader, for up to half a second.
const (
	da1Request = "\x1b[c"
	da1Reply   = "\x1b[?62;22c" // a VT220 with ANSI color
)

// cast is an asciicast v2 recording of the output of a command. A
// character cut between two writes waits for the next one. It answers
// each DA1 request on reply, as the terminal would.
type cast struct {
	mu      sync.Mutex
	start   time.Time
	events  [][]any
	carry   []byte
	all     bytes.Buffer
	reply   io.Writer
	answers int
}

func (c *cast) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all.Write(p)
	for ; c.answers < bytes.Count(c.all.Bytes(), []byte(da1Request)); c.answers++ {
		_, _ = io.WriteString(c.reply, da1Reply)
	}
	b := append(c.carry, p...)
	n := whole(b)
	c.carry = bytes.Clone(b[n:])
	if n > 0 {
		c.events = append(c.events, []any{time.Since(c.start).Seconds(), castOutput, string(b[:n])})
	}
	return len(p), nil
}

func (c *cast) raw() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all.String()
}

// whole is the length of b without a UTF-8 character cut at its end.
func whole(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return len(b)
			}
			return i
		}
	}
	return len(b)
}

// save writes the cast: a header line, then one line per output.
func (c *cast) save(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	header := map[string]any{
		"version": castVersion, "width": demoCols, "height": demoRows,
		"timestamp": c.start.Unix(), "title": "sudo aeat setup (flow A)",
		"env": map[string]string{"TERM": demoTerm},
	}
	if err := enc.Encode(header); err != nil {
		return err
	}
	for _, e := range c.events {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return os.WriteFile(path, out.Bytes(), 0o600)
}
