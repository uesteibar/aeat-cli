//go:build !aeattesthook

package update

import (
	"errors"
	"time"
)

const hookBuild = false

func hookSource(time.Duration) (*Source, error) {
	return nil, errors.New("not a test-hook build")
}
