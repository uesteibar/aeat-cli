package config

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
)

// Settings is the content of a configuration file, in the form aeat setup
// writes it and the admin commands change it.
type Settings struct {
	Environment string
	Trace       string // TraceOn, or empty or TraceOff: not written
	Dev         *DevSettings
	Comparecer  string
	// CertificatesRequest is empty when the file has no saved value:
	// setup --update asks then.
	CertificatesRequest string
	Local               []string
	LocalAll            bool
	Remote              []RemoteCaller
	Socket              string // empty: DefaultSocket
	AdminSocket         string // empty: DefaultAdminSocket
	Network             string
	ServerIdentity      string
	RequestsPerMinute   int    // 0: DefaultRequestsPerMinute
	CensusName          string // empty: not written, the name of the certificate
	NIFCheck            string // NIFCheckOff, or empty or NIFCheckOn: not written
	NIFChecksPerHour    int    // 0: DefaultNIFChecksPerHour
	NIFChecksPerDay     int    // 0: DefaultNIFChecksPerDay
	KeyStorage          string // empty or KeyStorageCredential: not written
	KeySealed           string // SealedTPM or SealedHost for a key credential; empty: not recorded
	Approval            string // empty or ApprovalAgent: not written
	KeyAuthFile         string // dev only
}

// DevSettings is the [dev] table.
type DevSettings struct {
	Endpoint     string
	CA           string
	IdentityFile string
	Now          time.Time
	AEATTimeout  string
}

// ReadSettings reads a configuration file without checking its values.
// Parse checks them.
func ReadSettings(data []byte) (Settings, error) {
	f, err := decode(data)
	if err != nil {
		return Settings{}, err
	}
	s := Settings{
		Environment:         f.Environment,
		Trace:               f.Trace,
		Comparecer:          f.Notifications.Comparecer,
		CertificatesRequest: f.Certificates.Request,
		Local:               f.Callers.Local,
		LocalAll:            f.Callers.LocalAll,
		Socket:              f.Listen.Socket,
		AdminSocket:         f.Listen.AdminSocket,
		Network:             f.Listen.Network,
		ServerIdentity:      f.Listen.ServerIdentity,
		KeyStorage:          f.Key.Storage,
		KeySealed:           f.Key.Sealed,
		Approval:            f.Key.Approval,
		KeyAuthFile:         f.Key.AuthFile,
	}
	if d := f.Dev; d != nil {
		s.Dev = &DevSettings{Endpoint: d.Endpoint, CA: d.CA, IdentityFile: d.IdentityFile, Now: d.Now, AEATTimeout: d.AEATTimeout}
	}
	for _, r := range f.Callers.Remote {
		s.Remote = append(s.Remote, RemoteCaller(r))
	}
	if f.Limits.RequestsPerMinute != nil {
		s.RequestsPerMinute = *f.Limits.RequestsPerMinute
	}
	if f.Identity.CensusName != nil {
		s.CensusName = *f.Identity.CensusName
	}
	s.NIFCheck = f.NIFCheck.Enabled
	if f.NIFCheck.PerHour != nil {
		s.NIFChecksPerHour = *f.NIFCheck.PerHour
	}
	if f.NIFCheck.PerDay != nil {
		s.NIFChecksPerDay = *f.NIFCheck.PerDay
	}
	return s, nil
}

const settingsHeader = `# Configuration of the aeat broker. aeat setup wrote it.
# Change it with sudo aeat config set and sudo aeat callers: they check it
# and reload the broker. Owned by root, readable by all: no secret here.
`

// Render writes s as TOML. It refuses a value with a quote, a backslash or
// a control character, so no value can add a key. Parse checks the rest.
func (s Settings) Render() ([]byte, error) {
	w := &tomlWriter{}
	w.raw(settingsHeader)
	w.blank()
	w.str("environment", s.Environment)
	if s.Trace != "" && s.Trace != TraceOff {
		w.str("trace", s.Trace)
	}
	if d := s.Dev; d != nil {
		w.table("dev")
		w.str("endpoint", d.Endpoint)
		w.str("ca", d.CA)
		w.optStr("identity_file", d.IdentityFile)
		if !d.Now.IsZero() {
			w.raw(fmt.Sprintf("now = %s\n", d.Now.Format(time.RFC3339)))
		}
		w.optStr("aeat_timeout", d.AEATTimeout)
	}
	w.table("notifications")
	w.str("comparecer", s.Comparecer)
	if s.CertificatesRequest != "" {
		w.table("certificates")
		w.str("request", s.CertificatesRequest)
	}
	w.table("callers")
	if s.LocalAll {
		w.raw("local_all = true\n")
	}
	if len(s.Local) > 0 || !s.LocalAll {
		w.list("local", s.Local)
	}
	if s.Socket != "" || s.AdminSocket != "" || s.Network != "" || s.ServerIdentity != "" {
		w.table("listen")
		w.optStr("socket", s.Socket)
		w.optStr("admin_socket", s.AdminSocket)
		w.optStr("network", s.Network)
		w.optStr("server_identity", s.ServerIdentity)
	}
	if s.RequestsPerMinute != 0 {
		w.table("limits")
		w.raw(fmt.Sprintf("requests_per_minute = %d\n", s.RequestsPerMinute))
	}
	if s.CensusName != "" {
		w.table("identity")
		w.str("census_name", s.CensusName)
	}
	nifCheckOff := s.NIFCheck != "" && s.NIFCheck != NIFCheckOn
	if nifCheckOff || s.NIFChecksPerHour != 0 || s.NIFChecksPerDay != 0 {
		w.table("nif_check")
		if nifCheckOff {
			w.str("enabled", s.NIFCheck)
		}
		if s.NIFChecksPerHour != 0 {
			w.raw(fmt.Sprintf("per_hour = %d\n", s.NIFChecksPerHour))
		}
		if s.NIFChecksPerDay != 0 {
			w.raw(fmt.Sprintf("per_day = %d\n", s.NIFChecksPerDay))
		}
	}
	tpmKey := s.KeyStorage != "" && s.KeyStorage != KeyStorageCredential
	humanApproval := s.Approval != "" && s.Approval != ApprovalAgent
	if tpmKey || humanApproval || s.KeyAuthFile != "" || s.KeySealed != "" {
		w.table("key")
		if tpmKey {
			w.str("storage", s.KeyStorage)
		}
		w.optStr("sealed", s.KeySealed)
		if humanApproval {
			w.str("approval", s.Approval)
		}
		w.optStr("auth_file", s.KeyAuthFile)
	}
	for _, r := range s.Remote {
		w.blank()
		w.raw("[[callers.remote]]\n")
		w.str("name", r.Name)
		w.str("fingerprint", r.Fingerprint)
		w.str("approved", r.Approved)
	}
	if w.err != nil {
		return nil, w.err
	}
	return w.buf.Bytes(), nil
}

// Edit reads the file at path, lets change modify its settings, checks the
// result with Parse and replaces the file atomically with the same mode and
// owner. A refused change leaves the file as it was. Comments are not kept:
// the file is written again in the layout of Render.
func Edit(path string, lookup LookupUser, change func(*Settings) error) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	s, err := ReadSettings(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := change(&s); err != nil {
		return err
	}
	out, err := s.Render()
	if err != nil {
		return err
	}
	if _, err := Parse(out, lookup); err != nil {
		return fmt.Errorf("%s: with the change: %w", path, err)
	}
	return replaceFile(path, info, out)
}

type tomlWriter struct {
	buf bytes.Buffer
	err error
}

func (w *tomlWriter) raw(s string) { w.buf.WriteString(s) }
func (w *tomlWriter) blank()       { w.buf.WriteByte('\n') }

func (w *tomlWriter) table(name string) {
	w.blank()
	w.raw("[" + name + "]\n")
}

func (w *tomlWriter) str(key, value string) {
	w.raw(key + " = " + w.quote(value) + "\n")
}

func (w *tomlWriter) optStr(key, value string) {
	if value != "" {
		w.str(key, value)
	}
}

func (w *tomlWriter) list(key string, values []string) {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = w.quote(v)
	}
	w.raw(key + " = [" + strings.Join(quoted, ", ") + "]\n")
}

func (w *tomlWriter) quote(v string) string {
	for _, r := range v {
		if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
			if w.err == nil {
				w.err = fmt.Errorf("config: value %q: quotes, backslashes and control characters are not allowed", v)
			}
			return `""`
		}
	}
	return `"` + v + `"`
}
