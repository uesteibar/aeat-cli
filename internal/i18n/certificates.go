package i18n

// certificateTypesES says in Spanish what each certificate type shows, by
// its CLI name. The English text is the table of internal/sede, which the
// JSON and help keep.
var certificateTypesES = map[string]string{
	"corriente":         "estar al corriente de las obligaciones tributarias",
	"irpf":              "declaración del IRPF de un ejercicio",
	"residencia":        "residencia fiscal en España, para un convenio",
	"censal":            "situación censal (identificación, domicilio, actividades)",
	"iae":               "impuesto sobre actividades económicas (IAE) de un ejercicio",
	"sujeto-pasivo-iva": "sujeto pasivo de IVA en un epígrafe de actividad",
	"roi":               "alta en el registro de operadores intracomunitarios (ROI)",
	"iva":               "declaraciones de IVA de un ejercicio",
	"autoliquidaciones": "autoliquidaciones periódicas de un ejercicio",
	"ingresos":          "pagos hechos en un ejercicio",
	"resumen-190":       "resumen anual de retenciones (modelo 190) de un ejercicio",
	"contratistas":      "contratistas y subcontratistas (art. 43.1.f LGT)",
	"arrendadores":      "exoneración de retenciones para arrendadores",
}

// CertificateType is what the certificate type name shows, in l. english
// is the description of the table, which English uses as is.
func (l Lang) CertificateType(name, english string) string {
	if s, ok := certificateTypesES[name]; ok && l == ES {
		return s
	}
	return english
}
