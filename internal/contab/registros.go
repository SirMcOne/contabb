package contab

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	L "contabb/internal/localization"
	"contabb/internal/money"
)

// Registro is one document of the purchase (C) or sales (V) register.
// Amounts are in local currency, as the electronic books require.
type Registro struct {
	ID               int64
	ComprobanteID    int64
	Libro            string
	Anio, Mes        int
	Subdiario        string
	Comprobante      string // voucher number
	Anulado          bool   // the voucher was voided
	FechaEmision     time.Time
	FechaVenc        time.Time
	TipoDoc          string // key in tipos_documento (FT, BV…)
	TipoFiscal       string // code before the tax authority (SUNAT table 10 in Peru)
	RefTipoFiscal    string // fiscal code of the referenced document
	Serie, Numero    string
	AnexoTipo        string
	AnexoCodigo      string
	DocIdentidadTipo string
	DocIdentidad     string
	RazonSocial      string
	Columna          string
	Moneda           string
	TipoCambio       money.Rate
	Exportacion      money.Amount
	Base, IGV        money.Amount
	NoGravado        money.Amount
	ISC, ICBPER      money.Amount
	Otros, Total     money.Amount
	RefFecha         time.Time
	RefTipo          string
	RefSerie         string
	RefNumero        string
	DetraccionNumero string
	DetraccionFecha  time.Time
	Origen           string
	Validez          string // SUNAT's state of the voucher (estadoCp); "" not checked
	ValidezDetalle   string
}

type RegistroTotales struct {
	Documentos                                     int
	Exportacion, Base, IGV, NoGravado, ISC, ICBPER money.Amount
	Otros, Total                                   money.Amount
}

func (t *RegistroTotales) add(r Registro) {
	t.Documentos++
	t.Exportacion += r.Exportacion
	t.Base += r.Base
	t.IGV += r.IGV
	t.NoGravado += r.NoGravado
	t.ISC += r.ISC
	t.ICBPER += r.ICBPER
	t.Otros += r.Otros
	t.Total += r.Total
}

const registroCols = `r.id, r.comprobante_id, r.libro, r.anio, r.mes, c.subdiario, c.numero, c.estado = 'A',
	r.fecha_emision, COALESCE(r.fecha_venc, '0001-01-01'), r.tipo_doc, COALESCE(t.codigo_fiscal, ''), r.serie, r.numero,
	r.anexo_tipo, r.anexo_codigo, r.doc_identidad_tipo, r.doc_identidad, r.razon_social, r.columna, r.moneda,
	r.tipo_cambio::text, r.exportacion::text, r.base::text, r.igv::text, r.no_gravado::text, r.isc::text, r.icbper::text,
	r.otros::text, r.total::text, COALESCE(r.ref_fecha, '0001-01-01'), r.ref_tipo, COALESCE(t2.codigo_fiscal, ''), r.ref_serie, r.ref_numero,
	r.detraccion_numero, COALESCE(r.detraccion_fecha, '0001-01-01'), r.origen, r.validez, r.validez_detalle`

const registroFrom = `FROM registros r JOIN comprobantes c ON c.id = r.comprobante_id
	LEFT JOIN tablas_generales t ON t.empresa_id = r.empresa_id AND t.tabla = '` + TablaTiposDocumento + `' AND t.clave = r.tipo_doc
	LEFT JOIN tablas_generales t2 ON t2.empresa_id = r.empresa_id AND t2.tabla = '` + TablaTiposDocumento + `' AND t2.clave = r.ref_tipo`

func scanRegistro(row pgx.Row, pais L.Pais) (Registro, error) {
	var r Registro
	var fiscal, refFiscal string
	err := row.Scan(&r.ID, &r.ComprobanteID, &r.Libro, &r.Anio, &r.Mes, &r.Subdiario, &r.Comprobante, &r.Anulado,
		&r.FechaEmision, &r.FechaVenc, &r.TipoDoc, &fiscal, &r.Serie, &r.Numero, &r.AnexoTipo, &r.AnexoCodigo,
		&r.DocIdentidadTipo, &r.DocIdentidad, &r.RazonSocial, &r.Columna, &r.Moneda, &r.TipoCambio, &r.Exportacion,
		&r.Base, &r.IGV, &r.NoGravado, &r.ISC, &r.ICBPER, &r.Otros, &r.Total, &r.RefFecha, &r.RefTipo, &refFiscal, &r.RefSerie,
		&r.RefNumero, &r.DetraccionNumero, &r.DetraccionFecha, &r.Origen, &r.Validez, &r.ValidezDetalle)
	if err != nil {
		return r, err
	}
	r.TipoFiscal = pais.TipoComprobante(fiscal)
	r.RefTipoFiscal = pais.TipoComprobante(refFiscal)
	if refFiscal == "" && r.RefTipo != "" {
		r.RefTipoFiscal = pais.TipoComprobante(r.RefTipo) // the reference may already hold the fiscal code
	}
	for _, t := range []*time.Time{&r.FechaVenc, &r.RefFecha, &r.DetraccionFecha} {
		if t.Year() == 1 {
			*t = time.Time{}
		}
	}
	return r, nil
}

// Registros lists one month of a register in voucher order.
func (s *Service) Registros(ctx context.Context, empresa int, libro string, anio, mes int) ([]Registro, RegistroTotales, error) {
	var tot RegistroTotales
	pais, err := s.Pais(ctx, empresa)
	if err != nil {
		return nil, tot, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+registroCols+` `+registroFrom+`
		WHERE r.empresa_id=$1 AND r.libro=$2 AND r.anio=$3 AND r.mes=$4
		ORDER BY c.subdiario, c.numero`, empresa, libro, anio, mes)
	if err != nil {
		return nil, tot, err
	}
	defer rows.Close()
	var out []Registro
	for rows.Next() {
		r, err := scanRegistro(rows, pais)
		if err != nil {
			return nil, tot, err
		}
		out = append(out, r)
		tot.add(r)
	}
	return out, tot, rows.Err()
}

func (s *Service) Registro(ctx context.Context, empresa int, id int64) (*Registro, error) {
	pais, err := s.Pais(ctx, empresa)
	if err != nil {
		return nil, err
	}
	r, err := scanRegistro(s.pool.QueryRow(ctx, `SELECT `+registroCols+` `+registroFrom+` WHERE r.empresa_id=$1 AND r.id=$2`, empresa, id), pais)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Service) RegistroDeComprobante(ctx context.Context, empresa int, comprobante int64) (*Registro, error) {
	pais, err := s.Pais(ctx, empresa)
	if err != nil {
		return nil, err
	}
	r, err := scanRegistro(s.pool.QueryRow(ctx, `SELECT `+registroCols+` `+registroFrom+` WHERE r.empresa_id=$1 AND r.comprobante_id=$2`,
		empresa, comprobante), pais)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// SaveRegistro stores a document edited by hand; it is no longer
// regenerated from its voucher afterwards.
func (s *Service) SaveRegistro(ctx context.Context, empresa int, r Registro) error {
	return s.saveRegistro(ctx, empresa, r, OrigenManual)
}

// RegistroDesdeDocumento replaces the register entry derived from a voucher
// with the exact amounts of the electronic document that originated it.
func (s *Service) RegistroDesdeDocumento(ctx context.Context, empresa int, comprobante int64, r Registro) error {
	actual, err := s.RegistroDeComprobante(ctx, empresa, comprobante)
	if err != nil {
		return err
	}
	if actual == nil {
		return ValidationError{"el comprobante no generó documento en el registro"}
	}
	r.ID = actual.ID
	return s.saveRegistro(ctx, empresa, r, OrigenCPE)
}

func (s *Service) saveRegistro(ctx context.Context, empresa int, r Registro, origen string) error {
	pais, err := s.Pais(ctx, empresa)
	if err != nil {
		return err
	}
	var errs ValidationError
	r.TipoDoc = strings.ToUpper(strings.TrimSpace(r.TipoDoc))
	r.Serie = strings.ToUpper(strings.TrimSpace(r.Serie))
	r.Numero = strings.TrimSpace(r.Numero)
	r.DocIdentidad = strings.TrimSpace(r.DocIdentidad)
	if r.FechaEmision.IsZero() {
		errs = append(errs, "fecha de emisión requerida")
	}
	if r.TipoDoc == "" || r.Numero == "" {
		errs = append(errs, "tipo y número de documento requeridos")
	}
	if r.Columna != "1" && r.Columna != "2" && r.Columna != "3" {
		r.Columna = "1"
	}
	if r.DocIdentidadTipo == pais.Registro().TipoDocIDFiscal && !pais.IDFiscalValido(r.DocIdentidad) {
		errs = append(errs, "el número de identificación fiscal del documento no es válido")
	}
	if sum := r.Exportacion + r.Base + r.IGV + r.NoGravado + r.ISC + r.ICBPER + r.Otros; sum != r.Total {
		errs = append(errs, fmt.Sprintf("el total %s no coincide con la suma de columnas %s", r.Total.Display(), sum.Display()))
	}
	if len(errs) > 0 {
		return errs
	}
	tag, err := s.pool.Exec(ctx, `UPDATE registros SET fecha_emision=$3, fecha_venc=$4, tipo_doc=$5, serie=$6, numero=$7,
			doc_identidad_tipo=$8, doc_identidad=$9, razon_social=$10, columna=$11, exportacion=$12, base=$13, igv=$14,
			no_gravado=$15, isc=$16, icbper=$17, otros=$18, total=$19, ref_fecha=$20, ref_tipo=$21, ref_serie=$22,
			ref_numero=$23, detraccion_numero=$24, detraccion_fecha=$25, origen=$26, validez='', validez_detalle='', validado=NULL
		WHERE empresa_id=$1 AND id=$2`,
		empresa, r.ID, r.FechaEmision, nullTime(r.FechaVenc), r.TipoDoc, r.Serie, r.Numero, r.DocIdentidadTipo, r.DocIdentidad,
		r.RazonSocial, r.Columna, r.Exportacion, r.Base, r.IGV, r.NoGravado, r.ISC, r.ICBPER, r.Otros, r.Total,
		nullTime(r.RefFecha), r.RefTipo, r.RefSerie, r.RefNumero, r.DetraccionNumero, nullTime(r.DetraccionFecha), origen)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ValidationError{"el documento no existe"}
	}
	return nil
}

// libroDeSubdiario tells whether a subdiario feeds a register, judging by
// its name, as subdiarios carry no explicit flag.
func libroDeSubdiario(descripcion string) string {
	d := strings.ToUpper(descripcion)
	switch {
	case strings.Contains(d, "VENTA") && strings.Contains(d, "REGISTRO"):
		return "V"
	case strings.Contains(d, "COMPRA") && strings.Contains(d, "REGISTRO"), strings.Contains(d, "HONORARIO"):
		return "C"
	}
	return ""
}

// syncRegistro derives the register document of a voucher from its lines:
// the receivable/payable line gives the document and the total, the IGV
// lines give the tax. Documents imported or edited by hand are
// left alone; it returns a warning when no document line is found.
func (s *Service) syncRegistro(ctx context.Context, tx pgx.Tx, empresa int, vid int64, in VoucherInput, lines []Line, anio, mes int) (string, error) {
	var desc string
	tx.QueryRow(ctx, `SELECT descripcion FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3`, empresa, TablaSubdiarios, in.Subdiario).Scan(&desc)
	libro := libroDeSubdiario(desc)
	if libro == "" || mes == 0 {
		return "", nil
	}
	var origen string
	err := tx.QueryRow(ctx, `SELECT origen FROM registros WHERE comprobante_id=$1`, vid).Scan(&origen)
	if err == nil && (origen == OrigenImportado || origen == OrigenManual || origen == OrigenCPE) {
		return "", nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	pais, err := paisDe(ctx, tx, empresa)
	if err != nil {
		return "", err
	}
	reglas := pais.Registro()
	prefixes := reglas.CuentasPorPagar
	sign := map[string]money.Amount{"H": 1, "D": -1} // a purchase is a credit to the payable
	igvSign := map[string]money.Amount{"D": 1, "H": -1}
	if libro == "V" {
		prefixes = reglas.CuentasPorCobrar
		sign = map[string]money.Amount{"D": 1, "H": -1}
		igvSign = map[string]money.Amount{"H": 1, "D": -1}
	}
	var doc *Line
	var igv money.Amount
	for i := range lines {
		l := &lines[i]
		if l.Automatica {
			continue
		}
		if reglas.CuentaImpuesto != "" && strings.HasPrefix(l.Cuenta, reglas.CuentaImpuesto) {
			igv += igvSign[l.DH] * l.ImporteMN
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(l.Cuenta, p) && l.NumDoc != "" && (doc == nil || l.ImporteMN > doc.ImporteMN) {
				doc = l
			}
		}
	}
	if doc == nil {
		if _, err := tx.Exec(ctx, `DELETE FROM registros WHERE comprobante_id=$1 AND origen='auto'`, vid); err != nil {
			return "", err
		}
		return "El comprobante no tiene una línea de cuenta por " + map[string]string{"C": "pagar", "V": "cobrar"}[libro] +
			" con documento; no se registró en el libro.", nil
	}

	total := sign[doc.DH] * doc.ImporteMN
	base, noGravado := money.Amount(0), total-igv
	if igv != 0 && reglas.TasaImpuesto > 0 {
		base = igv.Div(reglas.TasaImpuesto) // base = tax / rate
		noGravado = total - igv - base
		if noGravado >= -2 && noGravado <= 2 { // rounding cents belong to the base
			base += noGravado
			noGravado = 0
		}
	}
	serie, numero := "", doc.NumDoc
	if i := strings.LastIndex(doc.NumDoc, "-"); i > 0 {
		serie, numero = doc.NumDoc[:i], strings.TrimLeft(doc.NumDoc[i+1:], "0")
		if numero == "" {
			numero = "0"
		}
	}
	emision := doc.FechaDoc
	if emision.IsZero() {
		emision = in.Fecha
	}
	var razon, ruc string
	tx.QueryRow(ctx, `SELECT descripcion, ruc FROM anexos WHERE empresa_id=$1 AND tipo=$2 AND codigo=$3`, empresa, doc.AnexoTipo, doc.AnexoCodigo).Scan(&razon, &ruc)
	if ruc == "" {
		ruc = doc.AnexoCodigo
	}
	_, err = tx.Exec(ctx, `INSERT INTO registros (empresa_id, comprobante_id, libro, anio, mes, fecha_emision, fecha_venc, tipo_doc, serie,
			numero, anexo_tipo, anexo_codigo, doc_identidad_tipo, doc_identidad, razon_social, moneda, tipo_cambio, base, igv,
			no_gravado, total, origen)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,'auto')
		ON CONFLICT (comprobante_id) DO UPDATE SET libro=EXCLUDED.libro, anio=EXCLUDED.anio, mes=EXCLUDED.mes,
			fecha_emision=EXCLUDED.fecha_emision, fecha_venc=EXCLUDED.fecha_venc, tipo_doc=EXCLUDED.tipo_doc, serie=EXCLUDED.serie,
			numero=EXCLUDED.numero, anexo_tipo=EXCLUDED.anexo_tipo, anexo_codigo=EXCLUDED.anexo_codigo,
			doc_identidad_tipo=EXCLUDED.doc_identidad_tipo, doc_identidad=EXCLUDED.doc_identidad, razon_social=EXCLUDED.razon_social,
			moneda=EXCLUDED.moneda, tipo_cambio=EXCLUDED.tipo_cambio, base=EXCLUDED.base, igv=EXCLUDED.igv,
			no_gravado=EXCLUDED.no_gravado, total=EXCLUDED.total, validez='', validez_detalle='', validado=NULL`,
		empresa, vid, libro, anio, mes, emision, nullTime(doc.FechaVen), doc.TipoDoc, serie, numero, doc.AnexoTipo, doc.AnexoCodigo,
		pais.TipoIDFiscal(ruc), ruc, razon, in.Moneda, in.TipoCambio, base, igv, noGravado, total)
	return "", err
}
