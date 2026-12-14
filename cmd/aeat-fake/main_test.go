package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakerelease"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitForManifest(t *testing.T, path string) *fakeaeat.Manifest {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		m, err := fakeaeat.ReadManifest(path)
		if err == nil {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("no manifest: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestFakeRunsFromItsManifest(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr syncBuffer
	done := make(chan int)
	go func() { done <- run(ctx, []string{"--dir", dir}, &stdout, &stderr) }()

	path := filepath.Join(dir, fakeaeat.ManifestFile)
	m := waitForManifest(t, path)
	if len(m.Clients) != 4 || m.Clients[fakeaeat.ClientRSA].MaskedNIF != "•••••001R" {
		t.Fatalf("manifest clients: %+v", m.Clients)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("00000001R")) {
		t.Fatal("the manifest has a full NIF")
	}

	caPEM, err := os.ReadFile(m.CA)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	der, err := os.ReadFile(m.Clients[fakeaeat.ClientECDSA].P12)
	if err != nil {
		t.Fatal(err)
	}
	id, err := p12.Load(der, []byte(m.Password), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cl, err := aeat.New(aeat.Config{Environment: aeat.Dev, Endpoint: m.ServiceURL, RootCAs: pool, Chain: id.Chain, Signer: id.Signer})
	if err != nil {
		t.Fatal(err)
	}
	from, _ := soap.ParseDate("02-09-2026")
	to, _ := soap.ParseDate("01-12-2026")
	resp, err := cl.Consulta(ctx, soap.ConsultaRequest{NIF: "00000002W", TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: from, To: to})
	if err != nil || len(resp.Envios) != 2 {
		t.Fatalf("consulta: %+v %v", resp, err)
	}
	if !strings.Contains(stdout.String(), "call ") || strings.Contains(stdout.String(), "00000002W") {
		t.Fatalf("call log on stdout:\n%s", stdout.String())
	}

	cancel()
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("manifest left behind: %v", err)
	}
}

func TestReleaseModeWritesTheHookUntilItStops(t *testing.T) {
	dir, hook := t.TempDir(), filepath.Join(t.TempDir(), "release.json")
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr syncBuffer
	done := make(chan int)
	go func() { done <- run(ctx, []string{releaseMode, "--dir", dir, "--hook", hook}, &stdout, &stderr) }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		h, err := fakerelease.ReadHook(hook)
		if err == nil && strings.HasPrefix(h.API, "https://127.0.0.1:") && h.CAPEM != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no hook: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for name, args := range map[string][]string{
		"no dir":  {releaseMode, "--hook", hook},
		"no hook": {releaseMode, "--dir", dir},
	} {
		if code := run(context.Background(), args, &stdout, &stderr); code != exitUsage {
			t.Errorf("%s: exit %d", name, code)
		}
	}
}

func TestFakeRefusesBadArguments(t *testing.T) {
	cases := map[string][]string{
		"no dir":              {},
		"public service":      {"--dir", t.TempDir(), "--service-addr", "0.0.0.0:0"},
		"public control":      {"--dir", t.TempDir(), "--control-addr", "192.0.2.1:0"},
		"missing scenario":    {"--dir", t.TempDir(), "--scenario", filepath.Join(t.TempDir(), "none.json")},
		"unexpected argument": {"--dir", t.TempDir(), "extra"},
	}
	for name, args := range cases {
		var stdout, stderr syncBuffer
		if code := run(context.Background(), args, &stdout, &stderr); code == exitOK {
			t.Errorf("%s: exit 0", name)
		}
	}
}
