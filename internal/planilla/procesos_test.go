package planilla

import (
	"context"
	"strings"
	"testing"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// asientoDe sums a voucher's lines by side, account and annex.
func asientoDe(t *testing.T, s *Service, ctx context.Context, emp int, id int64) (map[string]money.Amount, money.Amount, money.Amount) {
	t.Helper()
	v, err := s.contab.Get(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]money.Amount{}
	var d, h money.Amount
	for _, l := range v.Lines {
		if l.Automatica {
			continue
		}
		out[l.DH+l.Cuenta+"/"+l.AnexoCodigo] += l.Importe
		if l.DH == "D" {
			d += l.Importe
		} else {
			h += l.Importe
		}
	}
	return out, d, h
}

func TestProcesos(t *testing.T) {
	s, consola, ctx, emp := setup(t)
	if _, err := s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.71 FROM generate_series('2026-01-01'::date, '2027-01-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1, '407101', 'AFP', true)`, emp); err != nil {
		t.Fatal(err)
	}
	// the seeded fund rates start in October 2026; the year needs them from January
	if err := consola.GuardarAFP(ctx, Autor{Nombre: "Prueba"}, "PE", AFP{Codigo: "24", Desde: day("2026-01-01"), Aporte: rate("10"),
		Prima: rate("1.37"), ComisionFlujo: rate("1.6"), ComisionSaldo: rate("1.25"), Tope: amt("12000")}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.Config(ctx, emp)
	cfg.Subdiario, cfg.CtaAFPPagar, cfg.CtaIndemnizacion = "04", "407101", "623101"
	if err := s.GuardarConfig(ctx, emp, "PE", cfg); err != nil {
		t.Fatal(err)
	}

	// the PCGE's expense accounts ask for a cost center
	if _, err := s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, 'centros_costo', '101',
		'ADMINISTRACION') ON CONFLICT DO NOTHING`, emp); err != nil {
		t.Fatal(err)
	}
	afp := valido()
	afp.CentroCosto = "101"
	afp.NumeroDoc, afp.FechaIngreso, afp.Remuneracion, afp.AsignacionFamiliar = "45678912", day("2026-01-01"), amt("2800"), true
	afp.RegimenPensionario, afp.CUSPP, afp.ComisionAFP = "24", "584930RNTRE1", "flujo"
	onp := valido()
	onp.NumeroDoc, onp.FechaIngreso, onp.Remuneracion, onp.Cuenta = "87654321", day("2025-01-01"), amt("1500"), "19400000000001"
	for _, w := range []*Trabajador{&afp, &onp} {
		if err := s.GuardarTrabajador(ctx, emp, "PE", w, w.FechaIngreso); err != nil {
			t.Fatal(err)
		}
	}

	// June: payroll and provisions; a worker without cost center is named
	junio, err := s.Calcular(ctx, emp, "PE", 0, TipoMensual, 2026, 6)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Contabilizar(ctx, emp, "PE", 0, junio); err == nil || !strings.Contains(err.Error(), "PEÑA QUISPE") {
		t.Fatalf("worker without cost center: %v", err)
	}
	onp.CentroCosto, onp.Cuenta = "101", ""
	if err := s.GuardarTrabajador(ctx, emp, "PE", &onp, onp.FechaIngreso); err != nil {
		t.Fatal(err)
	}
	if junio, err = s.Calcular(ctx, emp, "PE", 0, TipoMensual, 2026, 6); err != nil {
		t.Fatal(err)
	}
	if err := s.Contabilizar(ctx, emp, "PE", 0, junio); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Proceso(ctx, emp, junio)
	lineas, d, h := asientoDe(t, s, ctx, emp, p.ComprobanteID)
	// June 2026: the minimum wage was still 1130 (family allowance 113)
	if d != h || d != amt("2913")+amt("262.17")+amt("1500")+amt("135") {
		t.Errorf("June voucher D %s H %s: %v", d, h, lineas)
	}
	bs, _ := s.Boletas(ctx, emp, junio, 0)
	ba := bs[0]
	if ba.TrabajadorID != afp.ID {
		ba = bs[1]
	}
	if lineas["H411101/45678912"] != ba.Neto || lineas["H407101/"] != ba.Monto(CAFPAporte)+ba.Monto(CAFPPrima)+ba.Monto(CAFPComision) ||
		lineas["H403201/"] != amt("195") {
		t.Errorf("June voucher lines: %v (slips %v %v)", lineas, bs[0].Lineas, bs[1].Lineas)
	}
	prov, _, _ := asientoDe(t, s, ctx, emp, p.ProvisionID)
	if prov["H411501/87654321"] != amt("125") || prov["H415101/45678912"] != amt("283.21") {
		t.Errorf("June provisions: %v", prov)
	}
	if _, err := s.Calcular(ctx, emp, "PE", 0, TipoMensual, 2026, 6); err == nil {
		t.Error("a posted run was recalculated")
	}

	// July bonus: settles the June provision, the rest to the expense
	grati, err := s.Calcular(ctx, emp, "PE", 0, TipoGratificacion, 2026, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Contabilizar(ctx, emp, "PE", 0, grati); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Proceso(ctx, emp, grati)
	lineas, d, h = asientoDe(t, s, ctx, emp, p.ComprobanteID)
	// AFP worker: 2913 + 262.17 owed, 529.20 already provisioned in June
	if d != h || lineas["H411401/45678912"] != amt("3175.17")-amt("529.20") || lineas["D621401/"] != d {
		t.Errorf("bonus voucher D %s H %s: %v", d, h, lineas)
	}
	saldos, _ := s.SaldosProvision(ctx, emp)
	for _, x := range saldos {
		if x.Gratificacion != 0 {
			t.Errorf("bonus provision left after paying it: %+v", x)
		}
	}

	// July: vacations draw the June provision first
	if err := s.GuardarTareos(ctx, emp, 2026, 7, []Tareo{{TrabajadorID: onp.ID, Vacaciones: 5}}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarTareos(ctx, emp, 2026, 7, []Tareo{{TrabajadorID: onp.ID, Faltas: 20, Vacaciones: 15}}); err == nil {
		t.Error("more days away than in the month")
	}
	julio, _ := s.Calcular(ctx, emp, "PE", 0, TipoMensual, 2026, 7)
	if err := s.Contabilizar(ctx, emp, "PE", 0, julio); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Proceso(ctx, emp, julio)
	lineas, d, h = asientoDe(t, s, ctx, emp, p.ComprobanteID)
	if d != h || lineas["D411501/87654321"] != amt("125") || lineas["D621501/"] != amt("125") {
		t.Errorf("July voucher D %s H %s: %v", d, h, lineas)
	}
	if err := s.Anular(ctx, emp, junio); err == nil {
		t.Error("June unposted after July drew its provisions")
	}

	// the July declarations
	files, err := s.Plame(ctx, emp, "20101710913", 2026, 7)
	if err != nil {
		t.Fatal(err)
	}
	rem := string(files["060120260720101710913.rem"])
	if !strings.Contains(rem, "01|87654321|0118|250.00|250.00|") || !strings.Contains(rem, "01|45678912|0401|2913.00|2913.00|") ||
		strings.Contains(rem, "|0804|") || !strings.Contains(string(files["060120260720101710913.snl"]), "01|87654321|23|5|") {
		t.Errorf("PLAME:\n%s\n%s", rem, files["060120260720101710913.snl"])
	}
	txt, fuera, err := s.AFPnet(ctx, emp, 2026, 7)
	if err != nil || len(fuera) != 0 || strings.Count(string(txt), "\r\n") != 1 || !strings.Contains(string(txt), "000291300") {
		t.Errorf("AFPnet: %q %v %v", txt, fuera, err)
	}
	csv, err := s.Abono(ctx, emp, julio)
	if err != nil || !strings.Contains(string(csv), "19400000000001") {
		t.Errorf("transfer list: %s %v", csv, err)
	}

	// termination by dismissal and its settlement
	if err := s.Cesar(ctx, emp, "PE", onp.ID, day("2026-08-20"), "03"); err != nil {
		t.Fatal(err)
	}
	liq, err := s.Liquidar(ctx, emp, "PE", 0, onp.ID)
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := s.Boletas(ctx, emp, liq, 0)
	if len(lb) != 1 || lb[0].Monto(CIndemnizacion) == 0 || lb[0].Monto(CCTS) == 0 || lb[0].Monto(CGratiTrunca) != amt("250") {
		t.Fatalf("settlement: %+v", lb)
	}
	if err := s.Contabilizar(ctx, emp, "PE", 0, liq); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Proceso(ctx, emp, liq)
	if _, d, h := asientoDe(t, s, ctx, emp, p.ComprobanteID); d != h {
		t.Errorf("settlement voucher D %s H %s", d, h)
	}
	if err := s.Anular(ctx, emp, liq); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.contab.Get(ctx, emp, p.ComprobanteID); v.Estado != "A" {
		t.Errorf("settlement voucher not annulled: %s", v.Estado)
	}
	if err := s.Contabilizar(ctx, emp, "PE", 0, liq); err != nil {
		t.Fatal(err)
	}

	if r, _ := s.RetencionesQuinta(ctx, emp, 2026); len(r) != 2 {
		t.Errorf("tax certificates: %+v", r)
	}
	if err := s.Eliminar(ctx, emp, liq); err == nil {
		t.Error("a posted run was removed")
	}
	var _ = contab.ValidationError{}
}
