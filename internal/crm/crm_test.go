package crm

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	_ "contabb/internal/localization/pe"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

// setup migrates a clean database and returns the service on the web
// server's role, the licence context and a company with the full chart of
// accounts.
func setup(t *testing.T) (*Service, *contab.Service, context.Context, int) {
	t.Helper()
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;
		DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.AppRole+`') THEN CREATE ROLE `+db.AppRole+` NOLOGIN; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.40, 3.50 FROM generate_series('2026-08-01'::date, '2026-12-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	return New(pool, cs, facturacion.New(pool, cs, nil)), cs, ctx, emp
}

func cotizacion(cliente string) cpe.Comprobante {
	return cpe.Comprobante{FechaEmision: "2026-11-05", ClienteTipoDoc: "6", ClienteDoc: cliente, ClienteNombre: "CLIENTE DEL NORTE SAC",
		Moneda: "PEN", Items: []cpe.Item{{Descripcion: "Mesa de trabajo", Unidad: "NIU", Cantidad: "2", ValorUnitario: "500", TipoIGV: 1}}}
}

// TestCicloDeVenta follows a sale from the lead to the collection: the
// opportunity and its activities, the quotation and the credit check of
// its sales order, the receivable, its collection follow-up and receipt,
// and the salesperson's commission.
func TestCicloDeVenta(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	const ruc = "20100070970"
	if err := s.GuardarConfig(ctx, emp, Config{SubdiarioCobros: "03", CtaRetenciones: "601101", ValidezCotizacion: 10}); err == nil {
		t.Fatal("withholding account outside 40 accepted")
	}
	if err := s.GuardarConfig(ctx, emp, Config{SubdiarioCobros: "03", CtaRetenciones: "401141", BloquearCredito: true, ValidezCotizacion: 10}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarVendedor(ctx, emp, Vendedor{Codigo: "ana", Nombre: "Ana Torres", Comision: 250, Meta: 200000, Activo: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarCliente(ctx, emp, Cliente{Doc: ruc, Nombre: "CLIENTE DEL NORTE SAC", Limite: 150000, Dias: 30, Vendedor: "XX"}); err == nil {
		t.Fatal("unknown salesperson accepted")
	}
	if err := s.GuardarCliente(ctx, emp, Cliente{Doc: ruc, Nombre: "CLIENTE DEL NORTE SAC", Limite: 150000, Dias: 30, Vendedor: "ANA"}); err != nil {
		t.Fatal(err)
	}

	// lead, contacted by a call, turned into an opportunity
	pid, err := s.GuardarProspecto(ctx, emp, 0, Prospecto{Contacto: "Luis Rojas", RazonSocial: "CLIENTE DEL NORTE SAC", Doc: ruc,
		Origen: "Web", Vendedor: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuardarActividad(ctx, emp, 0, Actividad{Tipo: "llamada", Fecha: day("2026-11-03"), Asunto: "Primer contacto",
		ProspectoID: pid, Hecha: day("2026-11-03")}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Prospecto(ctx, emp, pid); p.Estado != ProspectoContactado {
		t.Fatalf("lead after the call: %s", p.Estado)
	}
	op, err := s.Convertir(ctx, emp, 0, pid, "", 100000, "PEN")
	if err != nil {
		t.Fatal(err)
	}
	o, _ := s.Oportunidad(ctx, emp, op)
	if o.Codigo() != "OP-00001" || o.Etapa != EtapaCalificacion || o.Probabilidad != 25 || o.Vendedor != "ANA" || o.ClienteDoc != ruc {
		t.Fatalf("opportunity: %+v", o)
	}
	if err := s.MoverOportunidad(ctx, emp, op, EtapaPerdida, ""); err == nil {
		t.Fatal("lost without a reason")
	}
	if _, err := s.GuardarActividad(ctx, emp, 0, Actividad{Tipo: "reunion", Fecha: day("2026-11-04"), Hora: "10:30", Asunto: "Demostración",
		OportunidadID: op}); err != nil {
		t.Fatal(err)
	}
	if o, _ = s.Oportunidad(ctx, emp, op); o.Pendientes != 1 {
		t.Fatalf("pending activities: %d", o.Pendientes)
	}

	// the quotation moves the opportunity to the proposal stage
	cid, err := s.GuardarCotizacion(ctx, emp, 0, Cotizacion{Datos: cotizacion(ruc), Vendedor: "ANA", OportunidadID: op})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Cotizacion(ctx, emp, cid)
	if c.Codigo() != "COT-000001" || c.Total() != 118000 || !c.Validez.Equal(day("2026-11-15")) {
		t.Fatalf("quotation: %s %s %s", c.Codigo(), c.Total().Display(), c.Validez)
	}
	// still valid whenever the test runs: the state compares it with today
	if _, err := s.pool.Exec(ctx, `UPDATE cotizaciones_venta SET validez = current_date + 30 WHERE id=$1`, cid); err != nil {
		t.Fatal(err)
	}
	if o, _ = s.Oportunidad(ctx, emp, op); o.Etapa != EtapaPropuesta || o.Probabilidad != 50 {
		t.Fatalf("opportunity after quoting: %s %d", o.Etapa, o.Probabilidad)
	}

	// a debt of S/ 1,000 leaves S/ 500 of the S/ 1,500 line: the S/ 1,180 order is refused
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo='121201'`, emp).Scan(&tipo)
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1, $2, $3, 'CLIENTE DEL NORTE SAC', $3)`,
		emp, tipo, ruc)
	venta := func(num string, fecha, vence time.Time, importe money.Amount) {
		t.Helper()
		if _, err := cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "01", Fecha: fecha, Moneda: "MN", Glosa: "VENTA " + num,
			Lines: []contab.LineInput{
				{Cuenta: "121201", AnexoCodigo: ruc, DH: "D", Importe: importe, TipoDoc: "FT", NumDoc: num, FechaDoc: fecha, FechaVen: vence},
				{Cuenta: "701111", DH: "H", Importe: importe},
			}}); err != nil {
			t.Fatal(err)
		}
	}
	venta("F001-1", day("2026-09-01"), day("2026-10-01"), 100000)
	k, ok, err := s.Cliente(ctx, emp, ruc)
	if err != nil || !ok || k.Deuda != 100000 || k.Disponible() != 50000 {
		t.Fatalf("credit: %+v %v %v", k, ok, err)
	}
	if _, _, err := s.GenerarOrden(ctx, emp, 0, cid, ""); err == nil || !strings.Contains(err.Error(), "excede la línea de crédito") {
		t.Fatalf("order over the credit line: %v", err)
	}

	// follow-up and receipt of the overdue invoice
	docs, err := s.CuentasPorCobrar(ctx, emp, FiltroCxC{Hasta: day("2026-11-05")})
	if err != nil || len(docs) != 1 || docs[0].Saldo != 100000 || docs[0].Dias != 35 || docs[0].Tramo() != 2 || docs[0].Vendedor != "ANA" {
		t.Fatalf("receivables: %+v %v", docs, err)
	}
	if err := s.GuardarGestion(ctx, emp, 0, Gestion{Fecha: day("2026-11-05"), ClienteDoc: ruc, Medio: "llamada", Resultado: "Pagará el lunes",
		CompromisoImporte: 100000}); err == nil {
		t.Fatal("promise without a date accepted")
	}
	if err := s.GuardarGestion(ctx, emp, 0, Gestion{Fecha: day("2026-11-05"), ClienteDoc: ruc, Medio: "llamada", Resultado: "Pagará el lunes",
		CompromisoFecha: day("2026-11-09"), CompromisoImporte: 100000}); err != nil {
		t.Fatal(err)
	}
	if d := s.Deudores(ctx, emp, docs); len(d) != 1 || d[0].VencidoMN != 100000 || !d[0].Compromiso.Equal(day("2026-11-09")) ||
		d[0].Cliente != "CLIENTE DEL NORTE SAC" {
		t.Fatalf("debtors: %+v", d)
	}
	l := CobroLinea{Cuenta: docs[0].Cuenta, Anexo: ruc, TipoDoc: "FT", NumDoc: "F001-1", Importe: 100000, Retencion: 3000}
	if _, _, err := s.Cobrar(ctx, emp, 0, Cobranza{Fecha: day("2026-11-09"), Moneda: "MN", CuentaCaja: "121201", Lineas: []CobroLinea{l}}); err == nil {
		t.Fatal("receipt into a receivable account accepted")
	}
	rid, _, err := s.Cobrar(ctx, emp, 0, Cobranza{Fecha: day("2026-11-09"), Moneda: "MN", CuentaCaja: "101101", Referencia: "OP 123",
		Lineas: []CobroLinea{l}})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := s.Cobranza(ctx, emp, rid)
	if r.Codigo() != "RC-000001" || r.Neto != 97000 || r.Anulada || len(r.Lineas) != 1 {
		t.Fatalf("receipt: %+v", r)
	}
	v, err := cs.Get(ctx, emp, r.ComprobanteID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range v.Lines {
		got = append(got, l.Cuenta+" "+l.DH+" "+l.Importe.String())
	}
	if strings.Join(got, ", ") != "101101 D 970.00, 401141 D 30.00, 121201 H 1000.00" {
		t.Fatalf("receipt entry: %v", got)
	}
	if docs, _ = s.CuentasPorCobrar(ctx, emp, FiltroCxC{}); len(docs) != 0 {
		t.Fatalf("receivables after the receipt: %+v", docs)
	}

	// with the debt paid the order fits the line, and wins the opportunity
	oid, aviso, err := s.GenerarOrden(ctx, emp, 0, cid, "2026-11-10")
	if err != nil || aviso != "" {
		t.Fatal(err, aviso)
	}
	if c, _ = s.Cotizacion(ctx, emp, cid); c.Estado() != CotOrdenada || c.OrdenID != oid {
		t.Fatalf("quotation after the order: %s", c.Estado())
	}
	if o, _ = s.Oportunidad(ctx, emp, op); o.Etapa != EtapaGanada || o.Probabilidad != 100 || o.Cerrada.IsZero() {
		t.Fatalf("opportunity after the order: %+v", o)
	}
	if k, _, _ = s.Cliente(ctx, emp, ruc); k.Pedidos != 118000 || k.Disponible() != 32000 {
		t.Fatalf("credit with the pending order: %+v", k)
	}
	if _, err := s.GuardarCotizacion(ctx, emp, 0, Cotizacion{ID: cid, Datos: cotizacion(ruc)}); err == nil {
		t.Fatal("ordered quotation changed")
	}
	// warning instead of refusal when credit does not block
	s.GuardarConfig(ctx, emp, Config{SubdiarioCobros: "03", CtaRetenciones: "401141", ValidezCotizacion: 10})
	if aviso, err := s.VerificarCredito(ctx, emp, ruc, 100000, 0); err != nil || !strings.Contains(aviso, "excede") {
		t.Fatalf("credit warning: %q %v", aviso, err)
	}

	// commission: the invoice exchanged from the order carries the salesperson
	if _, err := s.pool.Exec(ctx, `INSERT INTO cpe (empresa_id, tipo, serie, numero, fecha_emision, cliente_doc, cliente_nombre, moneda, total,
			estado, ambiente, datos, vendedor) VALUES
		($1, '01', 'F001', 2, '2026-11-10', $2, 'CLIENTE DEL NORTE SAC', 'PEN', 1180, 'aceptado', 'produccion',
			'{"totales": {"gravada": "1000.00", "igv": "180.00", "total": "1180.00"}}', 'ANA'),
		($1, '01', 'F001', 3, '2026-11-11', '20999999999', 'OTRO SAC', 'USD', 118, 'aceptado', 'produccion',
			'{"totales": {"gravada": "100.00", "igv": "18.00", "total": "118.00"}}', ''),
		($1, '07', 'FC01', 1, '2026-11-12', $2, 'CLIENTE DEL NORTE SAC', 'PEN', 118, 'aceptado', 'produccion',
			'{"ref_tipo": "01", "ref_serie": "F001", "ref_numero": 2, "totales": {"gravada": "100.00", "igv": "18.00", "total": "118.00"}}', ''),
		($1, '01', 'F001', 4, '2026-11-12', $2, 'CLIENTE DEL NORTE SAC', 'PEN', 1180, 'aceptado', 'beta',
			'{"totales": {"gravada": "1000.00", "igv": "180.00", "total": "1180.00"}}', '')`, emp, ruc); err != nil {
		t.Fatal(err)
	}
	com, err := s.Comisiones(ctx, emp, 2026, 11)
	if err != nil {
		t.Fatal(err)
	}
	// ANA: 1,000.00 less the 100.00 credit note; 2.5 % is 22.50, 45 % of her 2,000.00 target
	if len(com) != 2 || com[0].Vendedor.Codigo != "ANA" || com[0].Total != 90000 || com[0].Comision != 2250 || com[0].Cumplimiento != 45 ||
		len(com[0].Ventas) != 2 || com[1].Vendedor.Codigo != "" || com[1].Total != 35000 {
		t.Fatalf("commissions: %+v", com)
	}
}

// TestCobroEnDolares collects an invoice in dollars: the receivable goes out
// at its own soles (the selling rate of its date) and the cash comes in at
// the buying rate, so the receipt carries the realized exchange loss.
func TestCobroEnDolares(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	if err := s.GuardarConfig(ctx, emp, Config{SubdiarioCobros: "03", ValidezCotizacion: 10}); err != nil {
		t.Fatal(err)
	}
	ruc := "20100070970"
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo='121201'`, emp).Scan(&tipo)
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1, $2, $3, 'CLIENTE', $3)`, emp, tipo, ruc)
	if _, err := cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "01", Fecha: day("2026-09-01"), Moneda: "US", Glosa: "VENTA F001-7",
		Lines: []contab.LineInput{
			{Cuenta: "121201", AnexoCodigo: ruc, DH: "D", Importe: 10000, TipoDoc: "FT", NumDoc: "F001-7", FechaDoc: day("2026-09-01"), FechaVen: day("2026-10-01")},
			{Cuenta: "701111", DH: "H", Importe: 10000},
		}}); err != nil {
		t.Fatal(err)
	}
	docs, err := s.CuentasPorCobrar(ctx, emp, FiltroCxC{})
	if err != nil || len(docs) != 1 || docs[0].Moneda != "US" {
		t.Fatalf("documents %+v %v", docs, err)
	}
	rid, _, err := s.Cobrar(ctx, emp, 0, Cobranza{Fecha: day("2026-11-09"), Moneda: "US", CuentaCaja: "101101",
		Lineas: []CobroLinea{{Cuenta: "121201", Anexo: ruc, TipoDoc: "FT", NumDoc: "F001-7", Importe: 10000}}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Cobranza(ctx, emp, rid)
	if err != nil {
		t.Fatal(err)
	}
	v, err := cs.Get(ctx, emp, c.ComprobanteID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range v.Lines {
		if !l.Automatica {
			got = append(got, l.Cuenta+" "+l.DH+" "+l.Importe.String()+" "+l.ImporteMN.String())
		}
	}
	if strings.Join(got, ", ") != "101101 D 100.00 340.00, 121201 H 100.00 350.00, 676101 D 0.00 10.00" {
		t.Errorf("receipt in dollars: %s", strings.Join(got, ", "))
	}
	if docs, _ = s.CuentasPorCobrar(ctx, emp, FiltroCxC{}); len(docs) != 0 {
		t.Errorf("collected document still open %+v", docs)
	}
}
