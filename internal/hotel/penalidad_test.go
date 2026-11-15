package hotel

import (
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// TestLiquidarAdelantos cancels a booking with two deposits and settles
// them: part is kept as a penalty (a voucher of the penalty service that
// deducts the deposits and adds up to zero) and the rest is given back with
// credit notes and cash from the reception till; the advances account is
// left at zero.
func TestLiquidarAdelantos(t *testing.T) {
	s, ps, _, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	var anticipos string
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '122%'`, emp).Scan(&anticipos)
	_, err := s.pool.Exec(ctx, `UPDATE facturacion_config SET cta_anticipos=$2 WHERE empresa_id=$1`, emp, anticipos)
	must(err)
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "ANT", Descripcion: "ANTICIPO DE HOSPEDAJE", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: anticipos}))
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "PEN", Descripcion: "PENALIDAD POR CANCELACION", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: "701111"}))
	must(s.fac.GuardarSerie(ctx, emp, facturacion.Serie{Serie: "BC01", Tipo: cpe.NotaCredito, Activo: true}))
	caja, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		Activo: true})
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja, ProductoAnticipo: "ANT"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "101", TipoID: tipos[0].ID, Activo: true}))
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS PAZ", ClienteDoc: "87654321", Llegada: hoy.AddDate(0, 0, 5),
		Salida: hoy.AddDate(0, 0, 7), Lineas: []LineaReserva{{TipoID: tipos[0].ID, Precio: 15000}}}, false)
	must(err)
	turno, err := ps.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	efectivo := func(c money.Amount) []pos.Pago { return []pos.Pago{{Medio: "efectivo", Importe: c}} }
	_, err = s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 11800, efectivo(11800))
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 5900, efectivo(5900))
	must(err)

	if _, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 0, "efectivo"); err == nil || !strings.Contains(err.Error(), "cancelada") {
		t.Errorf("settling a booking still in force: %v", err)
	}
	must(s.Cancelar(ctx, emp, r1, "no viaja"))
	if _, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 5000, "efectivo"); err == nil || !strings.Contains(err.Error(), "producto de penalidad") {
		t.Errorf("a penalty without its product: %v", err)
	}
	if _, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 20000, "efectivo"); err == nil || !strings.Contains(err.Error(), "entre 0") {
		t.Errorf("a penalty above the deposits: %v", err)
	}
	cfg, _ := s.Config(ctx, emp)
	cfg.ProductoPenalidad = "PEN"
	must(s.GuardarConfig(ctx, emp, cfg))

	// keep 141.60: all of the first deposit (118.00) and 23.60 of the second
	l, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 14160, "efectivo")
	must(err)
	if l.Penalidad == 0 || len(l.Notas) != 1 || l.Retenido != 14160 || l.Devuelto["PEN"] != 3540 {
		t.Fatalf("settlement %+v", l)
	}
	p, err := s.fac.Documento(ctx, emp, l.Penalidad)
	must(err)
	if v := p.Datos; v.Tipo != cpe.Boleta || v.Totales.Total != "0.00" || v.Totales.Anticipo != "120.00" || len(v.Items) != 3 ||
		v.Items[0].Producto != "PEN" || v.Items[0].ValorUnitario != "120.00" || !v.Items[1].AnticipoRegularizacion || v.Items[2].ValorUnitario != "20.00" {
		t.Errorf("penalty voucher %+v %+v", v.Totales, v.Items)
	}
	n, err := s.fac.Documento(ctx, emp, l.Notas[0])
	must(err)
	if v := n.Datos; v.Tipo != cpe.NotaCredito || v.Serie != "BC01" || v.TipoNotaCredito != 9 || v.Totales.Total != "35.40" || v.RefSerie != "B001" {
		t.Errorf("credit note %s %s %d %+v %s", v.Tipo, v.Serie, v.TipoNotaCredito, v.Totales, v.RefSerie)
	}
	res, _ := ps.Turno(ctx, emp, turno)
	if res.Retiros != 3540 {
		t.Errorf("cash given back %v", res.Retiros)
	}
	if a, _ := s.AdelantosReserva(ctx, emp, r1); a[0].CpeID == 0 || a[1].CpeID == 0 {
		t.Errorf("deposits not settled %+v", a)
	}
	if _, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 0, "efectivo"); err == nil {
		t.Error("deposits settled twice")
	}
	// the advances account is left at zero for each deposit
	var saldo string
	s.pool.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN l.dh = 'H' THEN l.importe_mn ELSE -l.importe_mn END), 0)::text FROM comprobante_lineas l
		JOIN comprobantes k ON k.id = l.comprobante_id WHERE l.empresa_id=$1 AND l.cuenta=$2 AND k.estado = 'V'`, emp, anticipos).Scan(&saldo)
	if saldo != "0.00" {
		t.Errorf("advances account %s", saldo)
	}
	var registrada int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM registros r JOIN cpe c ON c.comprobante_id = r.comprobante_id WHERE c.id=$1`, l.Penalidad).Scan(&registrada)
	if registrada != 1 {
		t.Error("the penalty voucher is not in the sales register")
	}
}
