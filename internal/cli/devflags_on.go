//go:build aeattesthook

package cli

// devHooks is true only in builds tagged with aeattesthook: the --dev-*
// flags of setup point it at the fake AEAT of the system tests.
const devHooks = true
