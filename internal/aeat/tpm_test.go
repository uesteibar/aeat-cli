package aeat

import (
	"context"
	"crypto/tls"
	"net/http"
	"sync"
	"testing"

	tpmtransport "github.com/google/go-tpm/tpm2/transport"
	"github.com/google/go-tpm/tpm2/transport/simulator"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

type noClose struct{ tpmtransport.TPM }

func (noClose) Close() error { return nil }

var (
	simOnce sync.Once
	simTPM  tpmtransport.TPMCloser
	simErr  error
)

// tpmSigner imports the key of the test client into the simulator.
func tpmSigner(t *testing.T, key testpki.KeyType, auth []byte) *tpmkey.Signer {
	t.Helper()
	testPKI(t)
	simOnce.Do(func() { simTPM, simErr = simulator.OpenSimulator() })
	if simErr != nil {
		t.Fatal(simErr)
	}
	blob, err := tpmkey.Import(simTPM, clients[key].Key, auth)
	if err != nil {
		t.Fatal(err)
	}
	s, err := tpmkey.NewSigner(func() (tpmtransport.TPMCloser, error) { return noClose{simTPM}, nil }, blob, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func consulta(ctx context.Context, cl *Client) error {
	from, _ := soap.ParseDate("01-01-2026")
	to, _ := soap.ParseDate("31-01-2026")
	_, err := cl.Consulta(ctx, soap.ConsultaRequest{NIF: holderNIF, TipoEnvio: soap.TipoNotificacion, Estado: soap.EstadoPendiente, From: from, To: to})
	return err
}

// The key in the TPM signs the handshake with the auth value of the call;
// an RSA key does it in TLS 1.2 with PKCS #1 v1.5, an EC key in TLS 1.3.
func TestTPMKeySignsTheHandshakeWithTheAuthOfTheCall(t *testing.T) {
	for key, version := range map[testpki.KeyType]uint16{testpki.RSA: tls.VersionTLS12, testpki.ECDSA: tls.VersionTLS13} {
		t.Run(string(key), func(t *testing.T) {
			auth, err := tpmkey.RandomAuth()
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var holder string
			var seen uint16
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				holder, seen = holderOf(r), r.TLS.Version
				mu.Unlock()
				w.Write(soap.EncodeConsultaResponse(soap.ConsultaResponse{Code: soap.CodeOK}))
			})
			cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(),
				Chain: clients[key].Chain(), Signer: tpmSigner(t, key, auth), PerCallKey: true})
			if err != nil {
				t.Fatal(err)
			}

			if err := consulta(tpmkey.WithAuth(context.Background(), auth), cl); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			if holder != holderNIF || seen != version {
				t.Fatalf("holder %q, TLS %x; want TLS %x", holder, seen, version)
			}
			mu.Unlock()

			// The connection of the first call does not serve the next.
			if err := consulta(context.Background(), cl); err == nil {
				t.Fatal("a call without the auth value went through")
			}
			if err := consulta(tpmkey.WithAuth(context.Background(), []byte("wrong-wrong-wrong-wrong-wrong-wr")), cl); err == nil {
				t.Fatal("a call with a wrong auth value went through")
			}
		})
	}
}
