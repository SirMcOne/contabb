package facturacion

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
)

func TestOrdenesParciales(t *testing.T) {
	s, _, ctx, emp := setup(t)
	for _, x := range []Serie{{Serie: "T001", Tipo: gre.Remitente, Activo: true}, {Serie: "F001", Tipo: cpe.Factura, Activo: true}} {
		if err := s.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}
	v := cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: "20101710913", ClienteNombre: "CLIENTE",
		ClienteDireccion: "LIMA", Moneda: "PEN", Items: []cpe.Item{
			{Unidad: "NIU", Descripcion: "CAJAS", Cantidad: "10", ValorUnitario: "50", Descuento: "10", TipoIGV: 1},
			{Unidad: "NIU", Descripcion: "BOLSAS", Cantidad: "4", ValorUnitario: "2.5", TipoIGV: 1}}}
	id, err := s.GuardarOrden(ctx, emp, 0, 0, v, "")
	if err != nil {
		t.Fatal(err)
	}

	// part of the first line: the discount is prorated
	if _, err := s.CanjearParcial(ctx, emp, 0, id, map[int]string{1: "11"}, "2026-11-05"); err == nil || !strings.Contains(err.Error(), "quedan 10") {
		t.Fatalf("more than ordered: %v", err)
	}
	cid, err := s.CanjearParcial(ctx, emp, 0, id, map[int]string{1: "4"}, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Documento(ctx, emp, cid)
	if len(d.Datos.Items) != 1 || d.Datos.Items[0].Cantidad != "4" || d.Datos.Items[0].Descuento != "4.00" || d.Datos.Items[0].Subtotal != "196.00" {
		t.Fatalf("partial voucher %+v", d.Datos.Items)
	}
	o, _ := s.Orden(ctx, emp, id)
	if o.Estado != OrdenEnCanje || o.Editable() {
		t.Fatalf("order with a draft %+v", o)
	}
	if _, err := s.CanjearParcial(ctx, emp, 0, id, map[int]string{2: "1"}, "2026-11-05"); err == nil {
		t.Error("invoiced again while a draft is pending")
	}
	s.pool.Exec(ctx, `UPDATE cpe SET estado='aceptado', numero=1 WHERE id=$1`, cid)
	o, _ = s.Orden(ctx, emp, id)
	if o.Estado != OrdenParcial || !o.PorFacturar() || o.Editable() || o.Cpe != "F001-1" {
		t.Fatalf("partly invoiced %+v", o)
	}
	if err := s.AnularOrden(ctx, emp, id); err == nil {
		t.Error("partly invoiced order voided")
	}
	ls, _ := s.LineasOrden(ctx, emp, id)
	if ls[0].Facturada != "4" || ls[0].PorFacturar != "6" || ls[1].PorFacturar != "4" || ls[0].Entregada != "0" {
		t.Fatalf("lines %+v", ls)
	}

	// a guía for the rest to deliver cites the invoice; deliveries cannot exceed the order
	g, err := s.GuiaDesdeOrden(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Items) != 2 || g.Items[0].LineaOrden != 1 || g.Items[0].Cantidad != "10" || len(g.Documentos) != 1 || g.Documentos[0].Numero != "F001-1" {
		t.Fatalf("guía of the order %+v", g)
	}
	g.Serie, g.Peso, g.Placa, g.Partida = "T001", "30", "ABC123", gre.Punto{Ubigeo: "150101", Direccion: "AV. PRUEBA 123"}
	g.Llegada.Ubigeo = "150131"
	g.Conductor = gre.Conductor{TipoDoc: "1", Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q12345678"}
	g.Items[0].Cantidad = "11"
	if _, err := s.GuardarGuiaOrden(ctx, emp, 0, 0, 0, id, g); err == nil || !strings.Contains(err.Error(), "quedan 10 por entregar") {
		t.Fatalf("over delivery: %v", err)
	}
	g.Items[0].Cantidad = "4"
	g.Items = g.Items[:1]
	gid, err := s.GuardarGuiaOrden(ctx, emp, 0, 0, 0, id, g)
	if err != nil {
		t.Fatal(err)
	}
	// editing the draft keeps its own quantity available
	g.Items[0].Cantidad = "10"
	if _, err := s.GuardarGuiaOrden(ctx, emp, 0, gid, 0, 0, g); err != nil {
		t.Fatalf("draft edited up to the rest: %v", err)
	}
	g.Items[0].Cantidad = "4"
	s.GuardarGuiaOrden(ctx, emp, 0, gid, 0, 0, g)
	s.pool.Exec(ctx, `UPDATE guias SET estado='aceptado', numero=1 WHERE id=$1`, gid)
	o, _ = s.Orden(ctx, emp, id)
	if o.Entrega != EntregaParcial {
		t.Fatalf("partly delivered %+v", o)
	}
	if gd, _ := s.Guia(ctx, emp, gid); gd.OrdenID != id {
		t.Errorf("guía order %d", gd.OrdenID)
	}

	// the rest: the voucher cites the issued guía of the order
	cid2, err := s.Canjear(ctx, emp, 0, []int64{id}, "2026-11-06")
	if err != nil {
		t.Fatal(err)
	}
	d, _ = s.Documento(ctx, emp, cid2)
	if len(d.Datos.Items) != 2 || d.Datos.Items[0].Cantidad != "6" || d.Datos.Items[0].Descuento != "6.00" || len(d.Datos.Guias) != 1 ||
		d.Datos.Guias[0].SerieNumero != "T001-1" {
		t.Fatalf("voucher of the rest %+v", d.Datos)
	}
	s.pool.Exec(ctx, `UPDATE cpe SET estado='aceptado', numero=2 WHERE id=$1`, cid2)
	if o, _ = s.Orden(ctx, emp, id); o.Estado != OrdenCanjeada || o.PorFacturar() {
		t.Fatalf("fully invoiced %+v", o)
	}
	if l, _ := s.OrdenesDeCPE(ctx, emp, cid); len(l) != 1 || l[0].ID != id {
		t.Errorf("orders of the first voucher %+v", l)
	}
	if docs, _ := s.DocumentosOrden(ctx, emp, id); len(docs) != 3 {
		t.Errorf("documents %+v", docs)
	}
	// voiding the second voucher leaves its quantities to invoice again
	s.pool.Exec(ctx, `UPDATE cpe SET estado='anulado' WHERE id=$1`, cid2)
	if o, _ = s.Orden(ctx, emp, id); o.Estado != OrdenParcial {
		t.Fatalf("voided voucher %+v", o)
	}
	if err := s.CerrarOrden(ctx, emp, id, true); err != nil {
		t.Fatal(err)
	}
	if o, _ = s.Orden(ctx, emp, id); o.Estado != OrdenCerrada || o.PorFacturar() || o.PorEntregar() {
		t.Fatalf("closed %+v", o)
	}
	if _, err := s.Canjear(ctx, emp, 0, []int64{id}, "2026-11-06"); err == nil {
		t.Error("closed order invoiced")
	}
	if err := s.CerrarOrden(ctx, emp, id, false); err != nil {
		t.Fatal(err)
	}

	// an order with a global discount is invoiced whole
	v.DescuentoGlobal = "5"
	id2, _ := s.GuardarOrden(ctx, emp, 0, 0, v, "")
	if _, err := s.CanjearParcial(ctx, emp, 0, id2, map[int]string{1: "1"}, "2026-11-05"); err == nil || !strings.Contains(err.Error(), "se factura completa") {
		t.Fatalf("partial with global discount: %v", err)
	}
}

func TestEnlaceOrden(t *testing.T) {
	s, _, ctx, emp := setup(t)
	v := cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: "20101710913", ClienteNombre: "CLIENTE", Moneda: "USD",
		Items: []cpe.Item{{Unidad: "NIU", Descripcion: "TIENDA 101", Cantidad: "1", ValorUnitario: "50000", TipoIGV: 1}}}
	id, err := s.GuardarOrden(ctx, emp, 0, 0, v, "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CompartirOrden(ctx, emp, id)
	if err != nil || len(tok) < 30 {
		t.Fatalf("token %q %v", tok, err)
	}
	if again, _ := s.CompartirOrden(ctx, emp, id); again != tok {
		t.Error("sharing twice made a new link")
	}
	o, e, err := s.OrdenPorEnlace(ctx, tok)
	if err != nil || o.ID != id || e != emp {
		t.Fatalf("by link %+v %d %v", o, e, err)
	}
	otro := "x"
	if strings.HasSuffix(tok, "x") {
		otro = "y" // a token may already end in x
	}
	if _, _, err := s.OrdenPorEnlace(ctx, tok[:len(tok)-1]+otro); err == nil {
		t.Error("wrong token found an order")
	}

	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	p := PagoOrden{Fecha: time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC), Importe: 5900000, Medio: "Transferencia", Operacion: "OP-1",
		ArchivoNombre: `C:\fotos\voucher.png`}
	if err := s.RegistrarPago(ctx, emp, id, p, []byte("MZ\x90\x00 not an image")); err == nil {
		t.Error("executable accepted as evidence")
	}
	bad := p
	bad.Medio = "Bitcoin"
	if err := s.RegistrarPago(ctx, emp, id, bad, png); err == nil {
		t.Error("unknown payment method accepted")
	}
	if err := s.RegistrarPago(ctx, emp, id, p, png); err != nil {
		t.Fatal(err)
	}
	pagos, _ := s.PagosOrden(ctx, emp, id)
	if len(pagos) != 1 || pagos[0].ArchivoNombre != "voucher.png" || pagos[0].ArchivoTipo != "image/png" || pagos[0].Estado != "pendiente" {
		t.Fatalf("evidence %+v", pagos)
	}
	if m, _ := s.PagosPorRevisar(ctx, emp); m[id] != 1 {
		t.Errorf("to review %v", m)
	}
	if b, _, tipo, err := s.ArchivoPago(ctx, emp, id, pagos[0].ID); err != nil || len(b) != len(png) || tipo != "image/png" {
		t.Errorf("file %d %q %v", len(b), tipo, err)
	}
	if _, _, _, err := s.ArchivoPago(ctx, emp, id+1, pagos[0].ID); err == nil {
		t.Error("evidence read through another order")
	}
	if err := s.RevisarPago(ctx, emp, 0, id, pagos[0].ID, false, ""); err == nil {
		t.Error("rejected without a reason")
	}
	if err := s.RevisarPago(ctx, emp, 0, id, pagos[0].ID, true, "conforme"); err != nil {
		t.Fatal(err)
	}
	if pagos, _ = s.PagosOrden(ctx, emp, id); pagos[0].Estado != "aceptado" {
		t.Errorf("reviewed %+v", pagos[0])
	}

	if err := s.RevocarEnlace(ctx, emp, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OrdenPorEnlace(ctx, tok); err == nil {
		t.Error("revoked link still works")
	}
}
