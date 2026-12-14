package sede

import (
	"html"
	"strings"
)

// A tolerant reader of the Sede pages: attributes with double, single or no
// quotes, no space between attributes, upper-case names, comments, and text
// inside script and style kept apart. It is not a full HTML parser; it
// reads what the pages need and nothing more.

type tokenKind int

const (
	tokStart tokenKind = iota
	tokEnd
	tokText
)

type token struct {
	kind  tokenKind
	name  string // lower case
	attrs map[string]string
	text  string // text: decoded; script and style: raw
}

func (t token) attr(name string) string { return t.attrs[name] }

func (t token) hasClass(c string) bool {
	return hasWord(t.attrs["class"], c)
}

func hasWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if f == w {
			return true
		}
	}
	return false
}

// rawText elements keep their content as one raw text token. noscript is
// one of them, as in a browser that runs scripts: its content is never
// part of the page.
var rawText = map[string]bool{"noscript": true, "script": true, "style": true, "textarea": true, "title": true}

func tokenize(doc string) []token {
	var out []token
	i := 0
	text := func(s string) {
		if s != "" {
			out = append(out, token{kind: tokText, text: html.UnescapeString(s)})
		}
	}
	for i < len(doc) {
		lt := strings.IndexByte(doc[i:], '<')
		if lt < 0 {
			text(doc[i:])
			break
		}
		text(doc[i : i+lt])
		i += lt
		rest := doc[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest[4:], "-->")
			if end < 0 {
				return out
			}
			i += 4 + end + 3
		case strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return out
			}
			i += end + 1
		case strings.HasPrefix(rest, "</"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return out
			}
			name := strings.ToLower(strings.TrimSpace(rest[2:end]))
			out = append(out, token{kind: tokEnd, name: name})
			i += end + 1
		case len(rest) > 1 && isLetter(rest[1]):
			t, n := startTag(rest)
			out = append(out, t)
			i += n
			if rawText[t.name] {
				end := indexFold(doc[i:], "</"+t.name)
				if end < 0 {
					end = len(doc) - i
				}
				body := doc[i : i+end]
				if t.name == "textarea" || t.name == "title" {
					body = html.UnescapeString(body)
				}
				out = append(out, token{kind: tokText, name: t.name, text: body})
				i += end
			}
		default:
			text("<")
			i++
		}
	}
	return out
}

// indexFold is the index of the first sub in s, with ASCII letters in any
// case. sub is lower case ASCII. It reads s as it is, so the index fits s.
func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		j := 0
		for j < len(sub) && lowerASCII(s[i+j]) == sub[j] {
			j++
		}
		if j == len(sub) {
			return i
		}
	}
	return -1
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// startTag reads "<name attr=... >" at the start of s and returns the token
// and the bytes read.
func startTag(s string) (token, int) {
	i := 1
	for i < len(s) && !isSpace(s[i]) && s[i] != '>' && s[i] != '/' {
		i++
	}
	t := token{kind: tokStart, name: strings.ToLower(s[1:i]), attrs: map[string]string{}}
	for i < len(s) {
		for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '>' {
			return t, i + 1
		}
		start := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(s[start:i])
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		value := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if i < len(s) && (s[i] == '"' || s[i] == '\'') {
				q := s[i]
				end := strings.IndexByte(s[i+1:], q)
				if end < 0 {
					value, i = s[i+1:], len(s)
				} else {
					value, i = s[i+1:i+1+end], i+1+end+1
				}
			} else {
				start := i
				for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
					i++
				}
				value = s[start:i]
			}
		}
		if _, dup := t.attrs[name]; !dup && name != "" {
			t.attrs[name] = html.UnescapeString(value)
		}
	}
	return t, len(s)
}

// clean collapses white space, the non-breaking space included.
func clean(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " ", " ")), " ")
}

// Option is one choice of a radio group or a select.
type Option struct {
	Value, Label string
}

// Field is one named control of a form. Radios of one name are one field.
type Field struct {
	Name, Type, ID, Value, Label string
	Options                      []Option
}

// Pair is one hidden field, in the order of the page.
type Pair struct{ Name, Value string }

// Form is one form of a page.
type Form struct {
	Action, Method string
	Fields         []Field
	Hidden         []Pair
}

// Field finds a field by name.
func (f Form) Field(name string) (Field, bool) {
	for _, x := range f.Fields {
		if x.Name == name {
			return x, true
		}
	}
	return Field{}, false
}

// Row is one "<strong class=azul>Label</strong> value" line of a page.
type Row struct{ Label, Value string }

// Link is one anchor.
type Link struct {
	Href, Text string
	// After is the number of rows that begin before the link.
	After int
}

// Page is what the flow reads from one answer.
type Page struct {
	Forms   []Form
	Rows    []Row
	Links   []Link
	Scripts []string // the src and the content of every script
	Errors  []string // the text of each error block that shows
	Text    string   // the visible text, white space collapsed
	Charset string   // the charset the page declares; "" when it declares none
	src     source   // the response, for the report of an unknown page
}

// FormFor returns the form whose action has the path.
func (p Page) FormFor(path string) (Form, bool) {
	for _, f := range p.Forms {
		if actionPath(f.Action) == path {
			return f, true
		}
	}
	return Form{}, false
}

// actionPath is the path of the action of a form: no host, query or
// fragment.
func actionPath(a string) string {
	if i := strings.IndexAny(a, "?#"); i >= 0 {
		a = a[:i]
	}
	if i := strings.Index(a, "://"); i >= 0 {
		rest := a[i+3:]
		a = "/"
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			a = rest[j:]
		}
	}
	return a
}

// Row returns the value of the first row with the label, without its colon.
func (p Page) Row(label string) (string, bool) {
	want := fold(label)
	for _, r := range p.Rows {
		if fold(r.Label) == want {
			return r.Value, true
		}
	}
	return "", false
}

// Parse reads a page.
func Parse(body []byte) Page {
	toks := tokenize(string(body))
	var p Page
	labels := map[string]string{} // id -> label text
	var text strings.Builder

	var form *Form
	var sel *Field
	var opt *Option
	var label *strings.Builder
	labelFor := ""
	var row *Row
	rowDepth := 0 // inside the strong of a row: 1; inside its value: 2
	var link *Link
	errDepth := 0 // nesting depth inside an error block
	var errText strings.Builder

	addField := func(f Field) {
		if form == nil {
			return
		}
		if f.Type == KindRadio {
			for i := range form.Fields {
				if form.Fields[i].Name == f.Name && form.Fields[i].Type == KindRadio {
					form.Fields[i].Options = append(form.Fields[i].Options, f.Options...)
					return
				}
			}
		}
		form.Fields = append(form.Fields, f)
	}
	endRow := func() {
		if row != nil {
			row.Label = strings.TrimSuffix(clean(row.Label), ":")
			row.Value = clean(row.Value)
			p.Rows = append(p.Rows, *row)
			row, rowDepth = nil, 0
		}
	}

	for _, t := range toks {
		switch t.kind {
		case tokText:
			switch t.name {
			case "script":
				p.Scripts = append(p.Scripts, t.text)
				continue
			case "noscript", "style", "title":
				continue
			}
			text.WriteString(t.text)
			text.WriteByte(' ')
			if opt != nil {
				opt.Label += t.text
			}
			if label != nil {
				label.WriteString(t.text)
			}
			if link != nil {
				link.Text += t.text
			}
			if errDepth > 0 {
				errText.WriteString(t.text)
				errText.WriteByte(' ')
			}
			switch rowDepth {
			case 1:
				row.Label += t.text
			case 2:
				row.Value += t.text
			}
		case tokStart:
			if errDepth > 0 && t.name == "div" {
				errDepth++
			}
			switch t.name {
			case "form":
				p.Forms = append(p.Forms, Form{Action: t.attr("action"), Method: strings.ToLower(t.attr("method"))})
				form = &p.Forms[len(p.Forms)-1]
			case "input":
				typ := strings.ToLower(t.attr("type"))
				if typ == "" {
					typ = KindText
				}
				name := t.attr("name")
				if name == "" || form == nil {
					continue
				}
				if typ == KindHidden {
					form.Hidden = append(form.Hidden, Pair{name, t.attr("value")})
					continue
				}
				f := Field{Name: name, Type: typ, ID: t.attr("id"), Value: t.attr("value")}
				if typ == KindRadio || typ == "checkbox" {
					f.Options = []Option{{Value: t.attr("value"), Label: t.attr("id")}} // the id until the labels are known
				}
				addField(f)
			case "select":
				sel = &Field{Name: t.attr("name"), Type: KindSelect, ID: t.attr("id")}
			case "option":
				if sel != nil {
					v, ok := t.attrs["value"]
					opt = &Option{Value: v}
					if !ok {
						opt.Value = "\x00" // the text is the value
					}
				}
			case "label":
				label, labelFor = &strings.Builder{}, t.attr("for")
			case "strong":
				if t.hasClass("azul") {
					endRow()
					row, rowDepth = &Row{}, 1
				}
			case "li", "ul", "div", "h2", "br", "p", "table", "tr":
				if t.name != "br" {
					endRow()
				}
			case "a":
				link = &Link{Href: t.attr("href"), After: len(p.Rows)}
				if row != nil {
					link.After++
				}
			case "img", "span":
			}
			if t.name == "div" && t.hasClass("AEAT_bloque_errores") && !t.hasClass("oculto") && errDepth == 0 {
				errDepth = 1
				errText.Reset()
			}
		case tokEnd:
			switch t.name {
			case "form":
				form = nil
			case "option":
				if sel != nil && opt != nil {
					o := *opt
					o.Label = clean(o.Label)
					if o.Value == "\x00" {
						o.Value = o.Label
					}
					sel.Options = append(sel.Options, o)
				}
				opt = nil
			case "select":
				if sel != nil {
					if opt != nil { // an option without its end tag
						o := *opt
						o.Label = clean(o.Label)
						sel.Options = append(sel.Options, o)
						opt = nil
					}
					addField(*sel)
				}
				sel = nil
			case "label":
				if label != nil && labelFor != "" {
					labels[labelFor] = clean(label.String())
				}
				label, labelFor = nil, ""
			case "strong":
				if rowDepth == 1 {
					rowDepth = 2
				}
			case "li", "ul", "div", "p", "tr", "table":
				endRow()
			case "a":
				if link != nil {
					link.Text = clean(link.Text)
					p.Links = append(p.Links, *link)
				}
				link = nil
			}
			if t.name == "div" && errDepth > 0 {
				errDepth--
				if errDepth == 0 {
					if s := clean(errText.String()); s != "" {
						p.Errors = append(p.Errors, s)
					}
				}
			}
		}
		if t.kind == tokStart && t.name == "script" && t.attr("src") != "" {
			p.Scripts = append(p.Scripts, t.attr("src"))
		}
	}
	endRow()
	for fi := range p.Forms {
		for i, f := range p.Forms[fi].Fields {
			if f.ID != "" {
				p.Forms[fi].Fields[i].Label = labels[f.ID]
			}
			for j, o := range f.Options {
				if f.Type == KindRadio || f.Type == "checkbox" {
					p.Forms[fi].Fields[i].Options[j].Label = labels[o.Label]
				}
			}
		}
	}
	p.Text = clean(text.String())
	return p
}

// fold lowers s and drops Spanish accents, for matching names.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'á', 'à', 'ä', 'â', 'Á', 'À', 'Ä', 'Â':
			return 'a'
		case 'é', 'è', 'ë', 'ê', 'É', 'È', 'Ë', 'Ê':
			return 'e'
		case 'í', 'ì', 'ï', 'î', 'Í', 'Ì', 'Ï', 'Î':
			return 'i'
		case 'ó', 'ò', 'ö', 'ô', 'Ó', 'Ò', 'Ö', 'Ô':
			return 'o'
		case 'ú', 'ù', 'ü', 'û', 'Ú', 'Ù', 'Ü', 'Û':
			return 'u'
		case 'ñ', 'Ñ':
			return 'n'
		case 'ç', 'Ç':
			return 'c'
		}
		return toLower(r)
	}, clean(s))
}

func toLower(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + 'a' - 'A'
	}
	return r
}
