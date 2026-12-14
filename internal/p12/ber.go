package p12

import (
	"bytes"
	"encoding/asn1"
	"errors"
	"fmt"
)

// Some PKCS#12 files, among them the FNMT test files, use BER: indefinite
// lengths and octet strings cut into chunks. The PKCS#12 parser reads DER
// only. toDER rewrites the subset of BER that PKCS#12 uses as DER, without
// decrypting anything.

const (
	classUniversal = 0
	classContext   = 2

	tagOctetString = 4
	tagOID         = 6
	tagSequence    = 16
)

// oidData is PKCS#7 id-data: its content is an octet string that holds more
// ASN.1, which may be BER too.
var oidData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}

const maxDepth = 64

type node struct {
	class       int
	constructed bool
	number      int
	content     []byte // primitive only
	children    []*node
}

var errBER = errors.New("p12: not valid BER")

// parseNode reads one element from b and returns it with the rest of b.
func parseNode(b []byte, depth int) (*node, []byte, error) {
	if depth > maxDepth {
		return nil, nil, errBER
	}
	if len(b) < 2 {
		return nil, nil, errBER
	}
	n := &node{class: int(b[0] >> 6), constructed: b[0]&0x20 != 0, number: int(b[0] & 0x1f)}
	i := 1
	if n.number == 0x1f {
		n.number = 0
		for {
			if i >= len(b) || i > 4 {
				return nil, nil, errBER
			}
			c := b[i]
			i++
			n.number = n.number<<7 | int(c&0x7f)
			if c&0x80 == 0 {
				break
			}
		}
	}
	if i >= len(b) {
		return nil, nil, errBER
	}
	length := uint64(b[i])
	i++
	indefinite := false
	switch {
	case length == 0x80:
		if !n.constructed {
			return nil, nil, errBER
		}
		indefinite = true
	case length > 0x80:
		k := int(length & 0x7f)
		if k > 4 || i+k > len(b) {
			return nil, nil, errBER
		}
		length = 0
		for _, c := range b[i : i+k] {
			length = length<<8 | uint64(c)
		}
		i += k
	}
	rest := b[i:]
	if !indefinite {
		if length > uint64(len(rest)) {
			return nil, nil, errBER
		}
		body := rest[:length]
		rest = rest[length:]
		if !n.constructed {
			n.content = body
			return n, rest, nil
		}
		for len(body) > 0 {
			c, r, err := parseNode(body, depth+1)
			if err != nil {
				return nil, nil, err
			}
			n.children = append(n.children, c)
			body = r
		}
		return n, rest, nil
	}
	for {
		if len(rest) >= 2 && rest[0] == 0 && rest[1] == 0 {
			return n, rest[2:], nil
		}
		c, r, err := parseNode(rest, depth+1)
		if err != nil {
			return nil, nil, err
		}
		n.children = append(n.children, c)
		rest = r
	}
}

func (n *node) is(class, number int) bool { return n.class == class && n.number == number }

// octets joins the chunks of an octet string, primitive or constructed.
func (n *node) octets() ([]byte, error) {
	if !n.is(classUniversal, tagOctetString) {
		return nil, errBER
	}
	if !n.constructed {
		return n.content, nil
	}
	var out []byte
	for _, c := range n.children {
		b, err := c.octets()
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	return out, nil
}

func (n *node) isOID(oid asn1.ObjectIdentifier) bool {
	if !n.is(classUniversal, tagOID) || n.constructed {
		return false
	}
	var got asn1.ObjectIdentifier
	full := append([]byte{tagOID, byte(len(n.content))}, n.content...)
	if len(n.content) > 127 {
		return false
	}
	if _, err := asn1.Unmarshal(full, &got); err != nil {
		return false
	}
	return got.Equal(oid)
}

// encryptedContent reports whether n is the [0] IMPLICIT OCTET STRING of a
// PKCS#7 EncryptedContentInfo: SEQUENCE { OID, AlgorithmIdentifier, [0] }.
func encryptedContent(parent *node, i int) bool {
	if !parent.is(classUniversal, tagSequence) || len(parent.children) != 3 || i != 2 {
		return false
	}
	c := parent.children
	if !c[0].is(classUniversal, tagOID) || !c[1].is(classUniversal, tagSequence) || !c[2].is(classContext, 0) || !c[2].constructed {
		return false
	}
	for _, ch := range c[2].children {
		if !ch.is(classUniversal, tagOctetString) {
			return false
		}
	}
	return true
}

// dataContent reports whether n is ContentInfo { id-data, [0] { OCTET STRING } }.
func dataContent(n *node) bool {
	return n.is(classUniversal, tagSequence) && len(n.children) == 2 && n.children[0].isOID(oidData) &&
		n.children[1].is(classContext, 0) && n.children[1].constructed && len(n.children[1].children) == 1 &&
		n.children[1].children[0].is(classUniversal, tagOctetString)
}

func encodeHeader(class int, constructed bool, number, length int) []byte {
	var out []byte
	first := byte(class << 6)
	if constructed {
		first |= 0x20
	}
	if number < 0x1f {
		out = append(out, first|byte(number))
	} else {
		out = append(out, first|0x1f)
		var num []byte
		for v := number; v > 0; v >>= 7 {
			num = append([]byte{byte(v & 0x7f)}, num...)
		}
		for i := 0; i < len(num)-1; i++ {
			num[i] |= 0x80
		}
		out = append(out, num...)
	}
	switch {
	case length < 0x80:
		out = append(out, byte(length))
	default:
		var l []byte
		for v := length; v > 0; v >>= 8 {
			l = append([]byte{byte(v)}, l...)
		}
		out = append(out, 0x80|byte(len(l)))
		out = append(out, l...)
	}
	return out
}

func encodePrimitive(class, number int, content []byte) []byte {
	return append(encodeHeader(class, false, number, len(content)), content...)
}

// der writes n as DER, applying the PKCS#7 rules above.
func (n *node) der(depth int) ([]byte, error) {
	if depth > maxDepth {
		return nil, errBER
	}
	if !n.constructed {
		return encodePrimitive(n.class, n.number, n.content), nil
	}
	if n.is(classUniversal, tagOctetString) {
		b, err := n.octets()
		if err != nil {
			return nil, err
		}
		return encodePrimitive(classUniversal, tagOctetString, b), nil
	}
	if dataContent(n) {
		inner, err := n.children[1].children[0].octets()
		if err != nil {
			return nil, err
		}
		innerDER, err := berToDER(inner, depth+1)
		if err != nil {
			return nil, fmt.Errorf("data content: %w", err)
		}
		oid, err := n.children[0].der(depth + 1)
		if err != nil {
			return nil, err
		}
		octet := encodePrimitive(classUniversal, tagOctetString, innerDER)
		explicit := append(encodeHeader(classContext, true, 0, len(octet)), octet...)
		body := append(oid, explicit...)
		return append(encodeHeader(classUniversal, true, tagSequence, len(body)), body...), nil
	}
	var body bytes.Buffer
	for i, c := range n.children {
		if encryptedContent(n, i) {
			var enc []byte
			for _, ch := range c.children {
				b, err := ch.octets()
				if err != nil {
					return nil, err
				}
				enc = append(enc, b...)
			}
			body.Write(encodePrimitive(classContext, 0, enc))
			continue
		}
		b, err := c.der(depth + 1)
		if err != nil {
			return nil, err
		}
		body.Write(b)
	}
	return append(encodeHeader(n.class, true, n.number, body.Len()), body.Bytes()...), nil
}

// berToDER converts one complete BER element to DER.
func berToDER(b []byte, depth int) ([]byte, error) {
	n, rest, err := parseNode(b, depth)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("%w: trailing data", errBER)
	}
	return n.der(depth)
}
