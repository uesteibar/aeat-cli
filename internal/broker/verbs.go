package broker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/deadline"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// maxPages bounds the pages of one Consulta.
const maxPages = 50

// aeatAlreadyOpened is the Acceso code for a notification that was opened
// before (CodRespuesta 03).
const aeatAlreadyOpened = "03"

// Results of the AEAT that are not one of its response codes.
const (
	detailTooManyPages = "too_many_pages"
	detailUnknown      = "unknown"
)

var errTooManyPages = errors.New("broker: the Consulta has too many pages")

func (b *Broker) list(ctx context.Context, cfg *config.Config, req proto.Request) (any, *proto.Error) {
	var args proto.ListArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	tipo, perr := tipoOf(args.Type)
	if perr != nil {
		return nil, perr
	}
	now := b.businessNow(cfg)
	from, to, perr := listRange(args.From, args.To, soap.DateOf(now.In(soap.Madrid)))
	if perr != nil {
		return nil, perr
	}
	estado := soap.EstadoTodos
	if args.Pending {
		estado = soap.EstadoPendiente
	}
	envios, err := b.consulta(ctx, cfg, tipo, estado, from, to)
	if err != nil {
		return nil, aeatError(err, "")
	}
	items := make([]proto.Item, 0, len(envios))
	for _, e := range envios {
		items = append(items, itemOf(e, now))
	}
	res := proto.ListResult{From: isoDate(from), To: isoDate(to), Items: items}
	if cfg.Environment == aeat.Preproduction {
		res.Environment = string(cfg.Environment)
	}
	return res, nil
}

func tipoOf(t string) (soap.TipoEnvio, *proto.Error) {
	switch t {
	case "", proto.TypeAll:
		return soap.TipoTodos, nil
	case proto.TypeNotifications:
		return soap.TipoNotificacion, nil
	case proto.TypeCommunications:
		return soap.TipoComunicacion, nil
	}
	return "", proto.Errorf(proto.CodeInvalidArgument, "type must be %q, %q or %q", proto.TypeNotifications, proto.TypeCommunications, proto.TypeAll)
}

// listRange applies the range rules of the contract: no dates are the 90
// days up to today; from alone covers 90 days from it, up to today; to
// alone covers the 90 days before it.
func listRange(fromArg, toArg string, today soap.Date) (soap.Date, soap.Date, *proto.Error) {
	var from, to soap.Date
	var perr *proto.Error
	if fromArg != "" {
		if from, perr = parseISODate("from", fromArg); perr != nil {
			return from, to, perr
		}
	}
	if toArg != "" {
		if to, perr = parseISODate("to", toArg); perr != nil {
			return from, to, perr
		}
	}
	switch {
	case fromArg == "" && toArg == "":
		from, to = defaultRange(today)
	case toArg == "":
		to = from.AddDays(soap.MaxRangeDays)
		if today.Before(to) {
			to = today
		}
	case fromArg == "":
		from = to.AddDays(-soap.MaxRangeDays)
	}
	bad := func(detail, format string, args ...any) *proto.Error {
		e := proto.Errorf(proto.CodeInvalidArgument, format, args...)
		e.Detail = detail
		return e
	}
	switch {
	case today.Before(from):
		return from, to, bad(proto.DetailFutureDate, "from is after today (%s)", isoDate(today))
	case today.Before(to):
		return from, to, bad(proto.DetailFutureDate, "to is after today (%s)", isoDate(today))
	case to.Before(from):
		return from, to, bad(proto.DetailDatesReversed, "to is before from")
	case soap.RangeTooLong(from, to):
		return from, to, bad(proto.DetailRangeTooLong, "the range from %s to %s spans %d days; the AEAT accepts %d days at most",
			isoDate(from), isoDate(to), soap.DaysBetween(from, to), soap.MaxRangeDays)
	}
	return from, to, nil
}

// defaultRange is the longest range the AEAT accepts that ends today.
func defaultRange(today soap.Date) (from, to soap.Date) {
	return today.AddDays(-soap.MaxRangeDays), today
}

func parseISODate(name, s string) (soap.Date, *proto.Error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return soap.Date{}, proto.Errorf(proto.CodeInvalidArgument, "%s must be a date YYYY-MM-DD", name)
	}
	return soap.DateOf(t), nil
}

func isoDate(d soap.Date) string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
}

// consulta asks for every page of one range, for the holder only.
func (b *Broker) consulta(ctx context.Context, cfg *config.Config, tipo soap.TipoEnvio, estado soap.Estado, from, to soap.Date) ([]soap.Envio, error) {
	req := soap.ConsultaRequest{NIF: b.holder, TipoEnvio: tipo, Estado: estado, From: from, To: to}
	var out []soap.Envio
	for range maxPages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		callCtx, cancel := context.WithTimeout(ctx, aeatTimeout(cfg))
		resp, err := b.aeat.Consulta(callCtx, req)
		cancel()
		if err != nil {
			return nil, err
		}
		out = append(out, resp.Envios...)
		if !resp.More() {
			return out, nil
		}
		req.ClavePaginacion = resp.ClavePaginacion
	}
	return nil, errTooManyPages
}

// acceso calls Acceso. A caller that went away gets no open; an open that
// started runs to its end, so that the broker knows and logs whether the
// notification counts as served.
func (b *Broker) acceso(ctx context.Context, cfg *config.Config, id string, op soap.Operacion) (soap.AccesoResponse, error) {
	if err := ctx.Err(); err != nil {
		return soap.AccesoResponse{}, err
	}
	if op == soap.Comparecer {
		ctx = context.WithoutCancel(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, aeatTimeout(cfg))
	defer cancel()
	return b.aeat.Acceso(callCtx, soap.AccesoRequest{NumeroCertificado: id, Operacion: op})
}

// findItem looks for id in the default window of list.
func (b *Broker) findItem(ctx context.Context, cfg *config.Config, id string) (proto.Item, *proto.Error) {
	now := b.businessNow(cfg)
	from, to := defaultRange(soap.DateOf(now.In(soap.Madrid)))
	envios, err := b.consulta(ctx, cfg, soap.TipoTodos, soap.EstadoTodos, from, to)
	if err != nil {
		return proto.Item{}, aeatError(err, id)
	}
	for _, e := range envios {
		if e.NumeroCertificado == id {
			return itemOf(e, now), nil
		}
	}
	e := proto.Errorf(proto.CodeNotFound, "no notification or communication %s in the last %d days", id, soap.MaxRangeDays)
	e.ID = id
	return proto.Item{}, e
}

// itemOf gives the state of an item. Anything that the AEAT does not list
// as accessed counts as not opened. A notification that is not opened has a
// deadline; past it, the law counts it as rejected.
func itemOf(e soap.Envio, now time.Time) proto.Item {
	it := proto.Item{
		ID:            e.NumeroCertificado,
		Type:          proto.KindNotification,
		Subject:       e.Asunto,
		MadeAvailable: e.FechaPuestaDisposicion.In(soap.Madrid).Format(time.RFC3339),
		Holder:        maskNIF(e.NifTitular),
		Recipient:     maskNIF(e.NifDestinatario),
		Role:          string(e.Rol),
	}
	if e.TipoEnvio == soap.TipoComunicacion {
		it.Type = proto.KindCommunication
	}
	switch {
	case e.Estado == soap.EstadoAccedido:
		it.State = proto.StateAccessed
	case it.Type == proto.KindNotification:
		last := deadline.LastDay(e.FechaPuestaDisposicion)
		left := deadline.DaysLeft(last, now)
		it.Deadline = &proto.Deadline{LastDay: last.Format(time.DateOnly), DaysLeft: left}
		it.State = proto.StatePending
		if left < 0 {
			it.State = proto.StateRejected
		}
	default:
		it.State = proto.StatePending
	}
	return it
}

func maskNIF(s string) string {
	if s == "" {
		return ""
	}
	return nif.Mask(s)
}

func itemArg(req proto.Request) (string, *proto.Error) {
	var args proto.ItemArgs
	if err := req.DecodeArgs(&args); err != nil {
		return "", asProtoError(err)
	}
	if !soap.ValidIdentifier(args.ID) {
		return "", proto.Errorf(proto.CodeInvalidArgument, "id must be 13 digits")
	}
	return args.ID, nil
}

func (b *Broker) show(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	id, perr := itemArg(req)
	if perr != nil {
		return nil, perr
	}
	it, perr := b.findItem(ctx, cfg, id)
	if perr != nil {
		return nil, perr
	}
	rec.State = it.State
	return it, nil
}

// download works on communications and on opened notifications only. On a
// notification that is not opened, the AEAT may still open it (past its
// period), so the broker refuses before any Acceso.
func (b *Broker) download(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	id, perr := itemArg(req)
	if perr != nil {
		return nil, perr
	}
	it, perr := b.findItem(ctx, cfg, id)
	if perr != nil {
		return nil, perr
	}
	rec.State = it.State
	if it.Type == proto.KindNotification && it.State != proto.StateAccessed {
		e := proto.Errorf(proto.CodeNotOpened, "This notification is not opened yet. Open it first with `aeat notifications comparecer %s`", id)
		e.ID, e.Comparecer = id, onOff(cfg.Comparecer)
		return nil, e
	}
	return b.access(ctx, cfg, it, soap.Descargar, rec)
}

// comparecer opens a notification: from that moment it counts as served.
// With the switch off, nothing reaches the AEAT.
func (b *Broker) comparecer(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	id, perr := itemArg(req)
	if perr != nil {
		return nil, perr
	}
	if !cfg.Comparecer {
		e := proto.Errorf(proto.CodeComparecerOff, "comparecer is off on this broker")
		e.ID = id
		return nil, e
	}
	it, perr := b.findItem(ctx, cfg, id)
	if perr != nil {
		return nil, perr
	}
	rec.State = it.State
	switch {
	case it.Type == proto.KindCommunication:
		e := proto.Errorf(proto.CodeNotNotification, "%s is a communication: download it, there is nothing to open", id)
		e.ID = id
		return nil, e
	case it.State == proto.StateAccessed:
		e := proto.Errorf(proto.CodeAlreadyOpened, "the notification %s is already opened: download it", id)
		e.ID = id
		return nil, e
	}
	return b.access(ctx, cfg, it, soap.Comparecer, rec)
}

func (b *Broker) access(ctx context.Context, cfg *config.Config, it proto.Item, op soap.Operacion, rec *auditEntry) (any, *proto.Error) {
	resp, err := b.acceso(ctx, cfg, it.ID, op)
	if err != nil {
		perr := aeatError(err, it.ID)
		if op == soap.Comparecer && perr.AEATCode == aeatAlreadyOpened {
			perr.Code = proto.CodeAlreadyOpened
			perr.Message = fmt.Sprintf("the AEAT says that the notification %s is already opened: download it", it.ID)
		}
		return nil, perr
	}
	rec.AEATCode = resp.Code
	it.State, it.Deadline = proto.StateAccessed, nil
	return proto.DocumentResult{
		Item:        it,
		Metadata:    metadataOf(resp.Metadatos),
		Document:    resp.DocumentoPDF,
		Certificate: resp.CertificacionPDF,
	}, nil
}

func metadataOf(m *soap.MetadatosPrivados) *proto.Metadata {
	if m == nil {
		return nil
	}
	return &proto.Metadata{
		ProcedureHolder:     maskNIF(m.NifTitularProcedimiento),
		ProcedureHolderName: m.NombreTitularProcedimiento,
		Holder:              maskNIF(m.NifTitular),
		HolderName:          m.NombreTitular,
		Recipient:           maskNIF(m.NifDestinatario),
		RecipientName:       m.NombreDestinatario,
		Issued:              moment(m.FechaEmision),
		Accessed:            moment(m.FechaAcceso),
		OfficeCode:          m.CodOficinaRemitente,
		Office:              m.NombreOficinaRemitente,
		OfficeAddress:       m.DireccionOficinaRemitente,
		Application:         m.ClaveAplicacion,
		Concept:             m.Concepto,
		ProcedureCode:       m.CodProcedimiento,
		Procedure:           m.DescripcionProcedimiento,
		Year:                m.Ejercicio,
		Model:               m.Modelo,
		Period:              m.Periodo,
		AmountCents:         m.Importe,
		DocumentCSV:         m.CSVDocumentoPDF,
		CertificateCSV:      m.CSVCertificacionPDF,
	}
}

func moment(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(soap.Madrid).Format(time.RFC3339)
}

// aeatError maps a failed call to the contract.
func aeatError(err error, id string) *proto.Error {
	var (
		re *soap.ResponseError
		ue *soap.UnexpectedError
		f  *soap.Fault
		se *aeat.StatusError
		ne net.Error
		e  *proto.Error
	)
	switch {
	case errors.As(err, &re):
		e = proto.Errorf(proto.CodeAEATError, "the AEAT answered %s: %s", re.Code, re.Message)
		e.AEATCode, e.AEATMessage, e.Detail = re.Code, re.Message, re.StableCode()
	case errors.As(err, &ue):
		e = proto.Errorf(proto.CodeUnexpected, "the AEAT answered %s %q, which the broker does not know", ue.Field, ue.Text)
		e.AEATMessage, e.Detail = ue.Text, ue.StableCode()
	case errors.As(err, &f) && f.StableCode() == soap.CodeCertificateRevoked:
		e = proto.Errorf(proto.CodeCertRejected, "the AEAT rejected the certificate of the broker: it is revoked")
		e.AEATMessage, e.Detail = f.String, soap.CodeCertificateRevoked
	case errors.As(err, &f) && f.HTTPStatus() == http.StatusUnauthorized:
		e = proto.Errorf(proto.CodeCertRejected, "the AEAT rejected the certificate of the broker")
		e.AEATMessage, e.Detail = f.String, f.StableCode()
	case errors.As(err, &se) && se.Status == http.StatusUnauthorized:
		e = proto.Errorf(proto.CodeCertRejected, "the AEAT rejected the certificate of the broker (HTTP %d)", se.Status)
		e.Detail = se.StableCode()
	case errors.As(err, &f):
		e = proto.Errorf(proto.CodeAEATError, "the AEAT answered with a SOAP fault")
		e.AEATMessage, e.Detail = f.String, f.StableCode()
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		e = proto.Errorf(proto.CodeAEATUnreachable, "the AEAT did not answer in time")
		e.Detail = proto.DetailTimeout
	case soap.StableCode(err) == aeat.CodeNetwork:
		e = proto.Errorf(proto.CodeAEATUnreachable, "the AEAT could not be reached")
		e.Detail = proto.DetailNetwork
	case errors.Is(err, errTooManyPages):
		e = proto.Errorf(proto.CodeAEATError, "the AEAT answer has more than %d pages", maxPages)
		e.Detail = detailTooManyPages
	default:
		e = proto.Errorf(proto.CodeAEATError, "the answer of the AEAT could not be used")
		e.Detail = soap.StableCode(err)
		if e.Detail == "" {
			e.Detail = detailUnknown
		}
	}
	e.ID = id
	return e
}

func onOff(on bool) string {
	if on {
		return config.ComparecerOn
	}
	return config.ComparecerOff
}

func noArgs(req proto.Request) *proto.Error {
	if err := req.DecodeArgs(&struct{}{}); err != nil {
		return asProtoError(err)
	}
	return nil
}

func (b *Broker) status(cfg *config.Config, req proto.Request, caller string) (any, *proto.Error) {
	if perr := noArgs(req); perr != nil {
		return nil, perr
	}
	return proto.StatusResult{
		Version:      b.opts.Version,
		Environment:  string(cfg.Environment),
		Caller:       caller,
		Comparecer:   onOff(cfg.Comparecer),
		Certificates: onOff(cfg.CertificatesRequest),
		Certificate:  b.certificate(),
		Approval:     approvalOf(cfg),
	}, nil
}

// selftest makes one Consulta of the pending notifications of the default
// range. It never calls Acceso.
func (b *Broker) selftest(ctx context.Context, cfg *config.Config, req proto.Request) (any, *proto.Error) {
	if perr := noArgs(req); perr != nil {
		return nil, perr
	}
	now := b.businessNow(cfg)
	from, to, perr := listRange("", "", soap.DateOf(now.In(soap.Madrid)))
	if perr != nil {
		return nil, perr
	}
	envios, err := b.consulta(ctx, cfg, soap.TipoNotificacion, soap.EstadoPendiente, from, to)
	if err != nil {
		return nil, aeatError(err, "")
	}
	result := proto.SelftestResult{Certificate: b.certificate()}
	for _, e := range envios {
		it := itemOf(e, now)
		if it.Type != proto.KindNotification || it.State != proto.StatePending {
			continue
		}
		result.Pending++
		if result.FirstDeadline == "" || it.Deadline.LastDay < result.FirstDeadline {
			result.FirstDeadline = it.Deadline.LastDay
		}
	}
	return result, nil
}

func (b *Broker) certificate() proto.Certificate {
	s := b.identity.Summary
	return proto.Certificate{
		HolderName: s.HolderName,
		Holder:     s.MaskedNIF,
		Issuer:     s.Issuer,
		KeyType:    s.KeyType,
		NotAfter:   s.NotAfter.In(soap.Madrid).Format(time.DateOnly),
		DaysLeft:   deadline.DaysLeft(s.NotAfter, b.opts.Clock()),
	}
}

func (b *Broker) policy(cfg *config.Config, req proto.Request) (any, *proto.Error) {
	if perr := noArgs(req); perr != nil {
		return nil, perr
	}
	verbs := []string{proto.VerbList, proto.VerbShow, proto.VerbDownload}
	if cfg.Comparecer {
		verbs = append(verbs, proto.VerbComparecer)
	}
	verbs = append(verbs, proto.VerbDeclarationsList, proto.VerbDeclarationsReceipt)
	if cfg.NIFCheck.Enabled {
		verbs = append(verbs, proto.VerbNIFCheck)
	}
	if cfg.CertificatesRequest {
		verbs = append(verbs, proto.VerbCertificatesRequest)
	}
	verbs = append(verbs, proto.VerbCertificatesDownload, proto.VerbStatus, proto.VerbPolicy)
	return proto.PolicyResult{
		Comparecer:          onOff(cfg.Comparecer),
		Download:            proto.DownloadOpenedOnly,
		RequestsPerMinute:   cfg.RequestsPerMinute,
		NIFCheck:            onOff(cfg.NIFCheck.Enabled),
		NIFChecksPerHour:    cfg.NIFCheck.PerHour,
		NIFChecksPerDay:     cfg.NIFCheck.PerDay,
		CertificatesRequest: onOff(cfg.CertificatesRequest),
		CertificatesPerDay:  proto.CertificatesPerDay,
		Verbs:               verbs,
	}, nil
}

// warnings for every answer to a caller: the certificate expires soon.
func (b *Broker) warnings() []proto.Warning {
	c := b.certificate()
	if c.DaysLeft >= proto.CertWarningDays {
		return nil
	}
	days := c.DaysLeft
	return []proto.Warning{{
		Code:     proto.WarningCertExpiring,
		Message:  fmt.Sprintf("the certificate of the broker expires on %s (%d days)", c.NotAfter, days),
		NotAfter: c.NotAfter,
		DaysLeft: &days,
	}}
}
