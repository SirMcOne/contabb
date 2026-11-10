package planilla

import (
	"testing"
)

func TestAportesYPromedios(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if _, err := s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.71 FROM generate_series('2026-01-01'::date, '2026-07-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"627301", "SCTR"}, {"627701", "SENATI"}, {"469101", "SEGUROS POR PAGAR"}} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,$2,$3,true)`, emp, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, 'centros_costo', '101',
		'PLANTA') ON CONFLICT DO NOTHING`, emp); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.Config(ctx, emp)
	cfg.Subdiario, cfg.CtaSCTR, cfg.CtaSenati, cfg.CtaSegurosPagar = "04", "627301", "627701", "469101"
	cfg.CtaSCTRPagar, cfg.CtaSenatiPagar = "403102", "403301"
	cfg.SCTRSaludTasa, cfg.SCTRPensionTasa, cfg.VidaLeyTasa, cfg.Senati = rate("1.23"), rate("1.07"), rate("0.53"), true
	if err := s.GuardarConfig(ctx, emp, "PE", cfg); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Config(ctx, emp); c.CtaVidaLey != "627401" || c.VidaLeyTasa != rate("0.53") || !c.Senati {
		t.Errorf("config: %+v", c)
	}
	cfg.VidaLeyTasa = rate("12")
	if err := s.GuardarConfig(ctx, emp, "PE", cfg); err == nil {
		t.Error("a 12 % Vida Ley rate was accepted")
	}

	w := valido()
	w.FechaIngreso, w.Remuneracion, w.CentroCosto, w.SCTRSalud, w.SCTRPension = day("2025-01-01"), amt("1500"), "101", "1", "1"
	if err := s.GuardarTrabajador(ctx, emp, "PE", &w, w.FechaIngreso); err != nil {
		t.Fatal(err)
	}
	// overtime in three months of the semester makes it regular
	for mes := 1; mes <= 6; mes++ {
		td := Tareo{TrabajadorID: w.ID}
		if mes <= 3 {
			td.Extra25 = amt("8")
		}
		if mes == 4 {
			td.Feriados = 1
		}
		if err := s.GuardarTareos(ctx, emp, 2026, mes, []Tareo{td}); err != nil {
			t.Fatal(err)
		}
		id, err := s.Calcular(ctx, emp, "PE", 0, TipoMensual, 2026, mes)
		if err != nil {
			t.Fatal(err)
		}
		if mes == 4 {
			if err := s.Contabilizar(ctx, emp, "PE", 0, id); err != nil {
				t.Fatal(err)
			}
			p, _ := s.Proceso(ctx, emp, id)
			lineas, d, h := asientoDe(t, s, ctx, emp, p.ComprobanteID)
			// April: 1500 + holiday 100; SCTR 1.23 % + 1.07 %, Vida Ley 0.53 %, SENATI 0.75 % on 1600
			if d != h || lineas["D627301/"] != amt("36.80") || lineas["H403102/"] != amt("36.80") || lineas["D627401/"] != amt("8.48") ||
				lineas["H469101/"] != amt("8.48") || lineas["D627701/"] != amt("12") || lineas["H403301/"] != amt("12") {
				t.Errorf("April voucher D %s H %s: %v", d, h, lineas)
			}
		}
	}
	// January to June: overtime of 8 hours (62.50 at 25 %) in three months and
	// a holiday (100) in April: regular, (3 × 62.50 + 100) / 6 = 47.92
	v, err := s.variables(ctx, w.ID, day("2026-01-01"), finMes(2026, 6))
	if err != nil || v != amt("47.92") {
		t.Errorf("variable pay average: %s %v", v, err)
	}
	if v, _ := s.variables(ctx, w.ID, day("2026-04-01"), finMes(2026, 6)); v != 0 {
		t.Errorf("variable pay in one month counted as regular: %s", v)
	}
	grati, err := s.Calcular(ctx, emp, "PE", 0, TipoGratificacion, 2026, 7)
	if err != nil {
		t.Fatal(err)
	}
	bs, _ := s.Boletas(ctx, emp, grati, 0)
	if len(bs) != 1 || bs[0].Monto(CGratificacion) != amt("1547.92") {
		t.Errorf("bonus with variable pay: %+v", bs)
	}
}
