package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

var tipoDocDefecto = map[string]string{cpe.Factura: "FT", cpe.Boleta: "BV", cpe.NotaCredito: "NC", cpe.NotaDebito: "ND"}

// GenerarAsiento posts the provision entry of a sent voucher that has none
// (its setup was incomplete at emission) or rebuilds the existing one.
// cuentas replaces the sales account of each item, by position; only the
// accounting changes, the voucher sent to SUNAT stays as it was.
func (s *Service) GenerarAsiento(ctx context.Context, empresa, usuario int, id int64, cuentas []string) (string, error) {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado != Aceptado && d.Estado != Pendiente {
		return "", contab.ValidationError{"solo los comprobantes aceptados o pendientes llevan asiento"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	v := d.Datos
	for i := range v.Items {
		if i < len(cuentas) {
			v.Items[i].CuentaVentas = strings.TrimSpace(cuentas[i])
		}
	}
	if err := s.validarCuentasVentas(ctx, empresa, cfg, v); err != nil {
		return "", err
	}
	datos, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cpe SET datos=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, datos); err != nil {
		return "", err
	}
	var existente int64
	if d.ComprobanteID != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1 AND empresa_id=$2`, d.ComprobanteID, empresa).Scan(&estado)
		if estado == "V" { // an annulled entry is replaced by a new one
			existente = d.ComprobanteID
		}
	}
	return s.provision(ctx, empresa, usuario, id, cfg, v, existente)
}

// validarCuentasVentas checks the sales account of every item: it must take
// entries and carry no annex or document control, which belong to the
// receivable line.
func (s *Service) validarCuentasVentas(ctx context.Context, empresa int, cfg Config, v cpe.Comprobante) error {
	var errs contab.ValidationError
	vistas := map[string]bool{}
	anticipos := cfg.CtaAnticipos
	if anticipos == "" {
		s.pool.QueryRow(ctx, `SELECT cta_anticipos FROM facturacion_config WHERE empresa_id=$1`, empresa).Scan(&anticipos)
	}
	for i, it := range v.Items {
		cuenta := or(it.CuentaVentas, cfg.CtaVentas)
		if cuenta == "" || vistas[cuenta] || cuenta == anticipos {
			continue // an item posted to the advances account invoices an advance: the entry gives it the customer
		}
		vistas[cuenta] = true
		var imputable, activo bool
		var tipoAnexo, nivel string
		err := s.pool.QueryRow(ctx, `SELECT imputable, activo, tipo_anexo, nivel_saldo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`,
			empresa, cuenta).Scan(&imputable, &activo, &tipoAnexo, &nivel)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			errs = append(errs, fmt.Sprintf("ítem %d: la cuenta de ventas %s no existe en el plan de cuentas", i+1, cuenta))
		case err != nil:
			return err
		case !imputable || !activo:
			errs = append(errs, fmt.Sprintf("ítem %d: la cuenta de ventas %s no admite movimiento", i+1, cuenta))
		case tipoAnexo != "" || nivel == "3":
			errs = append(errs, fmt.Sprintf("ítem %d: la cuenta %s se controla por anexo o documento (como las cuentas por cobrar); "+
				"use una cuenta de ingresos, por ejemplo de la clase 70", i+1, cuenta))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// provision posts the sales entry of an issued voucher: receivable against
// sales and taxes (reversed for a credit note), in the sales subdiario, so
// the sales register and its PLE get the document too. Missing setup is
// reported as a notice; the voucher stays issued either way. existente,
// when not zero, is the entry to rebuild.
func (s *Service) provision(ctx context.Context, empresa, usuario int, id int64, cfg Config, v cpe.Comprobante, existente int64) (string, error) {
	if cfg.Subdiario == "" || cfg.CtaIGV == "" || cfg.CtaVentas == "" || cfg.CtaCobrarMN == "" {
		return "No se generó el asiento: complete el subdiario y las cuentas en la configuración de facturación.", nil
	}
	moneda := map[string]string{"PEN": "MN", "USD": "US"}[v.Moneda]
	if moneda == "" {
		return "No se generó el asiento: la contabilidad solo lleva soles y dólares.", nil
	}
	cobrar := cfg.CtaCobrarMN
	if moneda == "US" && cfg.CtaCobrarME != "" {
		cobrar = cfg.CtaCobrarME
	}
	fecha, _ := time.Parse("2006-01-02", v.FechaEmision)
	amt := func(s string) money.Amount {
		a, _ := money.ParseAmount(s)
		return a
	}
	t := v.Totales

	// customer as an annex of the receivable account
	var tipoAnexo string
	var exigeVenc bool
	s.pool.QueryRow(ctx, `SELECT tipo_anexo, requiere_venc FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cobrar).Scan(&tipoAnexo, &exigeVenc)
	anexo, err := s.anexoDeCliente(ctx, empresa, cobrar, v)
	if err != nil {
		return "", err
	}
	var tipoDoc string
	s.pool.QueryRow(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND codigo_fiscal=$3 ORDER BY clave LIMIT 1`,
		empresa, contab.TablaTiposDocumento, v.Tipo).Scan(&tipoDoc)
	if tipoDoc == "" {
		tipoDoc = tipoDocDefecto[v.Tipo]
	}
	// a credit note of an advance's voucher settles that advance: its line
	// in the advances account carries the voucher's document
	anticipoTipo, anticipoNum := tipoDoc, fmt.Sprintf("%s-%d", v.Serie, v.Numero)
	if v.Tipo == cpe.NotaCredito && v.RefSerie != "" {
		anticipoTipo, anticipoNum = "", fmt.Sprintf("%s-%d", v.RefSerie, v.RefNumero)
		s.pool.QueryRow(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND codigo_fiscal=$3 ORDER BY clave LIMIT 1`,
			empresa, contab.TablaTiposDocumento, v.RefTipo).Scan(&anticipoTipo)
		if anticipoTipo == "" {
			anticipoTipo = tipoDocDefecto[v.RefTipo]
		}
	}
	numDoc := fmt.Sprintf("%s-%d", v.Serie, v.Numero)
	vence := time.Time{}
	if v.FechaVencimiento != "" {
		vence, _ = time.Parse("2006-01-02", v.FechaVencimiento)
	}
	if n := len(v.Cuotas); n > 0 {
		vence, _ = time.Parse("2006-01-02", v.Cuotas[n-1].Fecha)
	}
	if vence.IsZero() && exigeVenc {
		vence = fecha // a cash sale is due when issued
	}

	// a sale debits the receivable; a credit note reverses every line
	debe, haber := "D", "H"
	if v.Tipo == cpe.NotaCredito {
		debe, haber = "H", "D"
	}
	total := amt(t.Total)
	if t.TotalConPercepcion != "" {
		total = amt(t.TotalConPercepcion)
	}
	var lines []contab.LineInput
	if total != 0 { // a voucher paid in full by advances leaves nothing to collect
		lines = append(lines, contab.LineInput{Cuenta: cobrar, AnexoCodigo: anexo, DH: debe, Importe: total, TipoDoc: tipoDoc, NumDoc: numDoc,
			FechaDoc: fecha, FechaVen: vence, Glosa: recortar(v.ClienteNombre, 30)})
	}
	// sales by account and the cost centre of the item's area
	type cuentaCentro struct{ cuenta, centro string }
	ventas := map[cuentaCentro]money.Amount{}
	add := func(cuenta string, dh string, a money.Amount, glosa string) {
		if a > 0 {
			lines = append(lines, contab.LineInput{Cuenta: cuenta, DH: dh, Importe: a, Glosa: glosa})
		}
	}
	add(cfg.CtaIGV, haber, amt(t.IGV), "IGV")
	if t.Percepcion != "" {
		add(or(cfg.CtaPercepcion, cfg.CtaIGV), haber, amt(t.Percepcion), "PERCEPCION")
	}
	add(or(cfg.CtaISC, cfg.CtaVentas), haber, amt(t.ISC), "ISC")
	add(or(cfg.CtaICBPER, cfg.CtaVentas), haber, amt(t.Bolsas), "ICBPER")
	add(or(cfg.CtaOtrosCargos, cfg.CtaVentas), haber, amt(t.OtrosCargos), "OTROS CARGOS")
	// an advance invoiced, or deducted, moves the advances account with the
	// customer and the advance's document, so each one is settled
	var anticipo money.Amount
	var anexoAnticipo string
	if cfg.CtaAnticipos != "" {
		if anexoAnticipo, err = s.anexoDeCliente(ctx, empresa, cfg.CtaAnticipos, v); err != nil {
			return "", err
		}
	}
	for _, it := range v.Items {
		if cpe.EsGratuito(it) {
			continue // free transfers have no sales amount
		}
		switch {
		case it.AnticipoRegularizacion && cfg.CtaAnticipos != "":
			lines = append(lines, contab.LineInput{Cuenta: cfg.CtaAnticipos, AnexoCodigo: anexoAnticipo, DH: debe, Importe: amt(it.Subtotal),
				TipoDoc: tipoDoc, NumDoc: fmt.Sprintf("%s-%d", it.AnticipoSerie, it.AnticipoNumero), FechaDoc: fecha, FechaVen: fecha,
				Glosa: recortar("ANTICIPO APLICADO", 30)})
		case it.AnticipoRegularizacion:
			anticipo += amt(it.Subtotal)
		case cfg.CtaAnticipos != "" && it.CuentaVentas == cfg.CtaAnticipos:
			lines = append(lines, contab.LineInput{Cuenta: cfg.CtaAnticipos, AnexoCodigo: anexoAnticipo, DH: haber, Importe: amt(it.Subtotal),
				TipoDoc: anticipoTipo, NumDoc: anticipoNum, FechaDoc: fecha, FechaVen: fecha, Glosa: recortar("ANTICIPO "+v.ClienteNombre, 30)})
		default:
			ventas[cuentaCentro{or(it.CuentaVentas, cfg.CtaVentas), it.CentroCosto}] += amt(it.Subtotal)
		}
	}
	ventas[cuentaCentro{cuenta: cfg.CtaVentas}] -= amt(v.DescuentoGlobal)
	claves := make([]cuentaCentro, 0, len(ventas))
	for k := range ventas {
		claves = append(claves, k)
	}
	sort.Slice(claves, func(i, j int) bool {
		return claves[i].cuenta < claves[j].cuenta || claves[i].cuenta == claves[j].cuenta && claves[i].centro < claves[j].centro
	})
	for _, k := range claves {
		a := ventas[k]
		if a < 0 {
			return "No se generó el asiento: el descuento global supera las ventas de la cuenta " + k.cuenta + ".", nil
		}
		if a > 0 {
			lines = append(lines, contab.LineInput{Cuenta: k.cuenta, CentroCosto: k.centro, DH: haber, Importe: a, Glosa: "VENTAS"})
		}
	}
	add(cfg.CtaVentas, debe, anticipo, "ANTICIPO APLICADO")

	in := contab.VoucherInput{ID: existente, Subdiario: cfg.Subdiario, Fecha: fecha, Moneda: moneda, Conversion: contab.ConvVenta,
		Glosa: recortar(fmt.Sprintf("%s %s %s", tipoDoc, numDoc, v.ClienteNombre), 40), Lines: lines}
	if v.TipoCambio != "" {
		if tc, err := money.ParseRate(v.TipoCambio); err == nil && tc > 0 {
			in.Conversion, in.TipoCambio = contab.ConvEspecial, tc
		}
	}
	vid, aviso, err := s.contab.SaveWithNotice(ctx, empresa, usuario, in)
	var verr contab.ValidationError
	if errors.As(err, &verr) {
		return "No se generó el asiento: " + verr.Error() + ". Regístrelo a mano o corrija la configuración.", nil
	}
	if err != nil {
		return "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cpe SET comprobante_id=$3 WHERE id=$1 AND empresa_id=$2`, id, empresa, vid); err != nil {
		return "", err
	}
	if aviso == "" || total == 0 { // paid by advances: no receivable line, still a sale of the register
		if err := s.registroExacto(ctx, empresa, vid, v, tipoDoc, anexo, tipoAnexo, vence); err != nil {
			aviso = "El registro de ventas quedó con los importes del asiento: " + err.Error()
		}
	}
	hecho := "Asiento de provisión generado. "
	if existente != 0 {
		hecho = "Asiento de provisión actualizado. "
	}
	return strings.TrimSpace(hecho + aviso), nil
}

// registroExacto stores the sales register entry with the voucher's own
// amounts (exempt, unaffected, export, ISC, ICBPER), in soles.
func (s *Service) registroExacto(ctx context.Context, empresa int, vid int64, v cpe.Comprobante, tipoDoc, anexo, tipoAnexo string, vence time.Time) error {
	tc := money.Rate(1_000_000)
	if v.Moneda != "PEN" {
		r, err := money.ParseRate(v.TipoCambio)
		if err != nil || r <= 0 {
			return errors.New("sin tipo de cambio")
		}
		tc = r
	}
	signo := money.Amount(1)
	if v.Tipo == cpe.NotaCredito {
		signo = -1
	}
	mn := func(s string) money.Amount {
		a, _ := money.ParseAmount(s)
		return signo * a.Mul(tc)
	}
	t := v.Totales
	r := contab.Registro{
		FechaEmision: mustDate(v.FechaEmision), FechaVenc: vence, TipoDoc: tipoDoc, Serie: v.Serie, Numero: fmt.Sprint(v.Numero),
		AnexoTipo: tipoAnexo, AnexoCodigo: anexo, DocIdentidadTipo: map[bool]string{true: "0", false: v.ClienteTipoDoc}[v.ClienteTipoDoc == "-"],
		DocIdentidad: v.ClienteDoc, RazonSocial: v.ClienteNombre, Columna: "1", Moneda: map[string]string{"PEN": "MN", "USD": "US"}[v.Moneda],
		TipoCambio: tc, Base: mn(t.Gravada), IGV: mn(t.IGV), ISC: mn(t.ISC), ICBPER: mn(t.Bolsas), Otros: mn(t.OtrosCargos),
	}
	if cpe.EsExportacion(v.Operacion) {
		r.Exportacion = mn(t.Inafecta)
		r.NoGravado = mn(t.Exonerada)
	} else {
		r.NoGravado = mn(t.Exonerada) + mn(t.Inafecta)
	}
	r.Total = r.Exportacion + r.Base + r.IGV + r.NoGravado + r.ISC + r.ICBPER + r.Otros
	if v.Tipo == cpe.NotaCredito || v.Tipo == cpe.NotaDebito {
		r.RefTipo = tipoDocDefecto[v.RefTipo]
		r.RefSerie, r.RefNumero = v.RefSerie, fmt.Sprint(v.RefNumero)
		s.pool.QueryRow(ctx, `SELECT fecha_emision FROM cpe WHERE empresa_id=$1 AND tipo=$2 AND serie=$3 AND numero=$4`,
			empresa, v.RefTipo, v.RefSerie, v.RefNumero).Scan(&r.RefFecha)
	}
	return s.contab.RegistroDesdeDocumento(ctx, empresa, vid, r)
}

func mustDate(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func recortar(s string, n int) string {
	r := []rune(strings.ToUpper(strings.TrimSpace(s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// anexoDeCliente is the voucher's customer as an annex of an account that
// keeps them (registered if new): its document, or VARIOS without one.
// Empty when the account keeps no annexes.
func (s *Service) anexoDeCliente(ctx context.Context, empresa int, cuenta string, v cpe.Comprobante) (string, error) {
	var tipoAnexo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&tipoAnexo)
	if tipoAnexo == "" {
		return "", nil
	}
	anexo, ruc, nombre := v.ClienteDoc, v.ClienteDoc, v.ClienteNombre
	if v.ClienteTipoDoc == "-" || anexo == "" || anexo == "-" {
		anexo, ruc, nombre = "VARIOS", "", "CLIENTES VARIOS"
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, direccion, email) VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (empresa_id, tipo, codigo) DO UPDATE SET direccion=COALESCE(NULLIF(EXCLUDED.direccion,''), anexos.direccion),
			email=COALESCE(NULLIF(EXCLUDED.email,''), anexos.email)`,
		empresa, tipoAnexo, anexo, strings.ToUpper(nombre), ruc, v.ClienteDireccion, v.ClienteEmail); err != nil {
		return "", err
	}
	return anexo, nil
}
