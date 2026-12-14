package soap

import (
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

// ServiceVNif is the NIF check service VNifV2 (BURT-JDIT).
const ServiceVNif Service = "vnif"

// Namespaces of VNifV2Ent.xsd and VNifV2Sal.xsd. They start with http, not
// https, as the published schemas say.
const (
	nsVNifBase = "http://www2.agenciatributaria.gob.es/static_files/common/internet/dep/aplicaciones/es/aeat/burt/jdit/ws/"
	NSVNifEnt  = nsVNifBase + "VNifV2Ent.xsd"
	NSVNifSal  = nsVNifBase + "VNifV2Sal.xsd"
)

// VNifPreproductionFault is the fault string of VNifV2 on the
// pre-production host: the service does not exist there.
const VNifPreproductionFault = "Codigo[404].Web Service no habilitado en exteriores/preproducción BURT-JDIT/ws/VNifV2SOAP. Desactivada temporalmente."

// CodeUnexpectedAnswer is an answer in the documented shape whose value is
// not one the client knows.
const CodeUnexpectedAnswer = "unexpected_answer"

// UnexpectedError is an answer with a value outside the known set. Text is
// what the AEAT sent.
type UnexpectedError struct {
	Field string
	Text  string
}

func (e *UnexpectedError) Error() string {
	return fmt.Sprintf("soap: unexpected %s %q", e.Field, e.Text)
}

func (e *UnexpectedError) StableCode() string { return CodeUnexpectedAnswer }

// VNifResult is the outcome of one NIF check.
type VNifResult string

const (
	VNifIdentified    VNifResult = "identified"
	VNifNotIdentified VNifResult = "not_identified"
	VNifSimilar       VNifResult = "similar"
)

// Resultado texts of VNifV2, compared without case. A text that contains
// vnifSimilar is a similar answer, with the census name in Nombre.
const (
	vnifIdentified    = "identificado"
	vnifNotIdentified = "no identificado"
	vnifSimilar       = "similar"
)

// Resultado texts as the fake AEAT sends them (docs/aeat-contract.md).
const (
	VNifTextIdentified    = "IDENTIFICADO"
	VNifTextNotIdentified = "NO IDENTIFICADO"
	VNifTextSimilar       = "NO IDENTIFICADO-SIMILAR"
)

// VNifRequest is one NIF and name to check.
type VNifRequest struct {
	NIF  string
	Name string
}

// VNifResponse is the answer for one pair. Name is the name the AEAT sent
// back: for a similar answer, the name in the census.
type VNifResponse struct {
	NIF    string
	Name   string
	Result VNifResult
}

// EncodeVNif builds the request for one pair. The NIF must pass its
// control character check and the name the rules of nif.Name; the name is
// sent in capitals.
func EncodeVNif(r VNifRequest) ([]byte, error) {
	if !nif.Check(r.NIF) {
		return nil, &ValidationError{Field: "NIF", Reason: "not a NIF, NIE or CIF with a correct control character"}
	}
	name, ok := nif.Name(r.Name)
	if !ok {
		return nil, &ValidationError{Field: "name", Reason: fmt.Sprintf("1 to %d letters, digits, spaces or .,'-&ºª", nif.MaxNameLength)}
	}
	var sb strings.Builder
	sb.WriteString(envelopeOpen("vnif", NSVNifEnt))
	sb.WriteString("<vnif:VNifV2Ent><vnif:Contribuyente>")
	element(&sb, "vnif", "Nif", r.NIF)
	element(&sb, "vnif", "Nombre", name)
	sb.WriteString("</vnif:Contribuyente></vnif:VNifV2Ent>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String()), nil
}

type vnifEntXML struct {
	XMLName       xml.Name `xml:"http://www2.agenciatributaria.gob.es/static_files/common/internet/dep/aplicaciones/es/aeat/burt/jdit/ws/VNifV2Ent.xsd VNifV2Ent"`
	Contribuyente []struct {
		Nif    string `xml:"Nif"`
		Nombre string `xml:"Nombre"`
	} `xml:"Contribuyente"`
}

// ParseVNifRequest reads a request of one pair (used by the fake AEAT).
func ParseVNifRequest(b []byte) (VNifRequest, error) {
	x, err := decode[vnifEntXML](b)
	if err != nil {
		return VNifRequest{}, err
	}
	if len(x.Contribuyente) != 1 {
		return VNifRequest{}, malformed("%d Contribuyente, want 1", len(x.Contribuyente))
	}
	c := x.Contribuyente[0]
	return VNifRequest{NIF: strings.TrimSpace(c.Nif), Name: clean(c.Nombre)}, nil
}

type vnifSalXML struct {
	XMLName       xml.Name `xml:"http://www2.agenciatributaria.gob.es/static_files/common/internet/dep/aplicaciones/es/aeat/burt/jdit/ws/VNifV2Sal.xsd VNifV2Sal"`
	Contribuyente []struct {
		Nif       string `xml:"Nif"`
		Nombre    string `xml:"Nombre"`
		Resultado string `xml:"Resultado"`
	} `xml:"Contribuyente"`
}

// ParseVNifResponse reads the answer for one pair. A Resultado outside the
// known texts is an *UnexpectedError; a fault is a *Fault.
func ParseVNifResponse(b []byte) (VNifResponse, error) {
	x, err := decode[vnifSalXML](b)
	if err != nil {
		return VNifResponse{}, err
	}
	if len(x.Contribuyente) != 1 {
		return VNifResponse{}, malformed("%d Contribuyente, want 1", len(x.Contribuyente))
	}
	c := x.Contribuyente[0]
	resp := VNifResponse{NIF: strings.TrimSpace(c.Nif), Name: clean(c.Nombre)}
	text := clean(c.Resultado)
	switch lower := strings.ToLower(text); {
	case strings.Contains(lower, vnifSimilar):
		if resp.Name == "" {
			return resp, &UnexpectedError{Field: "Resultado", Text: text + " (without a name)"}
		}
		resp.Result = VNifSimilar
	case lower == vnifIdentified:
		resp.Result = VNifIdentified
	case lower == vnifNotIdentified:
		resp.Result = VNifNotIdentified
	default:
		return resp, &UnexpectedError{Field: "Resultado", Text: text}
	}
	return resp, nil
}

// EncodeVNifResponse builds the answer for one pair, with the Resultado
// text as given (used by the fake AEAT).
func EncodeVNifResponse(nifValue, name, resultado string) []byte {
	var sb strings.Builder
	sb.WriteString(envelopeOpen("vnif", NSVNifSal))
	sb.WriteString("<vnif:VNifV2Sal><vnif:Contribuyente>")
	element(&sb, "vnif", "Nif", nifValue)
	element(&sb, "vnif", "Nombre", name)
	element(&sb, "vnif", "Resultado", resultado)
	sb.WriteString("</vnif:Contribuyente></vnif:VNifV2Sal>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String())
}
