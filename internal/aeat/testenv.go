package aeat

// testEnvironments is on only in a test binary: a _test.go file turns it
// on through AllowTestEnvironments. A release binary never calls it.
var testEnvironments bool

// AllowTestEnvironments lets a test binary use the dev environment and a
// test target without the aeattesthook tag. Only _test.go files call it.
func AllowTestEnvironments() { testEnvironments = true }

// TestEnvironments reports whether this binary may use the dev environment
// and a test target: a build with the aeattesthook tag, or a test binary.
func TestEnvironments() bool { return hookBuild || testEnvironments }
