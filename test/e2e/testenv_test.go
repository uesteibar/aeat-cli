//go:build e2e

package e2e

import "github.com/uesteibar/aeat-cli/internal/aeat"

// The tests drive the fake AEAT in the dev environment.
func init() { aeat.AllowTestEnvironments() }
