// Command contract-preprod runs the read-only contract check: seven
// Consulta, Autorizados, ConsultaExt and VNifV2 calls with the FNMT test
// certificates. With
// --fake-manifest it runs against the fake AEAT. Without it, it calls AEAT
// pre-production, and only when AEAT_CONTRACT_PREPROD=yes is set. Run it
// against pre-production only by hand.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/uesteibar/aeat-cli/internal/contract"
)

const (
	exitOK      = 0
	exitFailed  = 1
	exitUsage   = 2
	exitRefused = 3
)

// preprodPause spaces the requests to pre-production.
const preprodPause = time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("contract-preprod", flag.ContinueOnError)
	fs.SetOutput(stderr)
	vectors := fs.String("vectors", ".dev/vectors", "directory of the FNMT test certificates (just vectors)")
	manifest := fs.String("fake-manifest", "", "run against the fake AEAT of this manifest instead of pre-production")
	censusName := fs.String("census-name", "", "census name of the RSA test certificate holder for ConsultaExt (default: the name in the certificate)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return exitUsage
	}

	now := time.Now()
	var (
		target *contract.Target
		opts   = contract.Options{Now: now, CensusName: *censusName}
		err    error
	)
	if *manifest != "" {
		fmt.Fprintln(stdout, "contract: target fake AEAT")
		target, err = contract.FromManifest(*manifest, now)
	} else {
		if getenv(contract.EnvVar) != contract.EnvYes {
			fmt.Fprintf(stderr, "contract: refusing to call AEAT pre-production: set %s=%s to run it, or pass --fake-manifest\n", contract.EnvVar, contract.EnvYes)
			return exitRefused
		}
		fmt.Fprintln(stdout, "contract: target AEAT pre-production (Consulta, Autorizados, ConsultaExt and VNifV2 only)")
		target, err = contract.FromVectors(*vectors, now)
		opts.Pause = preprodPause
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailed
	}
	results, err := contract.Run(ctx, target, opts, stdout)
	if err != nil {
		if !errors.Is(err, contract.ErrFailed) {
			fmt.Fprintln(stderr, err)
		}
		fmt.Fprintf(stdout, "contract: %d of %d checks ran; FAILED\n", len(results), len(contract.Checks))
		return exitFailed
	}
	fmt.Fprintf(stdout, "contract: %d checks passed\n", len(results))
	return exitOK
}
