//go:build !aeattesthook

package system

// passEnv is what a command gets from the caller: nothing in a release
// build.
var passEnv []string
