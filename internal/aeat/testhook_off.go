//go:build !aeattesthook

package aeat

// hookBuild is false in every release build: pre-production goes to its
// real host, and a TestTarget is refused outside a test binary.
const hookBuild = false

func hookTarget() (*TestTarget, error) { return nil, nil }
