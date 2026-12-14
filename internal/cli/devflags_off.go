//go:build !aeattesthook

package cli

// devHooks is false in every release build: the --dev-* flags are unknown.
const devHooks = false
