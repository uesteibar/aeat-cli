package sede

import (
	"slices"
	"strings"
	"testing"
)

// The forms of the Sede mix quote styles and leave out the space between
// attributes; the first probe read empty labels from such a page.
const trickyForm = `<html><head><script src="/static/FirmaBasica/MiniGeneraFirma.js"></script></head><body>
<!-- <form action="/nope"> -->
<div id="idDivAlertas" class="AEAT_bloque_errores bloque oculto " ></div>
<form id="Form" method="post" action="/wlpl/EMCE-JDIT/ECOTInternetCiudadanosServlet" class="fondo_blanco">
<input type="hidden" id="fAccion" name="fAccion" value="1"/>
<input type=hidden name='fIslw' value='a&amp;b'>
<INPUT  TYPE="radio" id="t0" name="fTipoCertificado" value="C1" checked="checked"onclick="x()" required />
<label for="t0" class="inline">Para contratar con el sector p&uacute;blico</label>
<input type='radio' id='t1' name='fTipoCertificado' value='G1'><label for=t1 class=inline>Gen&eacute;rico</label>
<label for="fNifT">NIF/NIE</label><input  class="x" type="text" id="fNifT" name="fNifT" value="" />
<label for="fEjercicio">* Ejercicio Fiscal</label>
<select id="fEjercicio" name="fEjercicio"><option value="">-</option><option value=2025>2025</option><option value='2024'>2024
</select>
<input type="submit" id="validarSolicitud" name="validarSolicitud" value="Validar"/>
</form>
<ul><li class="ancho_99"><strong class="azul">En calidad de:</strong>&nbsp;<span class="notraducir">Titular</span></li>
<li><strong class=azul>Referencia:</strong>  2026 0001</li></ul>
<div class="AEAT_bloque_errores"><div>Se ha producido un <b>error</b></div></div>
<a class="v" href="/wlpl/x?CSV=ABC&amp;NIF=1"><span>Pinche aquí</span></a>
</body></html>`

func TestParseReadsATrickyForm(t *testing.T) {
	p := Parse([]byte(trickyForm))
	f, ok := p.FormFor("/wlpl/EMCE-JDIT/ECOTInternetCiudadanosServlet")
	if !ok {
		t.Fatalf("no form: %+v", p.Forms)
	}
	if want := []Pair{{"fAccion", "1"}, {"fIslw", "a&b"}}; !slices.Equal(f.Hidden, want) {
		t.Errorf("hidden %v, want %v", f.Hidden, want)
	}
	radio, _ := f.Field("fTipoCertificado")
	if want := []Option{{"C1", "Para contratar con el sector público"}, {"G1", "Genérico"}}; radio.Type != KindRadio || !slices.Equal(radio.Options, want) {
		t.Errorf("radio %+v, want %v", radio, want)
	}
	text, _ := f.Field("fNifT")
	if text.Type != KindText || text.Label != "NIF/NIE" {
		t.Errorf("text %+v", text)
	}
	sel, _ := f.Field("fEjercicio")
	if want := []Option{{"", "-"}, {"2025", "2025"}, {"2024", "2024"}}; !slices.Equal(sel.Options, want) || sel.Label != "* Ejercicio Fiscal" {
		t.Errorf("select %+v, want %v", sel, want)
	}
	sub, _ := f.Field(ButtonValidate)
	if sub.Type != KindSubmit || sub.Value != "Validar" {
		t.Errorf("submit %+v", sub)
	}
	if v, _ := p.Row("En calidad de"); v != "Titular" {
		t.Errorf("row En calidad de = %q", v)
	}
	if v, _ := p.Row("referencia"); v != "2026 0001" {
		t.Errorf("row Referencia = %q", v)
	}
	if want := []string{"Se ha producido un error"}; !slices.Equal(p.Errors, want) {
		t.Errorf("errors %q, want %q (the hidden block is not an error)", p.Errors, want)
	}
	if want := []Link{{Href: "/wlpl/x?CSV=ABC&NIF=1", Text: "Pinche aquí", After: len(p.Rows)}}; !slices.Equal(p.Links, want) {
		t.Errorf("links %+v", p.Links)
	}
	if len(p.Scripts) == 0 || p.Scripts[0] != "/static/FirmaBasica/MiniGeneraFirma.js" {
		t.Errorf("scripts %q", p.Scripts)
	}
	if _, ok := p.FormFor("/nope"); ok {
		t.Error("a form inside a comment counts")
	}
}

// A browser with JavaScript never shows it: it is not the text of the page,
// and its error block is not an AEAT error.
func TestParseIgnoresNoscript(t *testing.T) {
	p := Parse([]byte(`<body><NOSCRIPT><div class="AEAT_bloque_errores"><p>cookies</p></div></NoScript><p>el texto</p>` +
		`<div class="AEAT_bloque_errores"><p>el error</p></div></body>`))
	if !slices.Equal(p.Errors, []string{"el error"}) || p.Text != "el texto el error" {
		t.Fatalf("errors %q, text %q", p.Errors, p.Text)
	}
}

func TestFoldDropsAccentsAndCase(t *testing.T) {
	if fold("  ARABIA   Saudí ") != "arabia saudi" || fold("España") != "espana" {
		t.Error("fold")
	}
}

// U+023A is two bytes and its lower case three: a search in a lowered copy of
// the page gives an index that does not fit the page.
func TestTokenizeRawTextWithWiderLowerCase(t *testing.T) {
	body := strings.Repeat("\u023a", 10)
	for _, doc := range []string{"<script>" + body + "</script>", "<script>" + body + "</SCRIPT><p>after</p>"} {
		toks := tokenize(doc)
		if len(toks) < 3 || toks[1].text != body || toks[2].kind != tokEnd || toks[2].name != "script" {
			t.Errorf("%q: tokens %+v", doc, toks)
		}
	}
}
