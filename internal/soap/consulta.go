package soap

import (
	"encoding/xml"
	"fmt"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

// ConsultaVersion is the version the client sends: 1.3 has pagination.
const ConsultaVersion = "1.3"

// FirstPageKey is the ClavePaginacion of the first page. The official
// request example for version 1.3 sends "0".
const FirstPageKey = "0"

const maxKeyLen = 256

// TipoEnvio filters by kind: communications, notifications or both.
type TipoEnvio string

const (
	TipoComunicacion TipoEnvio = "C"
	TipoNotificacion TipoEnvio = "N"
	TipoTodos        TipoEnvio = "T" // request only
)

// Estado filters by state: accessed, pending or both.
type Estado string

const (
	EstadoAccedido  Estado = "A"
	EstadoPendiente Estado = "P"
	EstadoTodos     Estado = "T" // request only
)

// Rol is the role of the requested NIF for an item.
type Rol string

const (
	RolTitular    Rol = "T"
	RolAutorizado Rol = "A"
)

// ConsultaRequest lists the items of one NIF.
type ConsultaRequest struct {
	NIF             string
	TipoEnvio       TipoEnvio
	Estado          Estado
	From, To        Date
	ClavePaginacion string // empty for the first page
}

// Validate checks every field against its closed set.
func (r ConsultaRequest) Validate() error {
	if !nif.Valid(r.NIF) {
		return &ValidationError{"Nif", "not a NIF"}
	}
	switch r.TipoEnvio {
	case TipoComunicacion, TipoNotificacion, TipoTodos:
	default:
		return &ValidationError{"TipoEnvio", "want C, N or T"}
	}
	switch r.Estado {
	case EstadoAccedido, EstadoPendiente, EstadoTodos:
	default:
		return &ValidationError{"Estado", "want A, P or T"}
	}
	if !r.From.Valid() {
		return &ValidationError{"FechaInicio", "not a date"}
	}
	if !r.To.Valid() {
		return &ValidationError{"FechaFin", "not a date"}
	}
	if r.To.Before(r.From) {
		return &ValidationError{"FechaFin", "before FechaInicio"}
	}
	if RangeTooLong(r.From, r.To) {
		return &ValidationError{"FechaFin", fmt.Sprintf("range longer than %d days", MaxRangeDays)}
	}
	if len(r.ClavePaginacion) > maxKeyLen || !printableNoSpace(r.ClavePaginacion) {
		return &ValidationError{"ClavePaginacion", "not a pagination key"}
	}
	return nil
}

func printableNoSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// EncodeConsulta validates r and builds the request envelope.
func EncodeConsulta(r ConsultaRequest) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	key := r.ClavePaginacion
	if key == "" {
		key = FirstPageKey
	}
	var sb strings.Builder
	sb.WriteString(envelopeOpen("pc", NSPeticionConsulta))
	sb.WriteString("<pc:PeticionConsulta>")
	element(&sb, "pc", "Version", ConsultaVersion)
	element(&sb, "pc", "Nif", r.NIF)
	element(&sb, "pc", "TipoEnvio", string(r.TipoEnvio))
	element(&sb, "pc", "Estado", string(r.Estado))
	element(&sb, "pc", "FechaInicio", r.From.String())
	element(&sb, "pc", "FechaFin", r.To.String())
	element(&sb, "pc", "ClavePaginacion", key)
	sb.WriteString("</pc:PeticionConsulta>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String()), nil
}

// RawConsultaRequest is a request as the server receives it, not validated.
type RawConsultaRequest struct {
	XMLName         xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/PeticionConsulta.xsd PeticionConsulta"`
	Version         string
	Nif             string
	TipoEnvio       string
	Estado          string
	FechaInicio     string
	FechaFin        string
	ClavePaginacion string
}

// ParseConsultaRequest reads a request envelope. It trims the fields and
// leaves their checks to the server, which answers with response codes.
func ParseConsultaRequest(b []byte) (RawConsultaRequest, error) {
	r, err := decode[RawConsultaRequest](b)
	if err != nil {
		return RawConsultaRequest{}, err
	}
	r.XMLName = xml.Name{}
	r.Version = strings.TrimSpace(r.Version)
	r.Nif = strings.TrimSpace(r.Nif)
	r.TipoEnvio = strings.TrimSpace(r.TipoEnvio)
	r.Estado = strings.TrimSpace(r.Estado)
	r.FechaInicio = strings.TrimSpace(r.FechaInicio)
	r.FechaFin = strings.TrimSpace(r.FechaFin)
	r.ClavePaginacion = strings.TrimSpace(r.ClavePaginacion)
	return *r, nil
}

// Envio is one item of a Consulta answer: its public metadata only.
type Envio struct {
	NumeroCertificado      string
	Rol                    Rol
	Estado                 Estado
	TipoEnvio              TipoEnvio
	FechaPuestaDisposicion time.Time
	Asunto                 string
	NifTitular             string // version 1.2 and later
	NifDestinatario        string // version 1.2 and later
}

// ConsultaResponse is one page of a Consulta answer.
type ConsultaResponse struct {
	ClavePaginacion string // empty on the last page
	Envios          []Envio
	Code            string
	Message         string
}

// More reports whether another page follows.
func (r ConsultaResponse) More() bool { return r.ClavePaginacion != "" }

type consultaXML struct {
	XMLName         xml.Name `xml:"https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/RespuestaConsulta.xsd RespuestaConsulta"`
	ClavePaginacion string
	Envios          []struct {
		NumeroCertificado string
		Rol               string
		Estado            string
		Meta              struct {
			TipoEnvio              string
			FechaPuestaDisposicion string
			Asunto                 string
			NifTitular             string
			NifDestinatario        string
		} `xml:"MetadatosPublicos"`
	} `xml:"Envios>Envio"`
	CodRespuesta string
	MsgRespuesta string
}

// ParseConsultaResponse parses one page. A CodRespuesta other than 00 is a
// *ResponseError; a fault is a *Fault.
func ParseConsultaResponse(b []byte) (ConsultaResponse, error) {
	x, err := decode[consultaXML](b)
	if err != nil {
		return ConsultaResponse{}, err
	}
	resp := ConsultaResponse{
		ClavePaginacion: strings.TrimSpace(x.ClavePaginacion),
		Code:            strings.TrimSpace(x.CodRespuesta),
		Message:         clean(x.MsgRespuesta),
	}
	if err := checkCode(ServiceConsulta, resp.Code, resp.Message); err != nil {
		return resp, err
	}
	for _, e := range x.Envios {
		item := Envio{
			NumeroCertificado: strings.TrimSpace(e.NumeroCertificado),
			Rol:               Rol(strings.TrimSpace(e.Rol)),
			Estado:            Estado(strings.TrimSpace(e.Estado)),
			TipoEnvio:         TipoEnvio(strings.TrimSpace(e.Meta.TipoEnvio)),
			Asunto:            clean(e.Meta.Asunto),
			NifTitular:        strings.TrimSpace(e.Meta.NifTitular),
			NifDestinatario:   strings.TrimSpace(e.Meta.NifDestinatario),
		}
		if !ValidIdentifier(item.NumeroCertificado) {
			return resp, malformed("NumeroCertificado %q", item.NumeroCertificado)
		}
		if item.Rol != RolTitular && item.Rol != RolAutorizado {
			return resp, malformed("Rol %q", item.Rol)
		}
		if item.Estado != EstadoAccedido && item.Estado != EstadoPendiente {
			return resp, malformed("Estado %q", item.Estado)
		}
		if item.TipoEnvio != TipoComunicacion && item.TipoEnvio != TipoNotificacion {
			return resp, malformed("TipoEnvio %q", item.TipoEnvio)
		}
		if item.FechaPuestaDisposicion, err = parseDateTime("FechaPuestaDisposicion", e.Meta.FechaPuestaDisposicion); err != nil {
			return resp, err
		}
		resp.Envios = append(resp.Envios, item)
	}
	return resp, nil
}

// EncodeConsultaResponse builds a response envelope (used by the fake AEAT).
func EncodeConsultaResponse(r ConsultaResponse) []byte {
	var sb strings.Builder
	sb.WriteString(envelopeOpen("rc", NSRespuestaConsulta))
	sb.WriteString("<rc:RespuestaConsulta>")
	element(&sb, "rc", "Version", ConsultaVersion)
	optional(&sb, "rc", "ClavePaginacion", r.ClavePaginacion)
	if len(r.Envios) > 0 {
		sb.WriteString("<rc:Envios>")
		for _, e := range r.Envios {
			sb.WriteString("<rc:Envio>")
			element(&sb, "rc", "NumeroCertificado", e.NumeroCertificado)
			element(&sb, "rc", "Rol", string(e.Rol))
			element(&sb, "rc", "Estado", string(e.Estado))
			sb.WriteString("<rc:MetadatosPublicos>")
			element(&sb, "rc", "TipoEnvio", string(e.TipoEnvio))
			element(&sb, "rc", "FechaPuestaDisposicion", formatDateTime(e.FechaPuestaDisposicion))
			element(&sb, "rc", "Asunto", e.Asunto)
			optional(&sb, "rc", "NifTitular", e.NifTitular)
			optional(&sb, "rc", "NifDestinatario", e.NifDestinatario)
			sb.WriteString("</rc:MetadatosPublicos></rc:Envio>")
		}
		sb.WriteString("</rc:Envios>")
	}
	element(&sb, "rc", "CodRespuesta", r.Code)
	element(&sb, "rc", "MsgRespuesta", r.Message)
	sb.WriteString("</rc:RespuestaConsulta>")
	sb.WriteString(envelopeClose)
	return []byte(sb.String())
}
