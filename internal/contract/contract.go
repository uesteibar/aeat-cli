// Package contract is the read-only contract check against AEAT
// pre-production: a few Consulta, Autorizados, ConsultaExt and VNifV2
// calls with the public FNMT test certificates, to see that the real
// service still matches what internal/soap expects. It uses
// aeat.ReadOnlyClient, which has no Acceso and no receipt.
// Tests run it against the fake only.
package contract

import (
	"bufio"
	"cmp"
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// EnvVar must be EnvYes before the check may call pre-production.
const (
	EnvVar = "AEAT_CONTRACT_PREPROD"
	EnvYes = "yes"
)

// Role is the part a certificate plays in the check.
type Role string

const (
	RoleRSA     Role = "rsa"
	RoleECC     Role = "ecc"
	RoleRevoked Role = "revoked-rsa"
)

// Check is one request of the contract check.
type Check struct {
	Name        string
	Role        Role
	Operation   soap.Service
	WantRevoked bool // the answer must be the 401 revoked fault
	WantOff     bool // the answer must be the 404 fault of a service that is off in pre-production
}

// Checks are the requests, in order: seven in all.
var Checks = []Check{
	{Name: "consulta-rsa", Role: RoleRSA, Operation: soap.ServiceConsulta},
	{Name: "consulta-ecc", Role: RoleECC, Operation: soap.ServiceConsulta},
	{Name: "autorizados-rsa", Role: RoleRSA, Operation: soap.ServiceAutorizados},
	{Name: "consulta-revoked-rsa", Role: RoleRevoked, Operation: soap.ServiceConsulta, WantRevoked: true},
	{Name: "autorizados-ecc", Role: RoleECC, Operation: soap.ServiceAutorizados},
	{Name: "consulta-ext-rsa", Role: RoleRSA, Operation: soap.ServiceConsultaExt},
	{Name: "vnif-rsa", Role: RoleRSA, Operation: soap.ServiceVNif, WantOff: true},
}

// The filings that the ConsultaExt check asks for.
const (
	declarationsModel = "100"
	declarationsYear  = "2025"
)

// offStatus is the status in the fault of a service that is off in
// pre-production.
const offStatus = 404

// Identity is a loaded certificate. The NIF stays in memory only.
type Identity struct {
	MaskedNIF  string
	KeyType    string
	chain      []*x509.Certificate
	signer     crypto.Signer
	nif        string
	censusName string // the name of the certificate, or of the fake census
}

// Target is where the check runs, with the identity of each role.
type Target struct {
	Environment aeat.Environment
	Endpoint    string         // dev only
	RootCAs     *x509.CertPool // dev only
	Identities  map[Role]Identity
}

func (t *Target) client(id Identity) (*aeat.ReadOnlyClient, error) {
	return aeat.NewReadOnly(aeat.Config{Environment: t.Environment, Endpoint: t.Endpoint, RootCAs: t.RootCAs, Chain: id.chain, Signer: id.signer})
}

// Options of Run.
type Options struct {
	Now        time.Time
	Pause      time.Duration // between requests, to be gentle with pre-production
	CensusName string        // for ConsultaExt; default the name of the certificate
}

// Result of one check.
type Result struct {
	Check     Check
	MaskedNIF string
	KeyType   string
	Outcome   string // "00", a stable error code, or the error
	Pass      bool
	Duration  time.Duration
}

// ErrFailed means at least one check failed.
var ErrFailed = errors.New("contract: a check failed")

// Run makes the requests of Checks one by one and writes a line for each.
func Run(ctx context.Context, t *Target, o Options, out io.Writer) ([]Result, error) {
	var results []Result
	failed := false
	for i, c := range Checks {
		if i > 0 && o.Pause > 0 {
			select {
			case <-time.After(o.Pause):
			case <-ctx.Done():
				return results, ctx.Err()
			}
		}
		id, ok := t.Identities[c.Role]
		if !ok {
			return results, fmt.Errorf("contract: no certificate for %s", c.Role)
		}
		cl, err := t.client(id)
		if err != nil {
			return results, err
		}
		begin := time.Now()
		switch c.Operation {
		case soap.ServiceConsulta:
			_, err = cl.Consulta(ctx, consultaRequest(id.nif, o.Now))
		case soap.ServiceAutorizados:
			_, err = cl.Autorizados(ctx)
		case soap.ServiceConsultaExt:
			_, err = cl.ConsultaExt(ctx, soap.DeclarationsQuery{NIF: id.nif, Name: cmp.Or(o.CensusName, id.censusName), Model: declarationsModel, Year: declarationsYear})
		case soap.ServiceVNif:
			_, err = cl.VNif(ctx, soap.VNifRequest{NIF: id.nif, Name: id.censusName})
		}
		r := Result{Check: c, MaskedNIF: id.MaskedNIF, KeyType: id.KeyType, Duration: time.Since(begin)}
		r.Outcome, r.Pass = judge(c, err)
		failed = failed || !r.Pass
		results = append(results, r)
		verdict := "PASS"
		if !r.Pass {
			verdict = "FAIL"
		}
		fmt.Fprintf(out, "%s  %-22s %-12s %s  %s  (%s)\n", verdict, c.Name, id.KeyType, id.MaskedNIF, r.Outcome, r.Duration.Round(time.Millisecond))
	}
	if failed {
		return results, ErrFailed
	}
	return results, nil
}

// judge decides a check. A normal call passes when the answer parses and
// its code is one of the documented ones: the check looks at the shape of
// the contract, not at the data of the test accounts.
func judge(c Check, err error) (string, bool) {
	code := soap.StableCode(err)
	if c.WantRevoked {
		if err == nil {
			return soap.CodeOK, false
		}
		return outcome(code, err), code == soap.CodeCertificateRevoked
	}
	if c.WantOff {
		if err == nil {
			return soap.CodeOK, false
		}
		var f *soap.Fault
		return outcome(code, err), errors.As(err, &f) && f.HTTPStatus() == offStatus
	}
	if err == nil {
		return soap.CodeOK, true
	}
	var re *soap.ResponseError
	if errors.As(err, &re) && code != soap.CodeUnknownResponse {
		return re.Code + " " + code, true
	}
	if documentedDeclarationsError(err) {
		return code, true
	}
	return outcome(code, err), false
}

// documentedDeclarationsError reports a ConsultaExt error whose text we
// know. Any other text is a contract gap to record.
func documentedDeclarationsError(err error) bool {
	var de *soap.DeclarationsError
	return errors.As(err, &de) && (de.Code == soap.DeclarationsCensusName || de.Code == soap.DeclarationsModelNotSupported)
}

func outcome(code string, err error) string {
	if code != "" {
		return code
	}
	return err.Error()
}

// consultaRequest asks for every item of n over the longest range that ends
// today in Madrid.
func consultaRequest(n string, now time.Time) soap.ConsultaRequest {
	to := soap.DateOf(now.In(soap.Madrid))
	from := to.AddDays(-soap.MaxRangeDays)
	return soap.ConsultaRequest{NIF: n, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: from, To: to}
}

func identity(data, password []byte, now time.Time) (Identity, error) {
	id, err := p12.Load(data, password, now)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		MaskedNIF:  id.Summary.MaskedNIF,
		KeyType:    id.Summary.KeyType,
		chain:      id.Chain,
		signer:     id.Signer,
		nif:        p12.HolderNIF(id.Leaf()),
		censusName: p12.HolderName(id.Leaf()),
	}, nil
}

// FromManifest points the check at a running fake. The aeat client accepts
// only loopback endpoints in the dev environment.
func FromManifest(path string, now time.Time) (*Target, error) {
	m, err := fakeaeat.ReadManifest(path)
	if err != nil {
		return nil, err
	}
	caPEM, err := os.ReadFile(m.CA)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("contract: no CA in the manifest's CA file")
	}
	t := &Target{Environment: aeat.Dev, Endpoint: m.ServiceURL, RootCAs: pool, Identities: map[Role]Identity{}}
	for role, name := range map[Role]string{RoleRSA: fakeaeat.ClientRSA, RoleECC: fakeaeat.ClientECDSA, RoleRevoked: fakeaeat.ClientRevoked} {
		c, ok := m.Clients[name]
		if !ok {
			return nil, fmt.Errorf("contract: the manifest has no %s client", name)
		}
		data, err := os.ReadFile(c.P12)
		if err != nil {
			return nil, err
		}
		id, err := identity(data, []byte(m.Password), now)
		if err != nil {
			return nil, fmt.Errorf("contract: %s client: %w", name, err)
		}
		// The kit certificates carry a shorter name than the fake census.
		id.censusName = cmp.Or(fakeaeat.Default().CensusName(id.nif), id.censusName)
		t.Identities[role] = id
	}
	return t, nil
}

// Where the FNMT archive keeps the certificates the check uses. The RSA
// folder holds active and revoked certificates of the same fictitious
// person; the ECC folder holds citizen certificates.
const (
	rsaVectorDir     = "Claves RSA/AC FNMT Usuarios/Nuevos/Nuevo Perfil no SMIME"
	rsaActivePrefix  = "ACTIVO_EIDAS_CERTIFICADO_PRUEBAS___"
	rsaRevokedPrefix = "REVOCADO_EIDAS_CERTIFICADO_PRUEBAS___"
	eccVectorDir     = "Claves ECC/Kit Pruebas Certificados de Ciudadano AC Usuarios G2/Ciudadano"
	eccRevokedSuffix = "_revocado"
	p12Ext           = ".p12"
)

type vector struct {
	name string
	id   Identity
}

// FromVectors picks the FNMT test certificates in dir for pre-production:
// the revoked RSA one, the active RSA one of the same person, and an
// active ECDSA citizen one.
func FromVectors(dir string, now time.Time) (*Target, error) {
	rsa, err := loadVectors(filepath.Join(dir, filepath.FromSlash(rsaVectorDir)), now)
	if err != nil {
		return nil, err
	}
	ecc, err := loadVectors(filepath.Join(dir, filepath.FromSlash(eccVectorDir)), now)
	if err != nil {
		return nil, err
	}
	t := &Target{Environment: aeat.Preproduction, Identities: map[Role]Identity{}}
	for _, v := range rsa {
		if strings.HasPrefix(v.name, rsaRevokedPrefix) && strings.HasPrefix(v.id.KeyType, "RSA") {
			t.Identities[RoleRevoked] = v.id
			break
		}
	}
	revoked, ok := t.Identities[RoleRevoked]
	if !ok {
		return nil, errors.New("contract: no revoked RSA test certificate in the vectors")
	}
	for _, v := range rsa {
		if strings.HasPrefix(v.name, rsaActivePrefix) && v.id.nif == revoked.nif {
			t.Identities[RoleRSA] = v.id
			break
		}
	}
	for _, v := range ecc {
		if !strings.Contains(v.name, eccRevokedSuffix) && strings.HasPrefix(v.id.KeyType, "ECDSA") {
			t.Identities[RoleECC] = v.id
			break
		}
	}
	for _, role := range []Role{RoleRSA, RoleECC} {
		if _, ok := t.Identities[role]; !ok {
			return nil, fmt.Errorf("contract: no %s test certificate in the vectors", role)
		}
	}
	return t, nil
}

// loadVectors loads the .p12 files of dir that have a known password and
// are in date, sorted by name.
func loadVectors(dir string, now time.Time) ([]vector, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("contract: vectors: %w (run just vectors)", err)
	}
	var out []vector
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), p12Ext) {
			continue
		}
		password, ok, err := vectorPassword(dir, e.Name())
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		id, err := identity(data, password, now)
		if err != nil {
			continue // out of date or not usable: not a candidate
		}
		out = append(out, vector{e.Name(), id})
	}
	slices.SortFunc(out, func(a, b vector) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// vectorPassword finds the password of file in the password lists of dir:
// the last word of the line that names the file.
func vectorPassword(dir, file string) ([]byte, bool, error) {
	lists, err := filepath.Glob(filepath.Join(dir, "[Pp]assword*.txt"))
	if err != nil {
		return nil, false, err
	}
	for _, list := range lists {
		password, ok, err := findPassword(list, file)
		if err != nil || ok {
			return password, ok, err
		}
	}
	return nil, false, nil
}

func findPassword(list, file string) ([]byte, bool, error) {
	f, err := os.Open(list)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		i := strings.Index(line, file)
		if i < 0 {
			continue
		}
		if words := strings.Fields(line[i+len(file):]); len(words) > 0 {
			return []byte(words[len(words)-1]), true, nil
		}
	}
	return nil, false, s.Err()
}
