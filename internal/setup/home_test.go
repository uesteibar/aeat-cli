package setup

import (
	"context"
	"errors"
	"os/user"
	"path/filepath"
	"testing"
)

func TestATypedHomePathIsTheHomeOfWhoRanSetup(t *testing.T) {
	e := installed(t)
	o := e.renewal()
	e.m.home = filepath.Dir(e.cert)
	e.ui.answers[QuestionCertPath] = []Answer{{Text: "~/" + certName}}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if e.certKept() {
		t.Fatal("the .p12 under the home was not the one read and deleted")
	}
}

func TestInvoker(t *testing.T) {
	lookup := func(name string) (*user.User, error) {
		if name != userBob {
			return nil, user.UnknownUserError(name)
		}
		return &user.User{Username: name}, nil
	}
	current := func() (*user.User, error) { return &user.User{Username: "root"}, nil }

	for _, tc := range []struct {
		name, sudoUser, want string
	}{
		{"under sudo, who ran it", userBob, userBob},
		{"without sudo, the current user", "", "root"},
	} {
		got, err := invoker(tc.sudoUser, lookup, current)
		if err != nil || got.Username != tc.want {
			t.Errorf("%s: %+v, %v; want %q", tc.name, got, err, tc.want)
		}
	}

	// Under sudo, a user that cannot be looked up never becomes root.
	got, err := invoker("ghost", lookup, current)
	var unknown user.UnknownUserError
	if got != nil || !errors.As(err, &unknown) {
		t.Errorf("unknown SUDO_USER: %+v, %v", got, err)
	}
}
