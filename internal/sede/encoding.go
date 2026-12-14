package sede

import (
	"mime"
	"net/url"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/charset"
)

// The Sede writes its pages in single-byte charsets and reads a form in the
// charset of the page that holds it, as a browser sends it.

// formCharset is the charset of the request forms. A value it cannot write
// cannot be sent.
const formCharset = charset.ISO885915

func encodable(v string) bool {
	_, ok := charset.Encode(v, formCharset)
	return ok
}

// readPage parses a response in the charset of its Content-Type, else of its
// meta element, else in UTF-8. It returns false when the bytes are not text
// in that charset: the page then has only its response and its charset.
func readPage(body []byte, contentType string) (Page, bool) {
	label := headerCharset(contentType)
	if label == "" {
		label = metaCharset(body)
	}
	src := source{body: body, contentType: contentType}
	text, ok := charset.Decode(body, label)
	if !ok {
		return Page{Charset: label, src: src}, false
	}
	src.text = text
	page := Parse(text)
	page.Charset, page.src = label, src
	return page, true
}

func headerCharset(contentType string) string {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return params["charset"]
}

// metaCharset reads <meta charset> and <meta http-equiv="content-type">.
func metaCharset(body []byte) string {
	for _, t := range tokenize(string(body)) {
		if t.kind != tokStart || t.name != "meta" {
			continue
		}
		if c := strings.TrimSpace(t.attr("charset")); c != "" {
			return c
		}
		if strings.EqualFold(t.attr("http-equiv"), "content-type") {
			if c := headerCharset(t.attr("content")); c != "" {
				return c
			}
		}
	}
	return ""
}

// encodeForm writes the values of a form in the charset of its page.
func encodeForm(v url.Values, label string) (url.Values, error) {
	out := url.Values{}
	for name, values := range v {
		for _, value := range values {
			b, ok := charset.Encode(value, label)
			if !ok {
				return nil, invalid("the field %s has a character the Sede page cannot take: it is in %s", name, label)
			}
			out.Add(name, b)
		}
	}
	return out, nil
}
