package facturacion

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
)

func TestOrdenesDeVenta(t *testing.T) {
	s, _, ctx, emp := setup(t)
	orden := func(doc, moneda, desc string) cpe.Comprobante {
		return cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: doc, ClienteNombre: "CLIENTE " + doc,
			ClienteDireccion: "LIMA", Moneda: moneda, Items: []cpe.Item{{Unidad: "NIU", Descripcion: desc, Cantidad: "2", ValorUnitario: "50", TipoIGV: 1}}}
	}
	if _, err := s.GuardarOrden(ctx, emp, 0, 0, cpe.Comprobante{FechaEmision: "2026-11-04"}, ""); err == nil {
		t.Fatal("order without customer or items accepted")
	}
	a, err := s.GuardarOrden(ctx, emp, 0, 0, orden("20101710913", "PEN", "CAJAS"), "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.GuardarOrden(ctx, emp, 0, 0, orden("20101710913", "PEN", "BOLSAS"), "")
	otro, _ := s.GuardarOrden(ctx, emp, 0, 0, orden("20100070970", "PEN", "CAJAS"), "")
	oa, err := s.Orden(ctx, emp, a)
	if err != nil {
		t.Fatal(err)
	}
	if oa.Codigo() != "OV-000001" || oa.Estado != OrdenPendiente || oa.Datos.Totales.Total != "118.00" || oa.Datos.Tipo != "" {
		t.Fatalf("order %+v", oa)
	}
	if ob, _ := s.Orden(ctx, emp, b); ob.Numero != 2 {
		t.Errorf("second order numbered %d", ob.Numero)
	}

	if _, err := s.Canjear(ctx, emp, 0, []int64{a, b}, "2026-11-05"); err == nil || !strings.Contains(err.Error(), "serie activa de factura") {
		t.Fatalf("exchange without a series: %v", err)
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Canjear(ctx, emp, 0, []int64{a, otro}, "2026-11-05"); err == nil || !strings.Contains(err.Error(), "mismo cliente") {
		t.Fatalf("two customers in one exchange: %v", err)
	}
	cid, err := s.Canjear(ctx, emp, 0, []int64{a, b}, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Documento(ctx, emp, cid)
	if err != nil {
		t.Fatal(err)
	}
	v := d.Datos
	if d.Estado != Borrador || v.Tipo != cpe.Factura || v.Serie != "F001" || v.FechaEmision != "2026-11-05" || len(v.Items) != 2 ||
		v.Totales.Total != "236.00" || !strings.HasPrefix(v.Observaciones, "ÓRDENES DE VENTA OV-000001, OV-000002") {
		t.Fatalf("voucher of the exchange %+v", v)
	}
	oa, _ = s.Orden(ctx, emp, a)
	if oa.Estado != OrdenEnCanje || oa.CpeID != cid || oa.Editable() {
		t.Fatalf("order after the exchange %+v", oa)
	}
	if _, err := s.Canjear(ctx, emp, 0, []int64{a}, "2026-11-05"); err == nil {
		t.Error("order exchanged twice")
	}
	if err := s.AnularOrden(ctx, emp, a); err == nil {
		t.Error("order in exchange voided")
	}
	if l, _ := s.OrdenesDeCPE(ctx, emp, cid); len(l) != 2 {
		t.Errorf("orders of the voucher: %d", len(l))
	}

	// the voucher is issued: canjeada; it is voided: to be exchanged again
	s.pool.Exec(ctx, `UPDATE cpe SET estado='aceptado', numero=1 WHERE id=$1`, cid)
	if oa, _ = s.Orden(ctx, emp, a); oa.Estado != OrdenCanjeada || oa.Cpe != "F001-1" {
		t.Errorf("issued: %+v", oa)
	}
	s.pool.Exec(ctx, `UPDATE cpe SET estado='anulado' WHERE id=$1`, cid)
	if oa, _ = s.Orden(ctx, emp, a); oa.Estado != OrdenPendiente {
		t.Errorf("voided voucher: %+v", oa)
	}

	// deleting the draft of an exchange frees the orders
	cid2, err := s.Canjear(ctx, emp, 0, []int64{otro}, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Eliminar(ctx, emp, cid2); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.Orden(ctx, emp, otro); o.Estado != OrdenPendiente || o.CpeID != 0 {
		t.Errorf("deleted draft: %+v", o)
	}
	if _, err := s.GuardarOrden(ctx, emp, 0, otro, orden("20100070970", "USD", "CAJAS GRANDES"), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AnularOrden(ctx, emp, otro); err != nil {
		t.Fatal(err)
	}
	list, err := s.Ordenes(ctx, emp, 2026, 11)
	if err != nil || len(list) != 3 || list[0].Estado != OrdenAnulada || list[0].Datos.Moneda != "USD" {
		t.Fatalf("list %+v %v", list, err)
	}
	if _, err := s.GuardarOrden(ctx, emp, 0, otro, orden("20100070970", "USD", "X"), ""); err == nil {
		t.Error("voided order changed")
	}

	// a dollar order takes the selling rate of the issue date (or the latest earlier one)
	usd, err := s.GuardarOrden(ctx, emp, 0, 0, orden("20100070970", "USD", "TIENDA 101"), "")
	if err != nil {
		t.Fatal(err)
	}
	cid3, err := s.Canjear(ctx, emp, 0, []int64{usd}, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	var venta string
	s.pool.QueryRow(ctx, `SELECT venta::text FROM tipos_cambio WHERE moneda='US' AND fecha <= '2026-11-05' ORDER BY fecha DESC LIMIT 1`).Scan(&venta)
	if d, _ := s.Documento(ctx, emp, cid3); venta == "" || !strings.HasPrefix(venta, d.Datos.TipoCambio) || d.Datos.Moneda != "USD" {
		t.Errorf("dollar voucher rate %q", d.Datos.TipoCambio)
	}
}
