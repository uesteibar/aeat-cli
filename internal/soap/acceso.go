package soap

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"time"
)

// Operacion is the action of an Acceso request.
type Operacion string

const (
	// Comparecer opens a pending notification. It starts legal deadlines.
	Comparecer Operacion = "C"
	// Descargar downloads an opened notification or a communication.
	Descargar Operacion = "D"
)

// AccesoRequest operates on one item.
type AccesoRequest struct {
	NumeroCertificado string
	Operacion         Operacion
}

// Validate checks the identifier and the operation.
func (r AccesoRequest) Validate() error {
	if !ValidIdentifier(r.NumeroCertificado) {
		return &ValidationError{"NumeroCertificado", "want 13 digits"}
	}
	if r.Operacion != Comparecer && r.Operacion != Descargar {
		return &ValidationError{"Operacion", "want C or D"}
	}
	return nil
}

// EncodeAcceso validates r and builds the request envelope. The version is
// left out: 1.1 is the only and the default one.
func EncodeAcceso(r AccesoRequest) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	var sb strings.Builder
	sb.WriteString(envelopeOpen("pa", NSPeticionAcceso))
	sb.WriteString("<pa:PeticionAcceso>")
	element(&sb, "pa", "NumeroCertificado", r.NumeroCertificado)
	element(&sb, "pa", "Operacion", string(r.Operacion))
	sb.WriteString("</pa:PeticionAcceso>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String()), nil
}

// RawAccesoRequest is a request as the server receives it, not validated.
type RawAccesoRequest struct {
	XMLName           xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/PeticionAcceso.xsd PeticionAcceso"`
	Version           string
	NumeroCertificado string
	Operacion         string
}

// ParseAccesoRequest reads a request envelope.
func ParseAccesoRequest(b []byte) (RawAccesoRequest, error) {
	r, err := decode[RawAccesoRequest](b)
	if err != nil {
		return RawAccesoRequest{}, err
	}
	return RawAccesoRequest{
		Version:           strings.TrimSpace(r.Version),
		NumeroCertificado: strings.TrimSpace(r.NumeroCertificado),
		Operacion:         strings.TrimSpace(r.Operacion),
	}, nil
}

// MetadatosPrivados is the private metadata of an item, known after access.
type MetadatosPrivados struct {
	NifTitularProcedimiento    string
	NombreTitularProcedimiento string
	NifTitular                 string
	NombreTitular              string
	NifDestinatario            string
	NombreDestinatario         string
	FechaEmision               time.Time
	FechaAcceso                time.Time
	CodOficinaRemitente        string
	NombreOficinaRemitente     string
	DireccionOficinaRemitente  string
	ClaveAplicacion            string
	Concepto                   string
	CodProcedimiento           string
	DescripcionProcedimiento   string
	Ejercicio                  string
	Modelo                     string
	Periodo                    string
	Importe                    string // in cents, may be empty
	CSVDocumentoPDF            string
	CSVCertificacionPDF        string
}

// AccesoResponse is the answer of an Acceso request.
type AccesoResponse struct {
	NumeroCertificado string
	Metadatos         *MetadatosPrivados
	DocumentoPDF      []byte
	CertificacionPDF  []byte // only when a notification is opened (C)
	Code              string
	Message           string
}

type metadatosXML struct {
	NifTitularProcedimiento    string
	NombreTitularProcedimiento string
	NifTitular                 string
	NombreTitular              string
	NifDestinatario            string
	NombreDestinatario         string
	FechaEmision               string
	FechaAcceso                string
	CodOficinaRemitente        string
	NombreOficinaRemitente     string
	DireccionOficinaRemitente  string
	ClaveAplicacion            string
	Concepto                   string
	CodProcedimiento           string
	DescripcionProcedimiento   string
	Ejercicio                  string
	Modelo                     string
	Periodo                    string
	Importe                    string
	CSVDocumentoPDF            string
	CSVCertificacionPDF        string
}

type accesoXML struct {
	XMLName           xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/RespuestaAcceso.xsd RespuestaAcceso"`
	NumeroCertificado string
	Envio             *struct {
		Metadatos        *metadatosXML `xml:"MetadatosPrivados"`
		DocumentoPDF     string
		CertificacionPDF string
	}
	CodRespuesta string
	MsgRespuesta string
}

// ParseAccesoResponse parses the answer. A CodRespuesta other than 00 is a
// *ResponseError; a fault is a *Fault.
func ParseAccesoResponse(b []byte) (AccesoResponse, error) {
	x, err := decode[accesoXML](b)
	if err != nil {
		return AccesoResponse{}, err
	}
	resp := AccesoResponse{
		NumeroCertificado: strings.TrimSpace(x.NumeroCertificado),
		Code:              strings.TrimSpace(x.CodRespuesta),
		Message:           clean(x.MsgRespuesta),
	}
	if err := checkCode(ServiceAcceso, resp.Code, resp.Message); err != nil {
		return resp, err
	}
	if !ValidIdentifier(resp.NumeroCertificado) {
		return resp, malformed("NumeroCertificado %q", resp.NumeroCertificado)
	}
	if x.Envio == nil {
		return resp, malformed("no Envio")
	}
	if resp.DocumentoPDF, err = decodeBase64("DocumentoPDF", x.Envio.DocumentoPDF); err != nil {
		return resp, err
	}
	if resp.CertificacionPDF, err = decodeBase64("CertificacionPDF", x.Envio.CertificacionPDF); err != nil {
		return resp, err
	}
	if m := x.Envio.Metadatos; m != nil {
		md := &MetadatosPrivados{
			NifTitularProcedimiento:    clean(m.NifTitularProcedimiento),
			NombreTitularProcedimiento: clean(m.NombreTitularProcedimiento),
			NifTitular:                 clean(m.NifTitular),
			NombreTitular:              clean(m.NombreTitular),
			NifDestinatario:            clean(m.NifDestinatario),
			NombreDestinatario:         clean(m.NombreDestinatario),
			CodOficinaRemitente:        clean(m.CodOficinaRemitente),
			NombreOficinaRemitente:     clean(m.NombreOficinaRemitente),
			DireccionOficinaRemitente:  clean(m.DireccionOficinaRemitente),
			ClaveAplicacion:            clean(m.ClaveAplicacion),
			Concepto:                   clean(m.Concepto),
			CodProcedimiento:           clean(m.CodProcedimiento),
			DescripcionProcedimiento:   clean(m.DescripcionProcedimiento),
			Ejercicio:                  clean(m.Ejercicio),
			Modelo:                     clean(m.Modelo),
			Periodo:                    clean(m.Periodo),
			Importe:                    clean(m.Importe),
			CSVDocumentoPDF:            clean(m.CSVDocumentoPDF),
			CSVCertificacionPDF:        clean(m.CSVCertificacionPDF),
		}
		if md.FechaEmision, err = parseDateTime("FechaEmision", m.FechaEmision); err != nil {
			return resp, err
		}
		if md.FechaAcceso, err = parseDateTime("FechaAcceso", m.FechaAcceso); err != nil {
			return resp, err
		}
		resp.Metadatos = md
	}
	return resp, nil
}

// EncodeAccesoResponse builds a response envelope (used by the fake AEAT).
func EncodeAccesoResponse(r AccesoResponse) []byte {
	var sb strings.Builder
	sb.WriteString(envelopeOpen("ra", NSRespuestaAcceso))
	sb.WriteString("<ra:RespuestaAcceso>")
	optional(&sb, "ra", "NumeroCertificado", r.NumeroCertificado)
	if r.Metadatos != nil || r.DocumentoPDF != nil {
		sb.WriteString("<ra:Envio>")
		if m := r.Metadatos; m != nil {
			sb.WriteString("<ra:MetadatosPrivados>")
			for _, f := range []struct{ name, value string }{
				{"NifTitularProcedimiento", m.NifTitularProcedimiento},
				{"NombreTitularProcedimiento", m.NombreTitularProcedimiento},
				{"NifTitular", m.NifTitular},
				{"NombreTitular", m.NombreTitular},
				{"NifDestinatario", m.NifDestinatario},
				{"NombreDestinatario", m.NombreDestinatario},
				{"FechaEmision", formatDateTime(m.FechaEmision)},
				{"FechaAcceso", formatDateTime(m.FechaAcceso)},
				{"CodOficinaRemitente", m.CodOficinaRemitente},
				{"NombreOficinaRemitente", m.NombreOficinaRemitente},
				{"DireccionOficinaRemitente", m.DireccionOficinaRemitente},
				{"ClaveAplicacion", m.ClaveAplicacion},
				{"Concepto", m.Concepto},
				{"CodProcedimiento", m.CodProcedimiento},
				{"DescripcionProcedimiento", m.DescripcionProcedimiento},
				{"Ejercicio", m.Ejercicio},
				{"Modelo", m.Modelo},
				{"Periodo", m.Periodo},
				{"Importe", m.Importe},
				{"CSVDocumentoPDF", m.CSVDocumentoPDF},
				{"CSVCertificacionPDF", m.CSVCertificacionPDF},
			} {
				element(&sb, "ra", f.name, f.value)
			}
			sb.WriteString("</ra:MetadatosPrivados>")
		}
		element(&sb, "ra", "DocumentoPDF", base64.StdEncoding.EncodeToString(r.DocumentoPDF))
		if r.CertificacionPDF != nil {
			element(&sb, "ra", "CertificacionPDF", base64.StdEncoding.EncodeToString(r.CertificacionPDF))
		}
		sb.WriteString("</ra:Envio>")
	}
	element(&sb, "ra", "CodRespuesta", r.Code)
	element(&sb, "ra", "MsgRespuesta", r.Message)
	sb.WriteString("</ra:RespuestaAcceso>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String())
}
