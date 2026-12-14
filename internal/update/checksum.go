package update

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SumsFile lists the SHA-256 of each release binary.
const SumsFile = "SHA256SUMS"

var (
	ErrNotListed    = errors.New("SHA256SUMS does not list the binary")
	ErrHashMismatch = errors.New("the binary does not match SHA256SUMS")
)

// CheckSum checks the binary named name against the list SHA256SUMS.
func CheckSum(sums []byte, name string, file io.Reader) error {
	want, ok := sumOf(sums, name)
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotListed, name)
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return fmt.Errorf("%w: %s", ErrHashMismatch, name)
	}
	return nil
}

// sumOf reads the line of name in sha256sum format: hash, space, then the
// name or *name.
func sumOf(sums []byte, name string) ([]byte, bool) {
	s := bufio.NewScanner(bytes.NewReader(sums))
	for s.Scan() {
		hash, file, ok := strings.Cut(s.Text(), " ")
		if !ok || strings.TrimPrefix(strings.TrimPrefix(file, " "), "*") != name {
			continue
		}
		b, err := hex.DecodeString(hash)
		if err != nil || len(b) != sha256.Size {
			return nil, false
		}
		return b, true
	}
	return nil, false
}
