package contab

import (
	"strings"
	"testing"
)

// TestCuadrarCambio pays a supplier's invoice in dollars in two parts at a
// later rate: each payment settles the invoice at its own soles (the last
// one, all that is left) and the difference goes to the loss account, so
// the document ends with no balance in either currency.
func TestCuadrarCambio(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	if _, err := s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_cuenta) VALUES
		($1,'776101','GANANCIA POR DIFERENCIA DE CAMBIO',true,'G'), ($1,'676101','PERDIDA POR DIFERENCIA DE CAMBIO',true,'G'),
		($1,'776102','OTRA GANANCIA',true,'G')`, emp); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-03-10',3.600,3.610)`); err != nil {
		t.Fatal(err)
	}
	// the invoice: 100.00 dollars at 3.519 = 351.90 soles
	if _, err := s.Save(ctx, emp, 0, VoucherInput{Subdiario: "11", Fecha: d("2026-03-02"), Moneda: "US", Conversion: ConvVenta, Glosa: "FACTURA",
		Lines: []LineInput{{Cuenta: "636101", DH: "D", Importe: a("100.00"), CentroCosto: "100"},
			{Cuenta: "421201", DH: "H", Importe: a("100.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9"}}}); err != nil {
		t.Fatal(err)
	}
	pago := func(importe string) VoucherInput {
		return VoucherInput{Subdiario: "21", Fecha: d("2026-03-10"), Moneda: "US", Conversion: ConvVenta, Glosa: "PAGO",
			Lines: []LineInput{{Cuenta: "421201", DH: "D", Importe: a(importe), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9"},
				{Cuenta: "101101", DH: "H", Importe: a(importe)}}}
	}
	perdida := func(id int64) string {
		t.Helper()
		v, err := s.Get(ctx, emp, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range v.Lines {
			if l.Cuenta == "676101" {
				if l.DH != "D" || l.Importe != 0 || l.MN == 0 {
					t.Errorf("loss line %+v", l)
				}
				return l.ImporteMN.String()
			}
		}
		return ""
	}
	// 60.00 settles 211.14 of the invoice's soles; the cash goes out at 3.610 (216.60)
	in := pago("60.00")
	if err := s.CuadrarCambio(ctx, emp, &in); err != nil {
		t.Fatal(err)
	}
	id, err := s.Save(ctx, emp, 0, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := perdida(id); got != "5.46" {
		t.Errorf("first loss %s", got)
	}
	// the rest settles all the soles left (140.76) against 144.40
	in = pago("40.00")
	if err := s.CuadrarCambio(ctx, emp, &in); err != nil {
		t.Fatal(err)
	}
	if id, err = s.Save(ctx, emp, 0, in); err != nil {
		t.Fatal(err)
	}
	if got := perdida(id); got != "3.64" {
		t.Errorf("second loss %s", got)
	}
	us, mn, moneda, err := s.saldoDocumento(ctx, emp, LineInput{Cuenta: "421201", AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9"})
	if err != nil || us != 0 || mn != 0 || moneda != "US" {
		t.Errorf("balance left %s %s %s %v", us, mn, moneda, err)
	}
	// the generic form cannot edit it: it carries no fixed soles
	v, _ := s.Get(ctx, emp, id)
	fijos := 0
	for _, l := range v.Lines {
		if l.MN != 0 {
			fijos++
		}
	}
	if fijos != 2 {
		t.Errorf("fixed lines %d", fijos)
	}

	// soles that do not add up are refused
	mal := pago("10.00")
	mal.Lines[0].MN = a("30.00")
	if _, err := s.Save(ctx, emp, 0, mal); err == nil || !strings.Contains(err.Error(), "no cuadra en soles") {
		t.Errorf("unbalanced soles: %v", err)
	}
	// a voucher in soles, or one with no document in dollars, is left alone
	mn1 := compra("100.00")
	if err := s.CuadrarCambio(ctx, emp, &mn1); err != nil || len(mn1.Lines) != 3 {
		t.Errorf("voucher in soles %v %d", err, len(mn1.Lines))
	}
	// the company's own accounts
	if err := s.GuardarCuentasDifCambio(ctx, emp, "999999", ""); err == nil {
		t.Error("an account that does not exist")
	}
	if err := s.GuardarCuentasDifCambio(ctx, emp, "776102", ""); err != nil {
		t.Fatal(err)
	}
	if g, p, err := s.CuentasDifCambio(ctx, emp); err != nil || g != "776102" || p != "676101" {
		t.Errorf("accounts %s %s %v", g, p, err)
	}
}
