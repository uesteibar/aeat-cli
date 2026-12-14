package p12

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509/pkix"
	"encoding/asn1"
	"hash"
	"unicode/utf16"
)

// The MAC of a PKCS#12 file covers the bytes of its AuthenticatedSafe. When
// toDER changes those bytes, the MAC must be checked on the original bytes
// and computed again on the new ones. This file implements the PKCS#12 MAC
// of RFC 7292, appendix B, for the digests the parser also supports.

type macData struct {
	Mac struct {
		Algorithm pkix.AlgorithmIdentifier
		Digest    []byte
	}
	MacSalt    []byte
	Iterations int `asn1:"optional,default:1"`
}

type macHash struct {
	new  func() hash.Hash
	u, v int
}

var macHashes = []struct {
	oid asn1.ObjectIdentifier
	h   macHash
}{
	{asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}, macHash{sha1.New, 20, 64}},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}, macHash{sha256.New, 32, 64}},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}, macHash{sha512.New, 64, 128}},
}

func lookupMacHash(oid asn1.ObjectIdentifier) (macHash, bool) {
	for _, m := range macHashes {
		if m.oid.Equal(oid) {
			return m.h, true
		}
	}
	return macHash{}, false
}

// maxMacIterations bounds the work an input file can ask for. Tools write
// 2048 or fewer; a BER file costs three runs of it.
const maxMacIterations = 1_000_000

// computeMAC returns the HMAC of message under the PKCS#12 MAC key.
func computeMAC(h macHash, salt, password []byte, iterations int, message []byte) []byte {
	key := pkcs12KDF(h, salt, password, iterations, 3, h.u)
	m := hmac.New(h.new, key)
	m.Write(message)
	clear(key)
	return m.Sum(nil)
}

// bmpPassword encodes a password as PKCS#12 wants it: UTF-16 big endian
// with two zero bytes at the end. The caller clears the result.
func bmpPassword(password []byte) []byte {
	runes := []rune(string(password))
	units := utf16.Encode(runes)
	clear(runes)
	out := make([]byte, 0, 2*len(units)+2)
	for _, u := range units {
		out = append(out, byte(u>>8), byte(u))
	}
	clear(units)
	return append(out, 0, 0)
}

// pkcs12KDF is the key derivation of RFC 7292, appendix B.2.
func pkcs12KDF(h macHash, salt, password []byte, iterations int, id byte, size int) []byte {
	u, v := h.u, h.v
	d := make([]byte, v)
	for i := range d {
		d[i] = id
	}
	s := fill(salt, v)
	p := fill(password, v)
	in := append(s, p...)
	defer clear(in)
	defer clear(p)
	c := (size + u - 1) / u
	out := make([]byte, 0, c*u)
	hh := h.new()
	for i := 0; i < c; i++ {
		hh.Reset()
		hh.Write(d)
		hh.Write(in)
		a := hh.Sum(nil)
		for j := 1; j < iterations; j++ {
			hh.Reset()
			hh.Write(a)
			a = hh.Sum(a[:0])
		}
		out = append(out, a...)
		if i == c-1 {
			break
		}
		b := fill(a, v)
		for k := 0; k+v <= len(in); k += v {
			block := in[k : k+v]
			carry := 1
			for x := v - 1; x >= 0; x-- {
				sum := int(block[x]) + int(b[x]) + carry
				block[x] = byte(sum)
				carry = sum >> 8
			}
		}
	}
	return out[:size]
}

// fill repeats p to the smallest multiple of v that holds it.
func fill(p []byte, v int) []byte {
	if len(p) == 0 {
		return nil
	}
	n := v * ((len(p) + v - 1) / v)
	out := make([]byte, n)
	for i := range out {
		out[i] = p[i%len(p)]
	}
	return out
}
