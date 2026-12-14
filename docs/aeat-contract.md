# AEAT contract notes

This page records the AEAT service facts and assumptions that `aeat-cli` relies on.

## Notifications (SOAP)

- **Date range (`Consulta`).** The AEAT accepts at most 90 days between `FechaInicio` and `FechaFin` (a day count, not three calendar months). A wider range returns code `07`.
- **Rejection deadline.** Under Ley 39/2015, article 43.2, an unopened notification counts as rejected after 10 calendar days from when it was made available. `aeat-cli` counts 10 calendar days in Madrid time (`Europe/Madrid`) starting the day after availability; the 10th day is the last day to open it, and it counts as rejected from midnight at the end of that day.
- **Opening (`Acceso`).** Operation `C` opens a pending notification (a legal act) and returns the document PDF and the receipt certificate PDF. A second `C` on an already opened notification returns code `03`. Communications cannot be opened with `C` (code `05`); use `V` to download a communication or an already opened notification.
- **Authentication.** Mutual TLS with a client certificate (RSA or ECDSA). A revoked certificate gets an HTTP 401 SOAP fault. When the broker signs through a TPM, TLS 1.2 is negotiated because the TPM signs RSA PKCS#1 v1.5 only.

## Filed declarations (`ConsultaExt` and receipts)

- **Query.** `ConsultaExt` takes the holder's NIF, census name, model, tax year (from 2012) and optional period, using form encoding over mutual TLS. It is available in production only.
- **Receipt lookup.** Receipt numbers are 13 digits. `aeat-cli` treats the first 3 digits as a hint for the tax model when they match a supported model; if the receipt is not found under that model (or the prefix is not a known model), it searches the other supported models.
- **PDF download.** The broker fetches the receipt PDF from the AEAT receipt endpoint using the filing's CSV, without the client certificate.

## NIF census check (`VNifV2`)

- **Service.** `VNifV2` checks one NIF and name (upper-case) over mutual TLS. Pre-production does not serve `VNifV2` (HTTP 404).
- **Result values.** The `Resultado` field is matched case-insensitively: `identificado` maps to `identified`, any text containing `similar` maps to `similar` (returning the census name in `Nombre`), and `no identificado` maps to `not_identified`.

## Tax certificates (Sede)

- **Form flow.** Each of the 13 supported certificate types is a multi-step HTML flow over mutual TLS on the AEAT Sede (form, review, `FirmaBasica` submit, answer, status query, and PDF collection via `CotejoDocIdSv`). It is available in production only.
- **Refusals and denials.** The Sede may refuse a request with a message before the signature step (nothing is sent). It may also issue a PDF whose body contains `DENEGACION DE CERTIFICADO` without indicating denial on the HTML page; the broker inspects the PDF to report `denied`.
- **Same-day reuse.** Repeating an identical request on the same day may return the PDF of the earlier request without a new reference.

## Fake AEAT

`internal/fakeaeat` implements these endpoints and response shapes for unit, scenario and system tests. Where AEAT documentation is silent on exact error wording or edge behavior, the fake uses deterministic fictitious data and the codes above.
