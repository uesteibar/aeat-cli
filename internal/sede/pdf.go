package sede

import (
	"bytes"
	"compress/zlib"
	"io"
	"strings"
)

// The AEAT denies some certificates with a PDF that looks like success:
// the request is "Emitido" and nothing on its pages says it was denied.
// Only the title inside the PDF does. This is not a PDF parser: it reads
// the content of each stream and looks for that title.

// The limits of what is decompressed, against a PDF made to fill memory.
const (
	MaxPDFStream = 4 << 20
	maxPDFTotal  = 16 << 20
)

// denialTitle is the title of a denial, folded as foldPDF leaves it.
const denialTitle = "denegacion de certificado"

// DeniedPDF reports whether pdf is a denial of a certificate.
func DeniedPDF(pdf []byte) bool {
	left := maxPDFTotal
	for left > 0 {
		var stream []byte
		var ok bool
		if stream, pdf, ok = nextStream(pdf); !ok {
			break
		}
		content := inflate(stream, min(left, MaxPDFStream))
		left -= len(content)
		if strings.Contains(foldPDF(content), denialTitle) {
			return true
		}
	}
	return false
}

// nextStream returns the bytes of the first stream of pdf and what follows
// it. The keyword "stream" ends its line.
func nextStream(pdf []byte) (stream, rest []byte, ok bool) {
	for {
		i := bytes.Index(pdf, []byte("stream"))
		if i < 0 {
			return nil, nil, false
		}
		pdf = pdf[i+len("stream"):]
		data, found := bytes.CutPrefix(pdf, []byte("\r\n"))
		if !found {
			data, found = bytes.CutPrefix(pdf, []byte("\n"))
		}
		if !found {
			continue
		}
		return bytes.Cut(data, []byte("endstream"))
	}
}

// inflate returns at most limit bytes of the content of a stream: the
// decompressed bytes of a Flate stream, or else the bytes as they are.
func inflate(stream []byte, limit int) []byte {
	r, err := zlib.NewReader(bytes.NewReader(stream))
	if err != nil {
		return stream[:min(len(stream), limit)]
	}
	defer r.Close()
	// A broken stream gives what it has before it breaks.
	content, _ := io.ReadAll(io.LimitReader(r, int64(limit)))
	return content
}

// foldPDF lowers the ASCII capitals of content and writes the accented O of
// the title as a plain o, however the PDF wrote it: Latin-1, UTF-8 or an
// escape.
var accentedO = strings.NewReplacer(
	"\xc3\x93", "o", "\xc3\xb3", "o",
	"\xd3", "o", "\xf3", "o",
	`\323`, "o", `\363`, "o",
)

func foldPDF(content []byte) string {
	lower := bytes.Clone(content)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + 'a' - 'A'
		}
	}
	return accentedO.Replace(string(lower))
}
