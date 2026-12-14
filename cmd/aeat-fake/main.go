// Command aeat-fake runs the fake AEAT in the foreground for development and
// end-to-end tests. It creates a fresh test PKI in --dir, listens on free
// loopback ports and writes manifest.json there. The manifest goes away when
// the fake stops.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakerelease"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2

	releaseMode = "release"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == releaseMode {
		return runRelease(ctx, args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("aeat-fake", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory for the test PKI and the manifest (required)")
	scenario := fs.String("scenario", "", "JSON scenario file (default: the embedded one)")
	serviceAddr := fs.String("service-addr", fakeaeat.LoopbackAddr, "loopback address of the mutual TLS services")
	controlAddr := fs.String("control-addr", fakeaeat.LoopbackAddr, "loopback address of the control endpoint")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *dir == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "aeat-fake: usage: aeat-fake --dir DIR [--scenario FILE]")
		return exitUsage
	}
	if err := serve(ctx, *dir, *scenario, *serviceAddr, *controlAddr, stdout); err != nil {
		fmt.Fprintln(stderr, "aeat-fake:", err)
		return exitError
	}
	return exitOK
}

// runRelease is the fake release server of the system scenarios:
// aeat-fake release --dir DIR --hook FILE. It serves DIR/<tag>/<asset>
// and writes FILE (update.HookFile in a container), which only an aeat
// built with the aeattesthook tag reads.
func runRelease(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aeat-fake "+releaseMode, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "folder of the releases: DIR/<tag>/<asset> (required)")
	hook := fs.String("hook", "", "file to write the address and CA of the server to (required)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *dir == "" || *hook == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "aeat-fake: usage: aeat-fake release --dir DIR --hook FILE")
		return exitUsage
	}
	err := fakerelease.Serve(ctx, *dir, *hook, func(s *fakerelease.Server) {
		fmt.Fprintf(stdout, "aeat-fake: releases %s\n", s.API)
	})
	if err != nil {
		fmt.Fprintln(stderr, "aeat-fake:", err)
		return exitError
	}
	return exitOK
}

func serve(ctx context.Context, dir, scenarioPath, serviceAddr, controlAddr string, stdout io.Writer) error {
	sc := fakeaeat.Default()
	if scenarioPath != "" {
		b, err := os.ReadFile(scenarioPath)
		if err != nil {
			return err
		}
		if sc, err = fakeaeat.ParseScenario(b); err != nil {
			return err
		}
	}
	kit, err := fakeaeat.NewKit(dir, time.Now())
	if err != nil {
		return err
	}
	s, err := fakeaeat.Start(fakeaeat.Options{
		PKI:         kit.PKI,
		Revoked:     kit.Revoked(),
		Scenario:    sc,
		ServiceAddr: serviceAddr,
		ControlAddr: controlAddr,
		OnCall: func(c fakeaeat.Call) {
			fmt.Fprintf(stdout, "call %s %s holder=%s nif=%s id=%s result=%s\n", c.Time.Format(time.RFC3339), c.Operation, c.HolderNIF, c.NIF, c.Identifier, c.Result)
		},
	})
	if err != nil {
		return err
	}
	defer s.Close()
	if err := kit.WriteManifest(s); err != nil {
		return err
	}
	defer os.Remove(kit.ManifestPath())

	fmt.Fprintf(stdout, "aeat-fake: services %s\n", s.URL())
	fmt.Fprintf(stdout, "aeat-fake: control  %s\n", s.ControlURL())
	fmt.Fprintf(stdout, "aeat-fake: manifest %s\n", kit.ManifestPath())
	fmt.Fprintf(stdout, "aeat-fake: clock    %s (Ctrl-C to stop)\n", s.Now().Format(time.RFC3339))
	<-ctx.Done()
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
