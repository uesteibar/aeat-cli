//go:build e2e

// Package e2e builds cmd/aeat-fake, starts it as a separate process, and
// drives it with the internal/aeat client through the files of its
// manifest. Run it with: go test -tags e2e ./test/e2e
package e2e

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const startTimeout = 60 * time.Second

// Fictitious data of the embedded scenario.
const (
	nifRSA         = "00000001R"
	nifECDSA       = "00000002W"
	pendingRecent  = "0000000000001"
	scenarioFrom   = "02-09-2026"
	scenarioTo     = "01-12-2026"
	itemsOfRSA     = 5
	itemsOfECDSA   = 2
	documentMarker = "DOCUMENTO DE PRUEBA"
)

type fake struct {
	manifest *fakeaeat.Manifest
	path     string
	cmd      *exec.Cmd
	pool     *x509.CertPool
}

func goTool() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

func startFake(t *testing.T) *fake {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "aeat-fake")
	build := exec.Command(goTool(), "build", "-o", bin, "../../cmd/aeat-fake")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build aeat-fake: %v\n%s", err, out)
	}
	dir := t.TempDir()
	var logs bytes.Buffer
	cmd := exec.Command(bin, "--dir", dir)
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f := &fake{cmd: cmd, path: filepath.Join(dir, fakeaeat.ManifestFile)}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Logf("aeat-fake output:\n%s", logs.String())
		}
	})
	deadline := time.Now().Add(startTimeout)
	for {
		m, err := fakeaeat.ReadManifest(f.path)
		if err == nil {
			f.manifest = m
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("aeat-fake wrote no manifest: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	caPEM, err := os.ReadFile(f.manifest.CA)
	if err != nil {
		t.Fatal(err)
	}
	f.pool = x509.NewCertPool()
	f.pool.AppendCertsFromPEM(caPEM)
	return f
}

// client loads the named .p12 of the manifest, as of now.
func (f *fake) client(t *testing.T, name string, now time.Time) *aeat.Client {
	t.Helper()
	c, ok := f.manifest.Clients[name]
	if !ok {
		t.Fatalf("no %s client in the manifest", name)
	}
	data, err := os.ReadFile(c.P12)
	if err != nil {
		t.Fatal(err)
	}
	id, err := p12.Load(data, []byte(f.manifest.Password), now)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	cl, err := aeat.New(aeat.Config{Environment: aeat.Dev, Endpoint: f.manifest.ServiceURL, RootCAs: f.pool, Chain: id.Chain, Signer: id.Signer})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func (f *fake) calls(t *testing.T) []fakeaeat.Call {
	t.Helper()
	resp, err := http.Get(f.manifest.ControlURL + "/calls")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var calls []fakeaeat.Call
	if err := json.NewDecoder(resp.Body).Decode(&calls); err != nil {
		t.Fatal(err)
	}
	return calls
}

func consulta(t *testing.T, n string) soap.ConsultaRequest {
	from, err := soap.ParseDate(scenarioFrom)
	if err != nil {
		t.Fatal(err)
	}
	to, err := soap.ParseDate(scenarioTo)
	if err != nil {
		t.Fatal(err)
	}
	return soap.ConsultaRequest{NIF: n, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: from, To: to}
}

func TestFakeEndToEnd(t *testing.T) {
	f := startFake(t)
	ctx := context.Background()
	now := time.Now()

	// A slice, not a map: the call log test below checks the order of these
	// calls, and Go randomizes the order of a map.
	t.Run("consulta with RSA and ECDSA", func(t *testing.T) {
		for _, want := range []struct {
			name  string
			nif   string
			items int
		}{{fakeaeat.ClientRSA, nifRSA, itemsOfRSA}, {fakeaeat.ClientECDSA, nifECDSA, itemsOfECDSA}} {
			resp, err := f.client(t, want.name, now).Consulta(ctx, consulta(t, want.nif))
			if err != nil || len(resp.Envios) != want.items {
				t.Fatalf("%s: %d items, %v", want.name, len(resp.Envios), err)
			}
		}
	})

	t.Run("acceso C returns the documents", func(t *testing.T) {
		resp, err := f.client(t, fakeaeat.ClientRSA, now).Acceso(ctx, soap.AccesoRequest{NumeroCertificado: pendingRecent, Operacion: soap.Comparecer})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(resp.DocumentoPDF, []byte(documentMarker)) || !bytes.Contains(resp.CertificacionPDF, []byte(documentMarker)) {
			t.Fatal("no test documents")
		}
		_, err = f.client(t, fakeaeat.ClientRSA, now).Acceso(ctx, soap.AccesoRequest{NumeroCertificado: pendingRecent, Operacion: soap.Comparecer})
		if soap.StableCode(err) != "acceso_already_accessed" {
			t.Fatalf("second C: %v", err)
		}
	})

	t.Run("revoked certificate gets the 401 fault", func(t *testing.T) {
		_, err := f.client(t, fakeaeat.ClientRevoked, now).Consulta(ctx, consulta(t, nifRSA))
		var fault *soap.Fault
		if !errors.As(err, &fault) || fault.HTTPStatus() != http.StatusUnauthorized || soap.StableCode(err) != soap.CodeCertificateRevoked {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("expired certificate fails in the handshake", func(t *testing.T) {
		data, _ := os.ReadFile(f.manifest.Clients[fakeaeat.ClientExpired].P12)
		if _, err := p12.Load(data, []byte(f.manifest.Password), now); !errors.Is(err, p12.ErrExpired) {
			t.Fatalf("load today: %v", err)
		}
		// Loaded as of two days ago, it reaches the TLS handshake.
		_, err := f.client(t, fakeaeat.ClientExpired, now.Add(-36*time.Hour)).Consulta(ctx, consulta(t, nifRSA))
		if soap.StableCode(err) != aeat.CodeNetwork {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("call log", func(t *testing.T) {
		var lines []string
		for _, c := range f.calls(t) {
			lines = append(lines, string(c.Operation)+" "+c.HolderNIF+" "+c.Result)
			if strings.Contains(c.HolderNIF+c.NIF, nifRSA) || strings.Contains(c.HolderNIF+c.NIF, nifECDSA) {
				t.Fatal("full NIF in the call log")
			}
		}
		want := "consulta •••••001R 00|consulta •••••002W 00|acceso •••••001R 00|acceso •••••001R 03|consulta •••••001R revoked"
		if got := strings.Join(lines, "|"); got != want {
			t.Fatalf("calls:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("non-loopback dev endpoint is refused", func(t *testing.T) {
		c := f.manifest.Clients[fakeaeat.ClientRSA]
		data, _ := os.ReadFile(c.P12)
		id, err := p12.Load(data, []byte(f.manifest.Password), now)
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []string{"https://192.0.2.1:443", "https://example.com", "http://127.0.0.1:1"} {
			_, err := aeat.New(aeat.Config{Environment: aeat.Dev, Endpoint: endpoint, RootCAs: f.pool, Chain: id.Chain, Signer: id.Signer})
			if !errors.Is(err, aeat.ErrConfig) {
				t.Errorf("%s: %v", endpoint, err)
			}
		}
	})

	t.Run("stops on SIGINT and removes its manifest", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("no SIGINT on Windows")
		}
		if err := f.cmd.Process.Signal(syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if err := f.cmd.Wait(); err != nil {
			t.Fatalf("exit: %v", err)
		}
		if _, err := os.Stat(f.path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("manifest: %v", err)
		}
	})
}
