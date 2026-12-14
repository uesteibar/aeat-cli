// Command aeat is the single binary of aeat-cli: the CLI, and the broker
// with aeat broker run. internal/cli holds the commands.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/cli"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	// The keychain child of setup and update (macOS): not a command for
	// people, so not in the command table or its help.
	if slices.Equal(args, keychain.Command) {
		return keychain.Serve(os.Stdin, stdout)
	}
	return cli.Run(ctx, cli.Env{Args: args, Getenv: getenv, Stdout: stdout, Stderr: stderr, Version: version,
		Update: update.Local(version, getenv)})
}
