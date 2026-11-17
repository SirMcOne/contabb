package compras

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- cuentas bancarias y archivos de pago ----

// BancoNacion is the SUNAT code of the Banco de la Nación, where the SPOT
// accounts are.
const BancoNacion = "018"

// Banco is a financial entity of SUNAT's table (entidad_financiera); its
// code is the first three digits of a CCI.
type Banco struct{ Codigo, Nombre string }

// Bancos lists the active financial entities.
func (s *Service) Bancos(ctx context.Context) ([]Banco, error) {
	rows, err := s.pool.Query(ctx, `SELECT clave, descripcion FROM laboral_tablas WHERE pais='PE' AND tabla='entidad_financiera' AND activo
		ORDER BY clave`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Banco])
}

func (s *Service) nombreBanco(ctx context.Context, codigo string) string {
	var n string
	s.pool.QueryRow(ctx, `SELECT descripcion FROM laboral_tablas WHERE pais='PE' AND tabla='entidad_financiera' AND clave=$1`, codigo).Scan(&n)
	return n
}

// TiposCuenta are the kinds of a supplier's account.
var TiposCuenta = map[string]string{"corriente": "Corriente", "ahorros": "Ahorros", "detracciones": "Detracciones (Banco de la Nación)"}

// CuentaProveedor is a supplier's bank account.
type CuentaProveedor struct {
	ID           int
	ProveedorDoc string
	Banco        string
	BancoNombre  string
	Tipo         string
	Moneda       string // MN or US
	Numero, CCI  string
	Principal    bool
}

// soloDigitos drops the spaces and dashes a number is written with.
func soloDigitos(s string) string {
	return strings.NewReplacer(" ", "", "-", "", ".", "").Replace(strings.TrimSpace(s))
}

func esNumero(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// revisarCCI checks a CCI: 20 digits that start with the bank's code.
func revisarCCI(cci, banco string) string {
	if cci == "" {
		return ""
	}
	if len(cci) != 20 || !esNumero(cci) {
		return "el CCI tiene 20 dígitos"
	}
	if cci[:3] != banco {
		return "el CCI empieza con el código del banco (" + banco + ")"
	}
	return ""
}

// CuentasProveedor lists a supplier's accounts: the SPOT one first, then
// by currency with the main one first.
func (s *Service) CuentasProveedor(ctx context.Context, empresa int, doc string) ([]CuentaProveedor, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.proveedor_doc, c.banco, COALESCE(b.descripcion, ''), c.tipo, c.moneda, c.numero, c.cci, c.principal
		FROM proveedor_cuentas c LEFT JOIN laboral_tablas b ON b.pais='PE' AND b.tabla='entidad_financiera' AND b.clave=c.banco
		WHERE c.empresa_id=$1 AND c.proveedor_doc=$2
		ORDER BY c.tipo <> 'detracciones', c.moneda, NOT c.principal, c.id`, empresa, doc)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CuentaProveedor])
}

// GuardarCuentaProveedor adds an account to a supplier. A SPOT account is
// the 11 digits of the Banco de la Nación's, in soles; the main account of
// a currency is the only one.
func (s *Service) GuardarCuentaProveedor(ctx context.Context, empresa int, c CuentaProveedor) error {
	c.ProveedorDoc = strings.TrimSpace(c.ProveedorDoc)
	c.Numero, c.CCI = soloDigitos(c.Numero), soloDigitos(c.CCI)
	var errs contab.ValidationError
	if c.ProveedorDoc == "" {
		errs = append(errs, "falta el documento del proveedor")
	}
	if c.Tipo == "detracciones" {
		c.Banco, c.Moneda, c.CCI, c.Principal = BancoNacion, "MN", "", false
		if len(c.Numero) != 11 || !esNumero(c.Numero) {
			errs = append(errs, "la cuenta de detracciones del Banco de la Nación tiene 11 dígitos")
		}
	} else {
		switch {
		case TiposCuenta[c.Tipo] == "":
			errs = append(errs, "elija el tipo de cuenta")
		case s.nombreBanco(ctx, c.Banco) == "":
			errs = append(errs, "elija el banco")
		}
		if c.Moneda != "MN" && c.Moneda != "US" {
			errs = append(errs, "la moneda es soles o dólares")
		}
		if len(c.Numero) < 6 || len(c.Numero) > 20 || !esNumero(c.Numero) {
			errs = append(errs, "escriba el número de cuenta, solo con dígitos")
		}
		if m := revisarCCI(c.CCI, c.Banco); m != "" {
			errs = append(errs, m)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if c.Tipo == "detracciones" {
		var hay bool
		tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM proveedor_cuentas WHERE empresa_id=$1 AND proveedor_doc=$2 AND tipo='detracciones')`,
			empresa, c.ProveedorDoc).Scan(&hay)
		if hay {
			return contab.ValidationError{"el proveedor ya tiene su cuenta de detracciones: elimínela antes de registrar otra"}
		}
	}
	if c.Principal {
		if _, err := tx.Exec(ctx, `UPDATE proveedor_cuentas SET principal=false WHERE empresa_id=$1 AND proveedor_doc=$2 AND moneda=$3`,
			empresa, c.ProveedorDoc, c.Moneda); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO proveedor_cuentas (empresa_id, proveedor_doc, banco, tipo, moneda, numero, cci, principal)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, empresa, c.ProveedorDoc, c.Banco, c.Tipo, c.Moneda, c.Numero, c.CCI, c.Principal)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return contab.ValidationError{"esa cuenta ya está registrada"}
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EliminarCuentaProveedor deletes a supplier's account.
func (s *Service) EliminarCuentaProveedor(ctx context.Context, empresa, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM proveedor_cuentas WHERE empresa_id=$1 AND id=$2`, empresa, id)
	return err
}

// CuentaEmpresa is the bank and number of a company's account 10.
type CuentaEmpresa struct {
	Cuenta      string // of the chart
	Banco       string
	BancoNombre string
	Numero, CCI string
}

// CuentasEmpresa lists the company's bank accounts by account of the chart.
func (s *Service) CuentasEmpresa(ctx context.Context, empresa int) ([]CuentaEmpresa, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.cuenta, c.banco, COALESCE(b.descripcion, ''), c.numero, c.cci
		FROM compras_cuentas_banco c LEFT JOIN laboral_tablas b ON b.pais='PE' AND b.tabla='entidad_financiera' AND b.clave=c.banco
		WHERE c.empresa_id=$1 ORDER BY c.cuenta`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CuentaEmpresa])
}

func (s *Service) cuentaEmpresa(ctx context.Context, empresa int, cuenta string) (CuentaEmpresa, bool) {
	list, _ := s.CuentasEmpresa(ctx, empresa)
	for _, c := range list {
		if c.Cuenta == cuenta {
			return c, true
		}
	}
	return CuentaEmpresa{}, false
}

// GuardarCuentaEmpresa sets the bank and number of an account 10.
func (s *Service) GuardarCuentaEmpresa(ctx context.Context, empresa int, c CuentaEmpresa) error {
	c.Cuenta = strings.TrimSpace(c.Cuenta)
	c.Numero, c.CCI = soloDigitos(c.Numero), soloDigitos(c.CCI)
	var errs contab.ValidationError
	if !strings.HasPrefix(c.Cuenta, "10") {
		errs = append(errs, "la cuenta contable es de caja y bancos (10)")
	} else if m := s.cuentaImputable(ctx, empresa, c.Cuenta); m != "" {
		errs = append(errs, m)
	}
	if s.nombreBanco(ctx, c.Banco) == "" {
		errs = append(errs, "elija el banco")
	}
	if len(c.Numero) < 6 || len(c.Numero) > 20 || !esNumero(c.Numero) {
		errs = append(errs, "escriba el número de cuenta, solo con dígitos")
	}
	if m := revisarCCI(c.CCI, c.Banco); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO compras_cuentas_banco (empresa_id, cuenta, banco, numero, cci) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (empresa_id, cuenta) DO UPDATE SET banco=EXCLUDED.banco, numero=EXCLUDED.numero, cci=EXCLUDED.cci`,
		empresa, c.Cuenta, c.Banco, c.Numero, c.CCI)
	return err
}

// EliminarCuentaEmpresa forgets the bank of an account 10.
func (s *Service) EliminarCuentaEmpresa(ctx context.Context, empresa int, cuenta string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM compras_cuentas_banco WHERE empresa_id=$1 AND cuenta=$2`, empresa, cuenta)
	return err
}

// Abono is what a payment batch transfers to a supplier: the net of its
// documents into its account of the paying bank or, if it has none, into
// its main account by CCI (an interbank transfer).
type Abono struct {
	Doc, Nombre   string
	Importe       money.Amount
	Cuenta        CuentaProveedor
	Interbancaria bool
	Problema      string // why it cannot go in a bank file
}

// Abonos works out the transfers of a payment batch, by supplier.
func (s *Service) Abonos(ctx context.Context, empresa int, p Programacion) ([]Abono, CuentaEmpresa, bool, error) {
	cargo, hayCargo := s.cuentaEmpresa(ctx, empresa, p.CuentaCaja)
	var out []Abono
	idx := map[string]int{}
	for _, l := range p.Lineas {
		i, ok := idx[l.Anexo]
		if !ok {
			i = len(out)
			idx[l.Anexo] = i
			out = append(out, Abono{Doc: l.Anexo, Nombre: l.Proveedor})
		}
		out[i].Importe += l.Neto()
	}
	for i := range out {
		a := &out[i]
		cuentas, err := s.CuentasProveedor(ctx, empresa, a.Doc)
		if err != nil {
			return nil, cargo, hayCargo, err
		}
		var mismo, principal, unica *CuentaProveedor
		n := 0
		for j := range cuentas {
			c := &cuentas[j]
			if c.Tipo == "detracciones" || c.Moneda != p.Moneda {
				continue
			}
			n++
			unica = c
			if hayCargo && c.Banco == cargo.Banco && mismo == nil {
				mismo = c
			}
			if c.Principal {
				principal = c
			}
		}
		if principal == nil && n == 1 {
			principal = unica
		}
		switch {
		case mismo != nil:
			a.Cuenta = *mismo
		case principal != nil && principal.CCI != "":
			a.Cuenta, a.Interbancaria = *principal, true
		case n == 0:
			a.Problema = fmt.Sprintf("no tiene cuenta en %s", map[string]string{"MN": "soles", "US": "dólares"}[p.Moneda])
		case principal == nil:
			a.Problema = "tiene varias cuentas en otros bancos: marque la principal"
		default:
			a.Problema = "su cuenta principal es de otro banco y no tiene CCI"
		}
	}
	return out, cargo, hayCargo, nil
}

// ---- archivo de depósito masivo de detracciones (SUNAT) ----

// ascii writes a text in plain uppercase ASCII, as the fixed-width files
// of SUNAT and the banks take it.
func ascii(s string) string {
	s, _, _ = transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s)
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if r < 32 || r > 126 {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ancho fits a text to a width: cut, or padded with spaces on the right.
func ancho(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s + strings.Repeat(" ", n-len(s))
}

// ceros writes a number with leading zeros, keeping its last n digits.
func ceros(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return strings.Repeat("0", n-len(s)) + s
}

// ArchivoDetracciones makes SUNAT's mass deposit file of the SPOT deposits
// of an approved or paid batch, to pay them online as an acquirer (case 1
// of SUNAT's instructions: a 68-byte header and 107-byte records, whole
// soles). The batch keeps its file's number (AANNNN, by year), so making
// it again gives the same file.
func (s *Service) ArchivoDetracciones(ctx context.Context, empresa int, id int64, hoy time.Time) (string, []byte, error) {
	p, err := s.Programacion(ctx, empresa, id)
	if err != nil {
		return "", nil, err
	}
	if p.Estado != PagoAprobada && p.Estado != PagoPagada {
		return "", nil, contab.ValidationError{"el archivo de detracciones se genera de una programación aprobada"}
	}
	var ruc, nombre string
	if err := s.pool.QueryRow(ctx, `SELECT ruc, nombre FROM empresas WHERE id=$1`, empresa).Scan(&ruc, &nombre); err != nil {
		return "", nil, err
	}
	var errs contab.ValidationError
	if len(ruc) != 11 || !esNumero(ruc) {
		errs = append(errs, "la empresa no tiene un RUC válido")
	}
	var lineas []string
	var total money.Amount
	for _, l := range p.Lineas {
		if l.Detraccion == 0 {
			continue
		}
		nom := l.TipoDoc + " " + l.NumDoc + ": "
		if len(l.Anexo) != 11 || !esNumero(l.Anexo) {
			errs = append(errs, nom+"el proveedor no tiene RUC")
		}
		var cuenta string
		s.pool.QueryRow(ctx, `SELECT numero FROM proveedor_cuentas WHERE empresa_id=$1 AND proveedor_doc=$2 AND tipo='detracciones'`,
			empresa, l.Anexo).Scan(&cuenta)
		if cuenta == "" {
			errs = append(errs, nom+"registre la cuenta de detracciones del proveedor "+l.Proveedor)
		}
		if l.DetraccionCodigo == "" { // a batch scheduled before the code was kept
			l.DetraccionCodigo = s.CodigoDetraccion(ctx, empresa, Documento{Anexo: l.Anexo, TipoDoc: l.TipoDoc, NumDoc: l.NumDoc})
		}
		if TasasDetraccion[l.DetraccionCodigo] == 0 {
			errs = append(errs, nom+"falta el bien o servicio de la detracción")
		}
		if l.Detraccion%100 != 0 {
			errs = append(errs, nom+"la detracción se deposita en soles enteros")
		}
		var fiscal string
		s.pool.QueryRow(ctx, `SELECT codigo_fiscal FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3`,
			empresa, contab.TablaTiposDocumento, l.TipoDoc).Scan(&fiscal)
		switch fiscal {
		case "01", "03":
		case "08", "12": // a debit note or a till ticket goes as an invoice
			fiscal = "01"
		default:
			errs = append(errs, nom+"solo facturas, boletas, notas de débito o tickets llevan detracción")
		}
		serie, numero, _ := strings.Cut(l.NumDoc, "-")
		numero = soloDigitos(numero)
		if serie == "" || len(serie) > 4 || !esNumero(numero) {
			errs = append(errs, nom+"el número del comprobante no es serie-número")
		}
		var emision *time.Time
		s.pool.QueryRow(ctx, `SELECT min(l.fecha_doc) FROM comprobante_lineas l JOIN comprobantes c ON c.id = l.comprobante_id
			WHERE l.empresa_id=$1 AND c.estado='V' AND l.cuenta=$2 AND l.anexo_codigo=$3 AND l.tipo_doc=$4 AND l.num_doc=$5 AND l.dh='H'`,
			empresa, l.Cuenta, l.Anexo, l.TipoDoc, l.NumDoc).Scan(&emision)
		if emision == nil {
			errs = append(errs, nom+"no tiene fecha de emisión")
			continue
		}
		total += l.Detraccion
		lineas = append(lineas, "6"+ceros(l.Anexo, 11)+ancho("", 35)+ceros("", 9)+ancho(l.DetraccionCodigo, 3)+ceros(cuenta, 11)+
			ceros(fmt.Sprint(int64(l.Detraccion)), 15)+"01"+emision.Format("200601")+fiscal+ancho(ascii(serie), 4)+ceros(numero, 8))
	}
	if len(lineas) == 0 && len(errs) == 0 {
		errs = append(errs, "la programación no tiene detracciones")
	}
	if len(errs) > 0 {
		return "", nil, errs
	}
	lote := p.DetraccionLote
	if lote == "" {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return "", nil, err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7109, $1)`, empresa); err != nil {
			return "", nil, err
		}
		anio := hoy.Format("06")
		var n int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(max(substr(detraccion_lote, 3)::int), 0) + 1 FROM programaciones_pago
				WHERE empresa_id=$1 AND detraccion_lote LIKE $2 || '%'`, empresa, anio).Scan(&n); err != nil {
			return "", nil, err
		}
		if n > 9999 {
			return "", nil, contab.ValidationError{"se acabaron los números de lote del año"}
		}
		lote = fmt.Sprintf("%s%04d", anio, n)
		if _, err := tx.Exec(ctx, `UPDATE programaciones_pago SET detraccion_lote=$3 WHERE empresa_id=$1 AND id=$2`, empresa, id, lote); err != nil {
			return "", nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", nil, err
		}
	}
	cab := "*" + ruc + ancho(ascii(nombre), 35) + lote + ceros(fmt.Sprint(int64(total)), 15)
	return "D" + ruc + lote + ".txt", []byte(cab + "\r\n" + strings.Join(lineas, "\r\n") + "\r\n"), nil
}
