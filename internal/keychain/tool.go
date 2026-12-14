package keychain

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Operations of a Request.
const (
	OpCreate = "create" // make the keychain, import the key and the leaf
	OpCheck  = "check"  // unlock and sign once: this binary may use the key
	OpAllow  = "allow"  // the access list becomes exactly Apps
	OpApps   = "apps"   // list the access list
	OpPasswd = "passwd" // change the password
)

// Kinds of a Response that failed. Not error codes of the CLI: they stay
// between setup and its child.
const (
	FailWrongPassword = "wrong_password"
	FailNotAuthorized = "not_authorized"
	FailUnsupported   = "unsupported"
	FailOther         = "failed"
)

// Command is the hidden command line of the child that runs a Request, as
// the broker user: aeat broker keychain.
var Command = []string{"broker", "keychain"}

// maxRequest bounds a Request: a key, a certificate and a few paths.
const maxRequest = 1 << 20

// Serve runs the Request on in and writes its Response on out. The exit
// code is 0 for a success.
func Serve(in io.Reader, out io.Writer) int {
	var req Request
	r := failure(json.NewDecoder(io.LimitReader(in, maxRequest)).Decode(&req))
	if r.Code == "" {
		r = Do(req)
	}
	if err := json.NewEncoder(out).Encode(r); err != nil || r.Code != "" {
		return 1
	}
	return 0
}

// Request is one change of the keychain, sent on standard input to
// aeat broker keychain, which runs as the broker user. Secrets travel
// only here, never on a command line.
type Request struct {
	Op  string `json:"op"`
	Dir string `json:"dir"` // the state directory
	// Password of the keychain. Empty: the password file of the state
	// directory (an agent broker).
	Password    []byte   `json:"password,omitempty"`
	NewPassword []byte   `json:"new_password,omitempty"` // passwd
	Key         []byte   `json:"key,omitempty"`          // create: PKCS #1 PEM of an RSA key
	Certificate []byte   `json:"certificate,omitempty"`  // create: DER of the leaf
	Apps        []string `json:"apps,omitempty"`         // create, allow: the binaries that may sign
}

// Response is the answer of aeat broker keychain, on standard output.
type Response struct {
	Code  string   `json:"code,omitempty"`
	Error string   `json:"error,omitempty"`
	Apps  []string `json:"apps,omitempty"`
}

// Err is the error of a Response, or nil.
func (r Response) Err() error {
	switch r.Code {
	case "":
		return nil
	case FailWrongPassword:
		return ErrWrongPassword
	case FailNotAuthorized:
		return ErrNotAuthorized
	case FailUnsupported:
		return ErrUnsupported
	}
	return fmt.Errorf("keychain: %s", r.Error)
}

// failure is the Response of err; nil is a success.
func failure(err error) Response {
	if err == nil {
		return Response{}
	}
	code := FailOther
	switch {
	case errors.Is(err, ErrWrongPassword):
		code = FailWrongPassword
	case errors.Is(err, ErrNotAuthorized):
		code = FailNotAuthorized
	case errors.Is(err, ErrUnsupported):
		code = FailUnsupported
	}
	return Response{Code: code, Error: err.Error()}
}

// Do runs req in this process: the side of aeat broker keychain.
func Do(req Request) Response {
	defer clear(req.Password)
	defer clear(req.NewPassword)
	defer clear(req.Key)
	if !filepath.IsAbs(req.Dir) {
		return failure(fmt.Errorf("keychain: the state directory must be absolute: %q", req.Dir))
	}
	if req.Op == OpCreate {
		return failure(create(req))
	}
	k, err := Open(Path(req.Dir))
	if err != nil {
		return failure(err)
	}
	defer k.Close()
	// Lock first: see OpenSigner. ChangePassword then checks old, too: an
	// unlocked keychain takes a new password without it. Lock again after,
	// to leave nothing open in the session of the person.
	if err := k.Lock(); err != nil {
		return failure(err)
	}
	defer k.Lock()
	if req.Op == OpPasswd {
		return failure(k.ChangePassword(req.Password, req.NewPassword))
	}
	pw := req.Password
	if len(pw) == 0 {
		if pw, err = ReadPassword(req.Dir); err != nil {
			return failure(err)
		}
		defer clear(pw)
	}
	if err := k.Unlock(pw); err != nil {
		return failure(err)
	}
	switch req.Op {
	case OpCheck:
		return failure(check(k))
	case OpAllow:
		if len(req.Apps) == 0 {
			return failure(errors.New("keychain: allow needs at least one binary"))
		}
		if err := k.Allow(req.Apps); err != nil {
			return failure(err)
		}
		// Each update changes the access list: a keychain made by an older
		// version gets the lock settings of Create here.
		return failure(k.autoLock())
	case OpApps:
		apps, err := k.Apps()
		if err != nil {
			return failure(err)
		}
		return Response{Apps: apps}
	}
	return failure(fmt.Errorf("keychain: unknown operation %q", req.Op))
}

func create(req Request) error {
	if len(req.Password) == 0 || len(req.Key) == 0 || len(req.Certificate) == 0 || len(req.Apps) == 0 {
		return errors.New("keychain: create needs the password, the key, the certificate and the binaries")
	}
	k, err := Create(Path(req.Dir), req.Password)
	if err != nil {
		return err
	}
	defer k.Close()
	defer k.Lock()
	if err := k.ImportKey(req.Key, req.Apps); err != nil {
		return err
	}
	if err := k.AddCertificate(req.Certificate); err != nil {
		return err
	}
	return check(k)
}

// check signs a digest with the key of the unlocked keychain k and
// verifies the signature with the public key of the leaf.
func check(k *Keychain) error {
	id, err := k.identity()
	if err != nil {
		return err
	}
	defer id.close()
	digest := sha256.Sum256([]byte("aeat keychain check"))
	sig, err := id.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		return err
	}
	pub, ok := id.Public().(*rsa.PublicKey)
	if !ok {
		return errors.New("keychain: the key is not RSA")
	}
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
}

// ReadPassword reads the password file of the state directory dir.
func ReadPassword(dir string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(dir, PasswordFile))
	if err != nil {
		return nil, fmt.Errorf("keychain: password: %w", err)
	}
	return []byte(strings.TrimSpace(string(b))), nil
}
