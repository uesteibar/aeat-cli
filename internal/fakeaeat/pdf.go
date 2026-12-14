package fakeaeat

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
)

// pdfText is on every document of the fake.
const pdfText = "DOCUMENTO DE PRUEBA"

// denialTitle is the title of a denial of a certificate.
const denialTitle = "DENEGACION DE CERTIFICADO"

// testPDF builds a one-page PDF with pdfText and the given lines (ASCII).
func testPDF(lines ...string) []byte {
	content := pageContent(lines...)
	return buildPDF(fmt.Sprintf("<< /Length %d >>", len(content)), content)
}

// denialPDF is a denial as the AEAT writes it: its title and the lines, in
// a compressed stream.
func denialPDF(lines ...string) []byte {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	// Writes to a buffer do not fail.
	w.Write([]byte(pageContent(append([]string{denialTitle}, lines...)...)))
	w.Close()
	return buildPDF(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>", z.Len()), z.String()+"\n")
}

func pageContent(lines ...string) string {
	var content strings.Builder
	content.WriteString("BT /F1 14 Tf 72 760 Td 18 TL\n")
	for _, l := range append([]string{pdfText}, lines...) {
		fmt.Fprintf(&content, "(%s) Tj T*\n", pdfEscape(l))
	}
	content.WriteString("ET\n")
	return content.String()
}

// buildPDF puts the content stream of one page, with its dictionary, in a
// document. stream ends its last line.
func buildPDF(dict, stream string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		dict + "\nstream\n" + stream + "endstream",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

var pdfEscaper = strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)

func pdfEscape(s string) string {
	var ascii strings.Builder
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			r = '?'
		}
		ascii.WriteRune(r)
	}
	return pdfEscaper.Replace(ascii.String())
}
