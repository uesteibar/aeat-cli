package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestCheckSum(t *testing.T) {
	bin := []byte("binary")
	sum := sha256.Sum256(bin)
	list := []byte(hex.EncodeToString(sum[:]) + "  aeat_linux_amd64\n" + strings.Repeat("0", 64) + " *aeat_linux_arm64\n")
	if err := CheckSum(list, "aeat_linux_amd64", bytes.NewReader(bin)); err != nil {
		t.Fatal(err)
	}
	if err := CheckSum(list, "aeat_linux_amd64", bytes.NewReader([]byte("other"))); !errors.Is(err, ErrHashMismatch) {
		t.Errorf("other binary: %v", err)
	}
	if err := CheckSum(list, "aeat_linux_arm64", bytes.NewReader(bin)); !errors.Is(err, ErrHashMismatch) {
		t.Errorf("binary mode line: %v", err)
	}
	if err := CheckSum(list, "aeat_linux_riscv64", bytes.NewReader(bin)); !errors.Is(err, ErrNotListed) {
		t.Errorf("missing: %v", err)
	}
	if err := CheckSum([]byte("zz  aeat_linux_amd64\n"), "aeat_linux_amd64", bytes.NewReader(bin)); !errors.Is(err, ErrNotListed) {
		t.Errorf("bad line: %v", err)
	}
}
