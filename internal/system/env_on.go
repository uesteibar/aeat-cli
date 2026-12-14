//go:build aeattesthook

package system

import "github.com/uesteibar/aeat-cli/internal/tpmkey"

// passEnv is what a command gets from the caller: in the tests, the
// swtpm that systemd-creds must use.
var passEnv = []string{tpmkey.EnvDevice}
