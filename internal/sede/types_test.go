package sede

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
)

type measuredOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type measuredField struct {
	Name    string           `json:"name"`
	Type    string           `json:"type"`
	Options []measuredOption `json:"options"`
}

type measuredForm struct {
	Code    string          `json:"code"`
	Name    string          `json:"name"`
	Path    string          `json:"path"`
	Action  string          `json:"action"`
	Fields  []measuredField `json:"fields"`
	Buttons []string        `json:"buttons"`
}

func measuredForms(t *testing.T) []measuredForm {
	t.Helper()
	b, err := os.ReadFile("../fakeaeat/sede_forms.json")
	if err != nil {
		t.Fatal(err)
	}
	var forms []measuredForm
	if err := json.Unmarshal(b, &forms); err != nil {
		t.Fatal(err)
	}
	return forms
}

func (f measuredForm) field(t *testing.T, name, kind string) measuredField {
	t.Helper()
	i := slices.IndexFunc(f.Fields, func(x measuredField) bool { return x.Name == name })
	if i < 0 {
		t.Fatalf("%s: no field %s in the measured form", f.Name, name)
	}
	if f.Fields[i].Type != kind {
		t.Fatalf("%s: field %s is %s, the table says %s", f.Name, name, f.Fields[i].Type, kind)
	}
	return f.Fields[i]
}

func wantMeasured(t *testing.T, form string, f measuredField, c Choice) {
	t.Helper()
	if !slices.Contains(f.Options, measuredOption{Value: c.Value, Label: c.Label}) {
		t.Errorf("%s: field %s has no option %q with label %q", form, f.Name, c.Value, c.Label)
	}
}

// The table is what the request sends: every path, field, option value and
// label must be the measured one.
func TestTypesMatchTheMeasuredForms(t *testing.T) {
	forms := measuredForms(t)
	if got, want := len(Types), len(forms); got != want {
		t.Fatalf("table has %d types, forms.json %d", got, want)
	}
	for _, typ := range Types {
		i := slices.IndexFunc(forms, func(f measuredForm) bool { return f.Name == typ.Name })
		if i < 0 {
			t.Errorf("%s: not in forms.json", typ.Name)
			continue
		}
		f := forms[i]
		if f.Code != typ.Code || f.Path != typ.Path || f.Action != typ.Path {
			t.Errorf("%s: code/path/action %s %s %s, table %s %s", typ.Name, f.Code, f.Path, f.Action, typ.Code, typ.Path)
		}
		rep := f.field(t, FieldRepresentation, KindRadio)
		wantMeasured(t, f.Name, rep, Choice{Value: RepresentationOwn, Label: RepresentationOwnLabel})
		f.field(t, FieldThirdNIF, KindText)
		f.field(t, FieldThirdName, KindText)
		if !slices.Contains(f.Buttons, ButtonValidate+"("+KindSubmit+")") {
			t.Errorf("%s: no submit button %s", f.Name, ButtonValidate)
		}
		for _, p := range typ.Params {
			mf := f.field(t, p.Field, p.Kind)
			for _, c := range p.Choices {
				wantMeasured(t, f.Name, mf, c)
			}
			for _, c := range []*Choice{p.None, p.Default} {
				if c != nil {
					wantMeasured(t, f.Name, mf, *c)
				}
			}
		}
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		typ  string
		args Args
		ok   bool
	}{
		{"corriente", nil, true},
		{"corriente", Args{FlagPurpose: "subvenciones"}, true},
		{"corriente", Args{FlagPurpose: "fecha-pasada"}, false},
		{"corriente", Args{FlagYear: "2025"}, false},
		{"irpf", nil, false},
		{"irpf", Args{FlagYear: "25"}, false},
		{"irpf", Args{FlagYear: "2025"}, true},
		{"residencia", Args{FlagCountry: "francia"}, true},
		{"residencia", nil, false},
		{"residencia", Args{FlagCountry: "francia", FlagModel: "reseller"}, false},
		{"censal", Args{FlagModel: "reseller"}, true},
		{"sujeto-pasivo-iva", Args{FlagEpigrafe: "831.3", FlagSection: "profesional"}, true},
		{"sujeto-pasivo-iva", Args{FlagEpigrafe: "831.3"}, false},
		{"sujeto-pasivo-iva", Args{FlagEpigrafe: "abc", FlagSection: "profesional"}, false},
		{"sujeto-pasivo-iva", Args{FlagEpigrafe: "12345678901", FlagSection: "profesional"}, false},
		{"roi", Args{FlagHistory: FlagSet}, true},
		{"resumen-190", Args{FlagYear: "2025", FlagNoRecipients: FlagSet}, true},
		{"contratistas", Args{FlagContractorNIF: "B00000000"}, true},
		{"contratistas", Args{FlagContractorNIF: "nope"}, false},
		{"contratistas", Args{FlagContractorNIF: "B00000003"}, false}, // wrong control character
		{"contratistas", Args{FlagContractorNIF: "B00000000", FlagContractorName: "a\nb"}, false},
		{"arrendadores", nil, true},
		{"arrendadores", Args{FlagYear: "2025"}, false},
	}
	for _, c := range cases {
		typ, ok := Lookup(c.typ)
		if !ok {
			t.Fatalf("no type %s", c.typ)
		}
		err := Validate(typ, c.args)
		var e *Error
		switch {
		case c.ok && err != nil:
			t.Errorf("%s %v: %v", c.typ, c.args, err)
		case !c.ok && (!errors.As(err, &e) || e.Code != CodeInvalidArgument):
			t.Errorf("%s %v: got %v, want %s", c.typ, c.args, err, CodeInvalidArgument)
		}
	}
}
