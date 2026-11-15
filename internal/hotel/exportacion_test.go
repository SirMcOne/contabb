package hotel

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
)

// TestExportacion checks out a non-domiciled guest with the lodging as an
// export: the folio may carry only nights (a consumption is moved to the
// other folio), the guest needs the date of entry into the country, and the
// voucher goes without IGV with operation 0202 and the guest's data.
func TestExportacion(t *testing.T) {
	s, ps, _, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	caja, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		Activo: true})
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "101", TipoID: tipos[0].ID, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	e1, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[0].ID, SalidaPrevista: hoy.AddDate(0, 0, 1), Huespedes: []Huesped{{TipoDoc: "7",
		NumeroDoc: "X1234567", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE", PaisResidencia: "Estados Unidos"}}}, false)
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE hot_estadias SET llegada = llegada - 1 WHERE id=$1`, e1)
	must(err)
	consumo, err := s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "AGUA", Concepto: "consumo", Folio: "A"})
	must(err)
	_, err = ps.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)

	folioA := FolioSalida{Folio: "A", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Exportacion: true, Pagos: []pos.Pago{{Medio: "efectivo", Importe: 20000}}}
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA}}); err == nil || !strings.Contains(err.Error(), "páselos al otro folio") {
		t.Fatalf("a consumption in the exported folio: %v", err)
	}
	if f, err := s.MoverCargo(ctx, emp, consumo); err != nil || f != "B" {
		t.Fatalf("moving the consumption: %s %v", f, err)
	}
	folioB := FolioSalida{Folio: "B", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Pagos: []pos.Pago{{Medio: "efectivo", Importe: 500}}}
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA, folioB}}); err == nil || !strings.Contains(err.Error(), "ingreso al país") {
		t.Fatalf("without the date of entry: %v", err)
	}
	conDNI := folioA
	conDNI.ClienteDoc = "44556677"
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{conDNI, folioB}}); err == nil || !strings.Contains(err.Error(), "huésped no domiciliado") {
		t.Errorf("exported to someone else: %v", err)
	}
	_, err = s.pool.Exec(ctx, `UPDATE hot_huespedes SET ingreso_pais = $2 WHERE empresa_id=$1`, emp, hoy.AddDate(0, 0, -3))
	must(err)
	out, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA, folioB}})
	must(err)
	if len(out.Comprobantes) != 2 {
		t.Fatalf("check-out %+v", out)
	}
	d, err := s.fac.Documento(ctx, emp, out.Comprobantes[0].CpeID)
	must(err)
	v := d.Datos
	if v.Operacion != cpe.OperacionHospedaje || v.Tipo != cpe.Factura || v.Serie != "F001" || v.Hospedaje.PaisPasaporte != "US" || v.ClienteTipoDoc != "7" || v.Totales.IGV != "0.00" || v.Totales.Total != "127.12" ||
		v.Items[0].TipoIGV != cpe.IGVExportacion || v.Hospedaje == nil || v.Hospedaje.PaisResidencia != "US" || v.Hospedaje.Dias != 1 ||
		v.Hospedaje.Nombre != "SMITH, JOHN" || v.Hospedaje.IngresoPais != hoy.AddDate(0, 0, -3).Format("2006-01-02") {
		t.Errorf("exported voucher %d %s %s %+v %+v", v.Operacion, v.Tipo, v.ClienteTipoDoc, v.Totales, v.Hospedaje)
	}
	if out.Comprobantes[0].Vuelto != 20000-12712 {
		t.Errorf("change %v", out.Comprobantes[0].Vuelto)
	}
	if b, _ := s.fac.Documento(ctx, emp, out.Comprobantes[1].CpeID); b.Datos.Operacion != 1 || b.Datos.Totales.IGV == "0.00" {
		t.Errorf("folio B %d %+v", b.Datos.Operacion, b.Datos.Totales)
	}
	if _, err := s.MoverCargo(ctx, emp, consumo); err == nil {
		t.Error("an invoiced charge moved")
	}
}

// TestCodigoPais checks the countries guests write.
func TestCodigoPais(t *testing.T) {
	for nombre, codigo := range map[string]string{"Estados Unidos": "US", "ESTADOS UNIDOS": "US", "usa": "US", "España": "ES", "ESPANA": "ES",
		"Perú": "PE", "de": "DE", "Reino  Unido": "GB", "Holanda": "NL", "Narnia": "", "ESTADOUNIDENSE": "US", "Española": "ES",
		"BRASILEÑA": "BR"} {
		if got := CodigoPais(nombre); got != codigo {
			t.Errorf("%s: %q, want %q", nombre, got, codigo)
		}
	}
}
