package compras

import (
	"context"
	"strings"
	"testing"
)

// TestCicloDeCompra follows a purchase from the requisition to its payment:
// quotes and their comparison, the order's approval and reception, the
// three-way match, the payable and its payment with the SPOT deposit.
func TestCicloDeCompra(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	if _, err := s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, detraccion, cuenta_compras)
		VALUES ($1, 'LIMP', 'SERVICIO DE LIMPIEZA', 'ZZ', 'S', '037', '632101')`, emp); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111", CtaCompras: "601101",
		AprobacionMonto: 100000, ExigirRecepcion: true, SubdiarioPagos: "03", AgenteRetencion: true}); err == nil {
		t.Fatal("withholding agent without its account accepted")
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111", CtaCompras: "601101",
		AprobacionMonto: 100000, ExigirRecepcion: true, SubdiarioPagos: "03", AgenteRetencion: true, CtaRetenciones: "401141"}); err != nil {
		t.Fatal(err)
	}

	// the requisition, approved before taking quotes
	rq, err := s.GuardarRequerimiento(ctx, emp, 0, Requerimiento{Fecha: day("2026-11-02"), Solicitante: "Logística", CentroCosto: "ADM",
		Lineas: []RequerimientoLinea{{Descripcion: "Cajas de cartón", Cantidad: "100"}, {Producto: "limp", Cantidad: "1"}, {}}})
	if err != nil {
		t.Fatal(err)
	}
	q, _ := s.Requerimiento(ctx, emp, rq)
	if q.Codigo() != "RQ-000001" || q.Estado != ReqPendiente || len(q.Lineas) != 2 || q.Lineas[1].Descripcion != "SERVICIO DE LIMPIEZA" ||
		q.Lineas[1].Unidad != "ZZ" {
		t.Fatalf("requisition: %+v", q)
	}
	cot := func(prov, doc, cajas, limp string) Cotizacion {
		return Cotizacion{RequerimientoID: rq, Fecha: day("2026-11-03"), ProveedorTipoDoc: "6", ProveedorDoc: doc, ProveedorNombre: prov,
			Moneda: "PEN", PlazoEntrega: 5, Precios: []CotizacionLinea{{Linea: 1, ValorUnitario: cajas}, {Linea: 2, ValorUnitario: limp}}}
	}
	if _, err := s.GuardarCotizacion(ctx, emp, cot("Proveedor A", "20100070970", "2.50", "1000")); err == nil {
		t.Fatal("quote for a pending requisition accepted")
	}
	if err := s.RevisarRequerimiento(ctx, emp, 0, rq, false, ""); err == nil {
		t.Fatal("rejection without a reason accepted")
	}
	if err := s.RevisarRequerimiento(ctx, emp, 0, rq, true, ""); err != nil {
		t.Fatal(err)
	}
	a, err := s.GuardarCotizacion(ctx, emp, cot("Proveedor A", "20100070970", "2.50", "1000"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuardarCotizacion(ctx, emp, cot("Proveedor B", "20100047218", "2.40", "1100")); err != nil {
		t.Fatal(err)
	}
	q, _ = s.Requerimiento(ctx, emp, rq)
	cmp := Comparar(q)
	// B is cheaper for the boxes, A for the service and in total (1,475.00 against 1,581.20)
	if len(cmp.Filas) != 2 || !cmp.Filas[0].Celdas[1].Menor || !cmp.Filas[1].Celdas[0].Menor || cmp.Mejor != 0 ||
		q.Cotizaciones[0].Total != 147500 {
		t.Fatalf("comparison: %+v %+v", cmp, q.Cotizaciones)
	}

	// the order from the chosen quote needs approval: 1,475.00 reaches 1,000.00
	oid, err := s.GenerarOrden(ctx, emp, 0, a, day("2026-11-05"))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := s.Orden(ctx, emp, oid)
	if o.Estado != PorAprobar || o.Total != 147500 || o.RequerimientoID != rq || !o.FechaEntrega.Equal(day("2026-11-10")) ||
		o.Lineas[0].CentroCosto != "ADM" {
		t.Fatalf("order: %+v", o)
	}
	if q, _ = s.Requerimiento(ctx, emp, rq); q.Estado != ReqAtendido || q.OrdenID != oid {
		t.Fatalf("requisition after the order: %+v", q)
	}
	if _, err := s.GenerarOrden(ctx, emp, 0, a, day("2026-11-05")); err == nil {
		t.Fatal("second order from the same requisition")
	}
	f := Factura{TipoDoc: "FT", Numero: "F001-55", Emision: day("2026-11-08"), Vencimiento: day("2026-11-15")}
	if _, _, err := s.Registrar(ctx, emp, 0, oid, f); err == nil || !strings.Contains(err.Error(), "por aprobar") {
		t.Fatalf("registered before approval: %v", err)
	}
	if _, err := s.Recibir(ctx, emp, 0, oid, Recepcion{Fecha: day("2026-11-06"), Lineas: []RecepcionLinea{{Linea: 1, Cantidad: "100"}}}); err == nil {
		t.Fatal("received before approval")
	}
	if err := s.Aprobar(ctx, emp, 0, oid); err != nil {
		t.Fatal(err)
	}

	// reception: never more than ordered, and the invoice only for what was received
	if _, err := s.Recibir(ctx, emp, 0, oid, Recepcion{Fecha: day("2026-11-06"), Lineas: []RecepcionLinea{{Linea: 1, Cantidad: "150"}}}); err == nil {
		t.Fatal("received more than ordered")
	}
	if _, err := s.Recibir(ctx, emp, 0, oid, Recepcion{Fecha: day("2026-11-06"), Guia: "t001-9",
		Lineas: []RecepcionLinea{{Linea: 1, Cantidad: "60"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Registrar(ctx, emp, 0, oid, f); err == nil || !strings.Contains(err.Error(), "recibida") {
		t.Fatalf("registered a partly received order: %v", err)
	}
	if _, err := s.Recibir(ctx, emp, 0, oid, Recepcion{Fecha: day("2026-11-07"),
		Lineas: []RecepcionLinea{{Linea: 1, Cantidad: "40"}, {Linea: 2, Cantidad: "1"}}}); err != nil {
		t.Fatal(err)
	}
	o, _ = s.Orden(ctx, emp, oid)
	if !o.Recibida() || len(o.Recepciones) != 2 || o.Recepciones[0].Guia != "T001-9" || o.Lineas[0].Recibido != "100" {
		t.Fatalf("received order: %+v", o)
	}
	f.Total = "1475.10"
	if _, _, err := s.Registrar(ctx, emp, 0, oid, f); err == nil || !strings.Contains(err.Error(), "no coincide") {
		t.Fatalf("invoice total not matched: %v", err)
	}
	f.Total = "1,475.00"
	if _, _, err := s.Registrar(ctx, emp, 0, oid, f); err != nil {
		t.Fatal(err)
	}

	// the payable, with the SPOT deposit of the cleaning service (12%, in whole soles)
	cfg, _ := s.Config(ctx, emp)
	docs, err := s.CuentasPorPagar(ctx, emp, FiltroCxP{Hasta: day("2026-11-20")})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].NumDoc != "F001-55" || docs[0].Saldo != 147500 || docs[0].Dias != 5 || docs[0].Tramo() != 1 ||
		docs[0].Proveedor != "PROVEEDOR A" {
		t.Fatalf("payables: %+v", docs)
	}
	det, ret := s.Sugerir(ctx, emp, cfg, docs[0])
	if det != 17700 || ret != 0 {
		t.Fatalf("suggested deposit %v, withholding %v", det, ret)
	}
	// with no deposit, a withholding agent keeps 3% of an invoice over S/ 700
	if _, ret := s.Sugerir(ctx, emp, cfg, Documento{Moneda: "MN", TipoDoc: "FT", Anexo: "20100047218", NumDoc: "F002-1", Importe: 100000,
		Saldo: 100000}); ret != 3000 {
		t.Fatalf("suggested withholding %v", ret)
	}

	d := docs[0]
	linea := PagoLinea{Cuenta: d.Cuenta, Anexo: d.Anexo, TipoDoc: d.TipoDoc, NumDoc: d.NumDoc, Importe: 147500, Detraccion: det}
	if _, err := s.GuardarProgramacion(ctx, emp, 0, Programacion{Fecha: day("2026-11-20"), Moneda: "MN", CuentaCaja: "101101",
		Lineas: []PagoLinea{{Cuenta: d.Cuenta, Anexo: d.Anexo, TipoDoc: d.TipoDoc, NumDoc: d.NumDoc, Importe: 150000}}}); err == nil {
		t.Fatal("scheduled more than the balance")
	}
	pid, err := s.GuardarProgramacion(ctx, emp, 0, Programacion{Fecha: day("2026-11-20"), Moneda: "MN", CuentaCaja: "101101", Referencia: "TRANSF 1",
		Lineas: []PagoLinea{linea}})
	if err != nil {
		t.Fatal(err)
	}
	if docs, _ = s.CuentasPorPagar(ctx, emp, FiltroCxP{Hasta: day("2026-11-20")}); docs[0].Programado != 147500 || docs[0].PorProgramar() != 0 {
		t.Fatalf("scheduled payable: %+v", docs[0])
	}
	if _, _, err := s.Pagar(ctx, emp, 0, pid, day("2026-11-20"), nil); err == nil {
		t.Fatal("paid before approval")
	}
	s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-11-20',3.440,3.447)`)
	if err := s.AprobarProgramacion(ctx, emp, 0, pid); err != nil {
		t.Fatal(err)
	}
	pagoArchivos(t, s, ctx, emp, pid)
	vid, _, err := s.Pagar(ctx, emp, 0, pid, day("2026-11-20"), []string{"00123456"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := cs.Get(ctx, emp, vid)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range v.Lines {
		got = append(got, l.Cuenta+" "+l.DH+" "+l.Importe.String())
	}
	if strings.Join(got, ", ") != "421201 D 1475.00, 101101 H 1298.00, 101101 H 177.00" {
		t.Fatalf("payment entry: %v", got)
	}
	p, _ := s.Programacion(ctx, emp, pid)
	if p.Estado != PagoPagada || p.Lineas[0].Constancia != "00123456" || p.Neto != 129800 {
		t.Fatalf("paid batch: %+v", p)
	}
	if docs, _ = s.CuentasPorPagar(ctx, emp, FiltroCxP{Hasta: day("2026-11-20")}); len(docs) != 0 {
		t.Fatalf("payables after paying: %+v", docs)
	}
	var constancia string
	s.pool.QueryRow(ctx, `SELECT detraccion_numero FROM registros WHERE empresa_id=$1 AND libro='C'`, emp).Scan(&constancia)
	if constancia != "00123456" {
		t.Fatalf("SPOT certificate in the register: %q", constancia)
	}
	if err := s.AnularProgramacion(ctx, emp, pid); err == nil {
		t.Fatal("voided a paid batch")
	}

	// the supplier's evaluation and delivery record
	if err := s.Evaluar(ctx, emp, 0, Evaluacion{ProveedorDoc: "20100070970", Fecha: day("2026-11-21"), Calidad: 6, Plazo: 5, Precio: 4, Servicio: 4}); err == nil {
		t.Fatal("rating over 5 accepted")
	}
	if err := s.Evaluar(ctx, emp, 0, Evaluacion{ProveedorDoc: "20100047218", Fecha: day("2026-11-21"), Calidad: 4, Plazo: 4, Precio: 4, Servicio: 4}); err == nil {
		t.Fatal("evaluated a supplier with no orders")
	}
	if err := s.Evaluar(ctx, emp, 0, Evaluacion{ProveedorDoc: "20100070970", Fecha: day("2026-11-21"), OrdenID: oid, Calidad: 4, Plazo: 5,
		Precio: 3, Servicio: 4}); err != nil {
		t.Fatal(err)
	}
	pr, err := s.Proveedor(ctx, emp, "20100070970")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Ordenes != 1 || pr.CompradoMN != 147500 || pr.PctATiempo() != 100 || pr.Puntaje() != 4 {
		t.Fatalf("supplier: %+v", pr)
	}
}

// pagoArchivos checks the files of an approved batch: SUNAT's mass deposit
// file of its SPOT deposit (fixed widths, the batch number kept) and the
// account each supplier is paid into.
func pagoArchivos(t *testing.T, s *Service, ctx context.Context, emp int, pid int64) {
	t.Helper()
	p, _ := s.Programacion(ctx, emp, pid)
	if p.Lineas[0].DetraccionCodigo != "037" {
		t.Fatalf("SPOT code of the line %q", p.Lineas[0].DetraccionCodigo)
	}
	if _, _, err := s.ArchivoDetracciones(ctx, emp, pid, day("2026-11-20")); err == nil || !strings.Contains(err.Error(), "cuenta de detracciones") {
		t.Fatalf("file with no SPOT account: %v", err)
	}
	if err := s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Tipo: "detracciones", Numero: "0001234567"}); err == nil {
		t.Fatal("a SPOT account of 10 digits")
	}
	if err := s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Tipo: "detracciones", Numero: "00-0123-45678"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Tipo: "detracciones", Numero: "00012345679"}); err == nil {
		t.Fatal("a second SPOT account")
	}
	nombre, data, err := s.ArchivoDetracciones(ctx, emp, pid, day("2026-11-20"))
	if err != nil {
		t.Fatal(err)
	}
	lineas := strings.Split(strings.TrimSuffix(string(data), "\r\n"), "\r\n")
	cab := "*20101710913" + "EMPRESA" + strings.Repeat(" ", 28) + "260001" + "000000000017700"
	det := "620100070970" + strings.Repeat(" ", 35) + "000000000" + "037" + "00012345678" + "000000000017700" + "01" + "202611" + "01" + "F001" + "00000055"
	if nombre != "D20101710913260001.txt" || len(lineas) != 2 || lineas[0] != cab || lineas[1] != det || len(cab) != 68 || len(det) != 107 {
		t.Fatalf("SPOT file %s: %q", nombre, data)
	}
	if nombre, _, _ = s.ArchivoDetracciones(ctx, emp, pid, day("2026-12-01")); nombre != "D20101710913260001.txt" {
		t.Errorf("the batch number changed: %s", nombre)
	}

	// the transfer: into the supplier's account of the paying bank, or by CCI into its main one
	abono := func() Abono {
		t.Helper()
		p, _ := s.Programacion(ctx, emp, pid)
		list, _, _, err := s.Abonos(ctx, emp, p)
		if err != nil || len(list) != 1 {
			t.Fatalf("transfers %+v %v", list, err)
		}
		return list[0]
	}
	if a := abono(); a.Problema == "" || a.Importe != 129800 {
		t.Fatalf("a supplier with no account %+v", a)
	}
	if err := s.GuardarCuentaEmpresa(ctx, emp, CuentaEmpresa{Cuenta: "101101", Banco: "002", Numero: "194-1234567-0-89"}); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Banco: "002", Tipo: "corriente", Moneda: "MN", Numero: "1931234567012"}))
	if err := s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Banco: "011", Tipo: "corriente", Moneda: "MN",
		Numero: "0011012345678901", CCI: "00212300012345678912"}); err == nil {
		t.Fatal("a CCI of another bank")
	}
	must(s.GuardarCuentaProveedor(ctx, emp, CuentaProveedor{ProveedorDoc: "20100070970", Banco: "011", Tipo: "corriente", Moneda: "MN",
		Numero: "0011012345678901", CCI: "01112300012345678912", Principal: true}))
	if a := abono(); a.Problema != "" || a.Interbancaria || a.Cuenta.Numero != "1931234567012" {
		t.Errorf("same bank %+v", a)
	}
	must(s.GuardarCuentaEmpresa(ctx, emp, CuentaEmpresa{Cuenta: "101101", Banco: "003", Numero: "2003001234567"}))
	if a := abono(); a.Problema != "" || !a.Interbancaria || a.Cuenta.CCI != "01112300012345678912" {
		t.Errorf("interbank %+v", a)
	}
	cuentas, _ := s.CuentasProveedor(ctx, emp, "20100070970")
	if len(cuentas) != 3 || cuentas[0].Tipo != "detracciones" || cuentas[0].Banco != BancoNacion || cuentas[0].BancoNombre == "" {
		t.Errorf("accounts %+v", cuentas)
	}
}
