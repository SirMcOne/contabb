package facturacion

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/series"
)

func TestSeries(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	s.GuardarSerie(ctx, emp, Serie{Serie: "T001", Tipo: gre.Remitente, Activo: true})
	if _, err := s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, inventariable, series)
		VALUES ($1, 'LAP', 'LAPTOP', 'NIU', 'B', true, true), ($1, 'CAF', 'CAFE', 'KGM', 'B', true, false)`, emp); err != nil {
		t.Fatal(err)
	}
	// two laptops enter by hand
	var mov int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO inventario_movimientos (empresa_id, numero, fecha, tipo, operacion, almacen)
		VALUES ($1, 1, '2026-11-01', 'E', '16', 'P') RETURNING id`, emp).Scan(&mov); err != nil {
		t.Fatal(err)
	}
	s.pool.Exec(ctx, `INSERT INTO inventario_movimientos_lineas (movimiento_id, linea, producto, cantidad, series)
		VALUES ($1, 1, 'LAP', 2, '{SN-1,SN-2}')`, mov)

	venta := func(sn ...string) cpe.Comprobante {
		return cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", FechaEmision: "2026-11-05", ClienteTipoDoc: "6", ClienteDoc: "20101710913",
			ClienteNombre: "CLIENTE", ClienteDireccion: "LIMA", Moneda: "PEN", Items: []cpe.Item{
				{Producto: "LAP", Unidad: "NIU", Descripcion: "LAPTOP", Cantidad: "1", ValorUnitario: "2000", TipoIGV: 1, Series: sn}}}
	}
	// a draft may leave the serials out; one unknown or too many is refused
	sin, err := s.Guardar(ctx, emp, 0, 0, venta())
	if err != nil {
		t.Fatalf("draft without serials: %v", err)
	}
	if err := s.validarSeriesCPE(ctx, emp, sin, &cpe.Comprobante{Tipo: cpe.Factura, Items: venta().Items}, true); err == nil ||
		!strings.Contains(err.Error(), "indique los números de serie") {
		t.Fatalf("issue without serials: %v", err)
	}
	if _, err := s.Guardar(ctx, emp, 0, 0, venta("SN-9")); err == nil || !strings.Contains(err.Error(), "no tiene entrada") {
		t.Fatalf("unknown serial: %v", err)
	}
	if _, err := s.Guardar(ctx, emp, 0, 0, venta("SN-1", "SN-2")); err == nil || !strings.Contains(err.Error(), "debe ser igual") {
		t.Fatalf("more serials than units: %v", err)
	}
	cid, err := s.Guardar(ctx, emp, 0, sin, venta("sn-1"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Documento(ctx, emp, cid)
	if d.Datos.Items[0].Series[0] != "SN-1" || d.Datos.Items[0].Descripcion != "LAPTOP | S/N: SN-1" {
		t.Fatalf("serials of the voucher %+v", d.Datos.Items[0])
	}
	// saving the draft again keeps its own serial available
	if _, err := s.Guardar(ctx, emp, 0, cid, d.Datos); err != nil {
		t.Fatalf("draft saved again: %v", err)
	}
	// another voucher cannot take the same serial
	if _, err := s.Guardar(ctx, emp, 0, 0, venta("SN-1")); err == nil || !strings.Contains(err.Error(), "ya salió con F001-borrador") {
		t.Fatalf("serial sold twice: %v", err)
	}
	// a good not kept by serial carries none
	cafe := venta("X")
	cafe.Items[0].Producto = "CAF"
	if _, err := s.Guardar(ctx, emp, 0, 0, cafe); err == nil || !strings.Contains(err.Error(), "no se controla por número de serie") {
		t.Fatalf("serial on coffee: %v", err)
	}

	// a guía made from the voucher carries its serials and is the same sale
	s.pool.Exec(ctx, `UPDATE cpe SET estado='aceptado', numero=1, ambiente='produccion', datos=jsonb_set(datos, '{numero}', '1') WHERE id=$1`, cid)
	g, err := s.GuiaDesdeCPE(ctx, emp, cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Items[0].Series) != 1 {
		t.Fatalf("guía serials %+v", g.Items[0])
	}
	g.Serie, g.Peso, g.Placa, g.Partida = "T001", "3", "ABC123", gre.Punto{Ubigeo: "150101", Direccion: "AV. PRUEBA 123"}
	g.Llegada.Ubigeo = "150131"
	g.FechaEmision, g.FechaTraslado = "2026-11-20", "2026-11-20" // it defaults to today
	g.Conductor = gre.Conductor{TipoDoc: "1", Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q12345678"}
	if _, err := s.GuardarGuia(ctx, emp, 0, 0, cid, g); err != nil {
		t.Fatalf("guía of the same sale: %v", err)
	}

	// the history: SN-1 sold, SN-2 in stock
	evs, err := series.Historial(ctx, s.pool, emp, "LAP", "")
	if err != nil {
		t.Fatal(err)
	}
	r := series.Resumir(evs)
	if len(r) != 2 || r[0].Serie != "SN-1" || r[0].EnStock || r[0].Entrada.Documento != "NI-000001" || !r[1].EnStock {
		t.Fatalf("summary %+v", r)
	}
	if disp, _ := series.Disponibles(ctx, s.pool, emp, "LAP"); len(disp) != 1 || disp[0] != "SN-2" {
		t.Errorf("available %v", disp)
	}

	// a credit note for a return brings it back
	nc := venta("SN-1")
	nc.Tipo, nc.Serie, nc.RefTipo, nc.RefSerie, nc.RefNumero, nc.TipoNotaCredito = cpe.NotaCredito, "F001", cpe.Factura, "F001", 1, 7
	nc.FechaEmision = "2026-11-30" // after the guía's transfer
	s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.NotaCredito, Activo: true})
	if _, err := s.Guardar(ctx, emp, 0, 0, nc); err != nil {
		t.Fatalf("return: %v", err)
	}
	if disp, _ := series.Disponibles(ctx, s.pool, emp, "LAP"); len(disp) != 2 {
		t.Errorf("after the return %v", disp)
	}
}
