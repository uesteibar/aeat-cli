package sede

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The report of a page that the flow does not know. The broker writes it in
// its journal, so it holds the structure of the page and no value of it: no
// reference, CSV, NIF, name or date.

// PageReport describes one page for the journal.
type PageReport struct {
	Reason      string `json:"reason"` // what is wrong; page values as their length
	HTTPStatus  int    `json:"http_status"`
	ContentType string `json:"content_type"`
	Charset     string `json:"charset"`
	Length      int    `json:"length"` // bytes
	// Rows are the labels of the rows, never their values.
	Rows  []string     `json:"rows"`
	Forms []FormReport `json:"forms"`
	// Errors are the error blocks of the AEAT, masked.
	Errors   []string `json:"errors"`
	Skeleton string   `json:"skeleton"`
}

// FormReport is the path and the field names of a form, without values.
type FormReport struct {
	Action string   `json:"action"`
	Fields []string `json:"fields"`
}

// The bounds keep the line under the longest one that journald takes whole.
const (
	maxSkeleton    = 16 * 1024
	maxRows        = 50
	maxForms       = 5
	maxFields      = 100 // of all the forms
	maxErrorBlocks = 5
	maxName        = 80  // runes of a label, a path or a field name
	maxErrorText   = 300 // runes of one error block
)

// source is the response that a Page was read from.
type source struct {
	body        []byte
	contentType string
	text        []byte // body in UTF-8; nil when it cannot be read
	status      int    // of HTTP; 0 means 200
}

// pageValue is a value taken from a page. The message of an error shows it,
// masked; the report of the page gives only its length.
type pageValue string

// mismatch is a part of a reason that has page values of its own.
type mismatch struct {
	format string
	args   []any
}

func mismatchf(format string, a ...any) error { return mismatch{format, a} }

func (m mismatch) Error() string { return fmt.Sprintf(m.format, m.args...) }

// render writes a reason; show writes each page value.
func render(show func(pageValue) string, format string, a []any) string {
	args := make([]any, len(a))
	for i, v := range a {
		switch v := v.(type) {
		case pageValue:
			args[i] = show(v)
		case mismatch:
			args[i] = render(show, v.format, v.args)
		default:
			args[i] = v
		}
	}
	return fmt.Sprintf(format, args...)
}

func lengthOf(v pageValue) string { return fmt.Sprintf("[%d]", utf8.RuneCountInString(string(v))) }

// report describes page.
func (f *Flow) report(page Page, reason string) *PageReport {
	r := &PageReport{
		Reason:      f.mask(reason),
		HTTPStatus:  cmp.Or(page.src.status, http.StatusOK),
		ContentType: truncate(f.mask(page.src.contentType), maxName),
		Charset:     truncate(f.mask(page.Charset), maxName),
		Length:      len(page.src.body),
		Rows:        []string{},
		Forms:       []FormReport{},
		Errors:      []string{},
		Skeleton:    skeleton(string(page.src.text)),
	}
	for _, row := range page.Rows[:min(len(page.Rows), maxRows)] {
		r.Rows = append(r.Rows, truncate(f.scrub(row.Label, 1), maxName))
	}
	name := func(s string) string { return truncate(f.scrub(s, referenceDigits), maxName) }
	fields := 0
	for _, form := range page.Forms[:min(len(page.Forms), maxForms)] {
		var names []string
		for _, h := range form.Hidden {
			names = append(names, h.Name)
		}
		for _, x := range form.Fields {
			names = append(names, x.Name)
		}
		names = names[:min(len(names), maxFields-fields)]
		fields += len(names)
		path, _, _ := strings.Cut(actionPath(form.Action), ";") // no session ID
		out := FormReport{Action: name(path), Fields: []string{}}
		for _, n := range names {
			out.Fields = append(out.Fields, name(n))
		}
		r.Forms = append(r.Forms, out)
	}
	for _, e := range page.Errors[:min(len(page.Errors), maxErrorBlocks)] {
		r.Errors = append(r.Errors, truncate(f.scrub(e, 1), maxErrorText))
	}
	return r
}

// referenceDigits is the fewest digits that hide a word of a path or of a
// field name: theirs may have a digit or two of their own.
const referenceDigits = 4

// hidden stands for a word that may be a value.
const hidden = "#"

var word = regexp.MustCompile(`[\p{L}\p{N}]+`)

// particles are words of names that are too common to hide.
var particles = map[string]bool{"de": true, "del": true, "la": true, "las": true, "los": true, "y": true}

// scrub masks a text of a page for the journal: the mask of the flow, then
// every word with at least digits digits, every word that may be a CSV and
// every word of a name that the flow knows.
func (f *Flow) scrub(s string, digits int) string {
	names := map[string]bool{}
	for _, name := range append([]string{f.Holder.Name}, f.otherNames...) {
		for _, w := range word.FindAllString(name, -1) {
			if w = fold(w); utf8.RuneCountInString(w) > 1 && !particles[w] {
				names[w] = true
			}
		}
	}
	return word.ReplaceAllStringFunc(f.mask(s), func(w string) string {
		n := 0
		for _, r := range w {
			if unicode.IsDigit(r) {
				n++
			}
		}
		if n >= digits || csvInText.MatchString(w) || names[fold(w)] {
			return hidden
		}
		return w
	})
}

func truncate(s string, runes int) string {
	if r := []rune(s); len(r) > runes {
		return string(r[:runes]) + "…"
	}
	return s
}

// Only these names appear in a skeleton: a broken page can have a value
// where a name is expected.
var (
	knownTags = words(`a abbr article aside b body br button caption code col colgroup dd div dl dt em fieldset
		footer form h1 h2 h3 h4 h5 h6 head header hr html i iframe img input label legend li link main meta nav
		noscript ol optgroup option p pre script section select small span strong style sub sup table tbody td
		textarea tfoot th thead title tr u ul`)
	knownAttrs = words(`action alt checked class disabled for href id method name role selected src style title
		type value`)
)

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// otherTag stands for a tag that is not of HTML.
const otherTag = "x"

// skeleton is the structure of a page: the names of its tags and attributes
// and the length of each text. Scripts, styles, comments and every value are
// left out. It starts at <main> when the page has one. It is plain ASCII.
func skeleton(doc string) string {
	toks := tokenize(doc)
	if i := slices.IndexFunc(toks, func(t token) bool { return t.kind == tokStart && t.name == "main" }); i >= 0 {
		toks = toks[i:]
	}
	var b strings.Builder
	for _, t := range toks {
		if b.Len() >= maxSkeleton {
			break
		}
		if t.name == "script" || t.name == "style" {
			continue
		}
		tag := t.name
		if !knownTags[tag] {
			tag = otherTag
		}
		switch t.kind {
		case tokText:
			if n := utf8.RuneCountInString(clean(t.text)); n > 0 {
				fmt.Fprintf(&b, "[%d]", n)
			}
		case tokStart:
			b.WriteString("<" + tag)
			for _, a := range slices.Sorted(maps.Keys(t.attrs)) {
				if knownAttrs[a] {
					b.WriteString(" " + a)
				}
			}
			b.WriteString(">")
		case tokEnd:
			b.WriteString("</" + tag + ">")
		}
	}
	return b.String()[:min(b.Len(), maxSkeleton)]
}
