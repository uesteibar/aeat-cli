package sede_test

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/sede"
)

// flatePDF is a PDF with one page whose content stream is compressed, as
// the certificates of the AEAT are.
func flatePDF(t *testing.T, content string) []byte {
	t.Helper()
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return onePagePDF(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>", z.Len()), z.String())
}

func onePagePDF(dict, stream string) []byte {
	return []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"5 0 obj\n" + dict + "\nstream\n" + stream + "\nendstream\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")
}

// titled is the content stream of a certificate with this title.
func titled(title string) string {
	return "BT\n/F2 12 Tf\n(                    " + title + "                    )Tj\n" +
		"/F1 10 Tf\n(N\xba REFERENCIA: )Tj\nET\n"
}

func TestDeniedPDF(t *testing.T) {
	const denial = "DENEGACION DE CERTIFICADO"
	twice := func(first, second []byte) []byte { return append(bytes.Clone(first), second...) }
	// Padding over the limit of one stream hides what comes after it.
	past := string(bytes.Repeat([]byte(" "), sede.MaxPDFStream)) + titled(denial)
	for _, tc := range []struct {
		name string
		pdf  []byte
		want bool
	}{
		{"a denial", flatePDF(t, titled(denial)), true},
		{"in the second stream", twice(flatePDF(t, titled("ANEXO")), flatePDF(t, titled(denial))), true},
		{"accented in Latin-1, mixed case", flatePDF(t, titled("Denegaci\xf3n de Certificado")), true},
		{"accented capitals in Latin-1", flatePDF(t, titled("DENEGACI\xd3N DE CERTIFICADO")), true},
		{"accented in UTF-8", flatePDF(t, titled("DENEGACIÓN DE CERTIFICADO")), true},
		{"accented as a PDF escape", flatePDF(t, titled(`DENEGACI\323N DE CERTIFICADO`)), true},
		{"an uncompressed stream", onePagePDF("<< >>", titled(denial)), true},
		{"a certificate", flatePDF(t, titled("CERTIFICA")), false},
		{"outside every stream", []byte("%PDF-1.4\n% " + denial + "\n%%EOF\n"), false},
		{"a broken stream", onePagePDF("<< /Filter /FlateDecode >>", "\x78\x9c\x01"), false},
		{"past the limit of a stream", flatePDF(t, past), false},
		{"nothing", nil, false},
	} {
		if got := sede.DeniedPDF(tc.pdf); got != tc.want {
			t.Errorf("%s: DeniedPDF = %v", tc.name, got)
		}
	}
}
