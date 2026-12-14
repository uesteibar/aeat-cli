package soap

import (
	"encoding/xml"
	"strings"
)

// TipoRepresentacion is how the caller may act for another NIF.
type TipoRepresentacion string

const (
	Apoderado TipoRepresentacion = "A"
	Sucesor   TipoRepresentacion = "S"
)

// Autorizado is one NIF the certificate may act for.
type Autorizado struct {
	NIF    string
	Nombre string
	Tipo   TipoRepresentacion
}

// AutorizadosResponse is the answer of an Autorizados request.
type AutorizadosResponse struct {
	Autorizados []Autorizado
	Code        string
	Message     string
}

// EncodeAutorizados builds the request: an empty PeticionAutorizados, as in
// the official example without version.
func EncodeAutorizados() []byte {
	return []byte(envelopeOpen("pau", NSPeticionAutorizados) + "<pau:PeticionAutorizados/>" + envelopeClose)
}

type autorizadosRequestXML struct {
	XMLName xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/PeticionAutorizados.xsd PeticionAutorizados"`
}

// ParseAutorizadosRequest checks that b is an Autorizados request.
func ParseAutorizadosRequest(b []byte) error {
	_, err := decode[autorizadosRequestXML](b)
	return err
}

type autorizadosXML struct {
	XMLName     xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/RespuestaAutorizados.xsd RespuestaAutorizados"`
	Autorizados []struct {
		NifAutorizado      string
		NombreAutorizado   string
		TipoRepresentacion string
	} `xml:"Autorizados>Autorizado"`
	CodRespuesta string
	MsgRespuesta string
}

// ParseAutorizadosResponse parses the answer. A CodRespuesta other than 00
// is a *ResponseError; a fault is a *Fault.
func ParseAutorizadosResponse(b []byte) (AutorizadosResponse, error) {
	x, err := decode[autorizadosXML](b)
	if err != nil {
		return AutorizadosResponse{}, err
	}
	resp := AutorizadosResponse{Code: strings.TrimSpace(x.CodRespuesta), Message: clean(x.MsgRespuesta)}
	if err := checkCode(ServiceAutorizados, resp.Code, resp.Message); err != nil {
		return resp, err
	}
	for _, a := range x.Autorizados {
		item := Autorizado{
			NIF:    strings.TrimSpace(a.NifAutorizado),
			Nombre: clean(a.NombreAutorizado),
			Tipo:   TipoRepresentacion(strings.TrimSpace(a.TipoRepresentacion)),
		}
		if item.Tipo != Apoderado && item.Tipo != Sucesor {
			return resp, malformed("TipoRepresentacion %q", item.Tipo)
		}
		resp.Autorizados = append(resp.Autorizados, item)
	}
	return resp, nil
}

// EncodeAutorizadosResponse builds a response envelope (used by the fake AEAT).
func EncodeAutorizadosResponse(r AutorizadosResponse) []byte {
	var sb strings.Builder
	sb.WriteString(envelopeOpen("rau", NSRespuestaAutorizados))
	sb.WriteString("<rau:RespuestaAutorizados>")
	if len(r.Autorizados) > 0 {
		sb.WriteString("<rau:Autorizados>")
		for _, a := range r.Autorizados {
			sb.WriteString("<rau:Autorizado>")
			element(&sb, "rau", "NifAutorizado", a.NIF)
			element(&sb, "rau", "NombreAutorizado", a.Nombre)
			element(&sb, "rau", "TipoRepresentacion", string(a.Tipo))
			sb.WriteString("</rau:Autorizado>")
		}
		sb.WriteString("</rau:Autorizados>")
	}
	element(&sb, "rau", "CodRespuesta", r.Code)
	element(&sb, "rau", "MsgRespuesta", r.Message)
	sb.WriteString("</rau:RespuestaAutorizados>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String())
}
