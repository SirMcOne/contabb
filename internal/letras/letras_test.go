package letras

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/etiquetas"
	_ "contabb/internal/localization/pe"
	"contabb/internal/money"
)

func day(s string) time.Time    { t, _ := time.Parse("2006-01-02", s); return t }
func rate(s string) money.Rate  { r, _ := money.ParseRate(s); return r }
func amt(s string) money.Amount { a, _ := money.ParseAmount(s); return a }
func interes(importe money.Amount, tea float64, dias int) money.Amount {
	return money.Amount(math.Round(float64(importe) * (math.Pow(1+tea, float64(dias)/360) - 1)))
}

func TestCronograma(t *testing.T) {
	v := Vencimientos(day("2026-01-31"), 3, 0)
	if v[0] != day("2026-01-31") || v[1] != day("2026-02-28") || v[2] != day("2026-03-31") {
		t.Errorf("vencimientos mensuales: %v", v)
	}
	if v := Vencimientos(day("2026-02-15"), 3, 30); v[2] != day("2026-04-16") {
		t.Errorf("vencimientos cada 30 días: %v", v)
	}

	c := Cronograma(day("2026-01-01"), amt("12000"), rate("12"), Constante, Vencimientos(day("2026-02-01"), 3, 0))
	want := []money.Amount{interes(1200000, 0.12, 31), interes(800000, 0.12, 28), interes(400000, 0.12, 31)}
	for k, q := range c {
		if q.Principal != 400000 || q.Interes != want[k] || q.Importe != q.Principal+q.Interes {
			t.Errorf("cuota %d: %+v (interés esperado %d)", k+1, q, want[k])
		}
	}
	// French: equal bills, the principal adds up exactly
	f := Cronograma(day("2026-01-01"), amt("10000"), rate("24"), CuotaFija, Vencimientos(day("2026-02-01"), 4, 30))
	var suma money.Amount
	for _, q := range f {
		suma += q.Principal
	}
	if suma != 1000000 || f[0].Importe != f[1].Importe || f[1].Importe != f[2].Importe || absDiff(f[3].Importe, f[0].Importe) > 2 {
		t.Errorf("cuota fija: %+v", f)
	}
	sin := Cronograma(day("2026-01-01"), amt("100"), 0, Constante, Vencimientos(day("2026-02-01"), 3, 0))
	if sin[0].Principal != 3333 || sin[2].Principal != 3334 || sin[0].Interes != 0 {
		t.Errorf("sin interés: %+v", sin)
	}
}

func absDiff(a, b money.Amount) money.Amount {
	if a > b {
		return a - b
	}
	return b - a
}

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
	db.GrantApp(ctx, owner)
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	emp, err := cs.CrearEmpresa(ctx, "0001", "EMPRESA", "20101710913", "PE")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.71 FROM generate_series('2025-12-01'::date, '2027-01-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	// receivables and payables are controlled by customer or supplier and
	// by document, like a real plan
	for _, c := range []struct{ cod, desc, anexo, nivel string }{{"12121", "FACTURAS POR COBRAR", "C", "3"}, {"12311", "LETRAS EN CARTERA", "C", "3"},
		{"12321", "LETRAS EN COBRANZA", "C", "3"}, {"12331", "LETRAS EN DESCUENTO", "C", "3"}, {"45121", "LETRAS DESCONTADAS", "B", "3"},
		{"42121", "FACTURAS POR PAGAR", "P", "3"}, {"42311", "LETRAS POR PAGAR", "P", "3"}, {"37311", "INTERESES DIFERIDOS", "", "1"},
		{"49311", "INTERESES DIFERIDOS", "", "1"}, {"67311", "INTERESES POR LETRAS", "", "1"}, {"77211", "INTERESES POR LETRAS", "", "1"},
		{"10411", "BANCO", "", "1"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_anexo, nivel_saldo)
			VALUES ($1,$2,$3,true,$4,$5) ON CONFLICT (empresa_id, codigo) DO UPDATE SET imputable=true, tipo_anexo=EXCLUDED.tipo_anexo,
				nivel_saldo=EXCLUDED.nivel_saldo`, emp, c.cod, c.desc, c.anexo, c.nivel); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][3]string{{"C", "CLI1", "CLIENTE UNO"}, {"P", "PRO1", "PROVEEDOR UNO"}, {"B", "BCP", "BANCO DE CREDITO"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,$2,$3,$4)`, emp, a[0], a[1], a[2]); err != nil {
			t.Fatal(err)
		}
	}
	s := New(pool, cs)
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "04", TipoDocumento: "LE", CtaCartera: "12311", CtaCobranza: "12321",
		CtaDescuento: "12331", CtaFinanciamiento: "45121", CtaPagar: "42311", CtaIntDifPagar: "37311", CtaIntDifCobrar: "49311",
		CtaGastoInteres: "67311", CtaIngresoInteres: "77211", TasaMoratoria: rate("20")}); err != nil {
		t.Fatal(err)
	}
	return s, cs, ctx, emp
}

// lineas sums a voucher's lines by side and account, in cents.
func lineas(t *testing.T, cs *contab.Service, ctx context.Context, emp int, id int64) map[string]money.Amount {
	t.Helper()
	v, err := cs.Get(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]money.Amount{}
	for _, l := range v.Lines {
		if !l.Automatica {
			out[l.DH+l.Cuenta] += l.Importe
		}
	}
	return out
}

func TestLetras(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	if err := s.GuardarConfig(ctx, emp, Config{TipoDocumento: "LE", CtaPagar: "12311"}); err == nil {
		t.Error("cuenta de letras por pagar de la 12 aceptada")
	}

	// an asset bought on credit: the supplier's invoice becomes three bills;
	// the interest goes to 37, never to the asset
	pc, err := s.Canjear(ctx, emp, 0, Canje{Tipo: Pagar, Fecha: day("2026-01-01"), AnexoCodigo: "pro1", CtaOrigen: "42121", DocTipo: "FT",
		DocNumero: "F001-100", Principal: amt("12000"), Tasa: rate("12"), Cantidad: 3, PrimerVencimiento: day("2026-02-01")})
	if err != nil {
		t.Fatal(err)
	}
	if pc.AnexoNombre != "PROVEEDOR UNO" || pc.Cuotas[0].Numero != "LP-000001" {
		t.Errorf("canje: %+v", pc)
	}
	if l := lineas(t, cs, ctx, emp, pc.ComprobanteID); l["D42121"] != 1200000 || l["D37311"] != pc.Interes() || l["H42311"] != pc.Total() {
		t.Errorf("asiento del canje por pagar: %v", l)
	}
	porPagar, _ := s.Letras(ctx, emp, Filtro{Tipo: Pagar})
	if len(porPagar) != 3 || porPagar[0].Estado != Aceptada {
		t.Fatalf("letras por pagar: %+v", porPagar)
	}

	cc, err := s.Canjear(ctx, emp, 0, Canje{Tipo: Cobrar, Fecha: day("2026-01-15"), AnexoCodigo: "CLI1", CtaOrigen: "12121", DocTipo: "FT",
		DocNumero: "F001-200", Principal: amt("9000"), Cantidad: 3, PrimerVencimiento: day("2026-02-15"), Dias: 30})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, cc.ComprobanteID); l["D12311"] != 900000 || l["H12121"] != 900000 || len(l) != 2 {
		t.Errorf("asiento del canje por cobrar: %v", l)
	}
	cobrar, _ := s.Letras(ctx, emp, Filtro{Tipo: Cobrar})
	l1, l2, l3 := cobrar[0], cobrar[1], cobrar[2]
	if l3.Vencimiento != day("2026-04-16") || l1.Importe != 300000 {
		t.Fatalf("letras por cobrar: %+v", cobrar)
	}

	// collection moves the bill to its account and back
	e, err := s.EnviarCobranza(ctx, emp, 0, l1.ID, Evento{Tipo: CobranzaLibre, Fecha: day("2026-01-20"), Banco: "bcp", NumeroUnico: "u-1"})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, e.ComprobanteID); l["D12321"] != 300000 || l["H12311"] != 300000 {
		t.Errorf("envío a cobranza: %v", l)
	}
	if x, _ := s.Letra(ctx, emp, l1.ID); x.Estado != CobranzaLibre || x.Banco != "BCP" || x.NumeroUnico != "U-1" {
		t.Errorf("letra en cobranza: %+v", x)
	}
	if _, err := s.Descontar(ctx, emp, 0, l1.ID, Evento{Fecha: day("2026-01-21"), Banco: "BCP", Cuenta: "10411", Interes: 300000}); err == nil {
		t.Error("descuento con interés igual al importe")
	}
	if err := s.AnularEvento(ctx, emp, l1.ID); err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Letra(ctx, emp, l1.ID); x.Estado != Cartera {
		t.Errorf("tras anular el envío: %s", x.Estado)
	}

	// discount: the bank pays now and is owed until the customer pays it
	e, err = s.Descontar(ctx, emp, 0, l2.ID, Evento{Fecha: day("2026-01-25"), Banco: "BCP", Cuenta: "10411", Interes: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, e.ComprobanteID); l["D12331"] != 300000 || l["H12311"] != 300000 || l["D10411"] != 295000 ||
		l["D67311"] != 5000 || l["H45121"] != 300000 {
		t.Errorf("descuento: %v", l)
	}
	if _, err := s.Pagar(ctx, emp, 0, l2.ID, Evento{Fecha: day("2026-03-17"), Cuenta: "10411"}); err == nil {
		t.Error("pago directo de una letra en descuento")
	}
	e, err = s.CancelacionBanco(ctx, emp, 0, l2.ID, Evento{Fecha: day("2026-03-17")})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, e.ComprobanteID); l["D45121"] != 300000 || l["H12331"] != 300000 {
		t.Errorf("cancelación al banco: %v", l)
	}

	// an overdue bill: on the protest list, protested, then paid with late interest
	vencidas, proximas, _ := s.PorProtestar(ctx, emp, day("2026-04-20"), 7)
	// the first bill, back in cartera and unpaid, is past its term to protest
	if len(vencidas) != 2 || vencidas[0].ID != l1.ID || !vencidas[0].Vencido || vencidas[1].ID != l3.ID || vencidas[1].Dias != 4 ||
		vencidas[1].Vencido || vencidas[1].PlazoProtesto != day("2026-04-24") {
		t.Errorf("por protestar: %+v", vencidas)
	}
	if len(proximas) != 0 {
		t.Errorf("próximas a vencer: %+v", proximas)
	}
	if _, err := s.Protestar(ctx, emp, 0, l3.ID, Evento{Fecha: day("2026-04-10")}); err == nil {
		t.Error("protesto antes del vencimiento")
	}
	if _, err := s.Protestar(ctx, emp, 0, l3.ID, Evento{Fecha: day("2026-04-20")}); err != nil {
		t.Fatal(err)
	}
	x3, _ := s.Letra(ctx, emp, l3.ID)
	mora := InteresMoratorio(x3, day("2026-04-30"), rate("20"))
	if mora != interes(300000, 0.20, 14) {
		t.Errorf("interés moratorio %d", mora)
	}
	e, err = s.Pagar(ctx, emp, 0, l3.ID, Evento{Fecha: day("2026-04-30"), Cuenta: "10411", Interes: mora})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, e.ComprobanteID); l["D10411"] != 300000+mora || l["H12311"] != 300000 || l["H77211"] != mora {
		t.Errorf("cobro con mora: %v", l)
	}

	// payables: the first is paid; the second is renewed with a partial
	// payment and new interest, its own interest recognised on renewal
	p1, p2 := porPagar[0], porPagar[1]
	if e, err = s.Pagar(ctx, emp, 0, p1.ID, Evento{Fecha: day("2026-02-01"), Cuenta: "10411"}); err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, e.ComprobanteID); l["D42311"] != p1.Importe || l["H10411"] != p1.Importe {
		t.Errorf("pago de la letra por pagar: %v", l)
	}
	sugerido, err := s.InteresRenovacion(ctx, emp, p2.ID, day("2026-03-01"), day("2026-04-01"), amt("1000"))
	if err != nil || sugerido != interes(p2.Importe-100000, 0.12, 31) {
		t.Errorf("interés de renovación sugerido %d %v", sugerido, err)
	}
	nueva, err := s.Renovar(ctx, emp, 0, p2.ID, Renovacion{Fecha: day("2026-03-01"), Vencimiento: day("2026-04-01"), Amortizacion: amt("1000"),
		Interes: sugerido, Cuenta: "10411"})
	if err != nil {
		t.Fatal(err)
	}
	if nueva.Importe != p2.Importe-100000+sugerido || nueva.Interes != sugerido || nueva.RenovadaDe != p2.ID || nueva.Numero != "LP-000004" {
		t.Errorf("letra renovada: %+v", nueva)
	}
	evs, _ := s.Eventos(ctx, emp, p2.ID)
	if len(evs) != 1 || evs[0].NuevaLetraID != nueva.ID {
		t.Fatalf("evento de renovación: %+v", evs)
	}
	if l := lineas(t, cs, ctx, emp, evs[0].ComprobanteID); l["D42311"] != p2.Importe || l["D37311"] != sugerido ||
		l["H10411"] != 100000 || l["H42311"] != nueva.Importe || l["D67311"] != p2.Interes || l["H37311"] != p2.Interes {
		t.Errorf("asiento de la renovación: %v", l)
	}
	if x, _ := s.Letra(ctx, emp, p2.ID); x.Estado != Renovada || !x.Devengado {
		t.Errorf("letra renovada debe quedar devengada: %+v", x)
	}

	// March recognises the interest of the first payable (due in February)
	d, err := s.Devengar(ctx, emp, 0, 2026, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Letras != 1 || d.Pagar != p1.Interes {
		t.Errorf("devengo de marzo: %+v", d)
	}
	if l := lineas(t, cs, ctx, emp, d.ComprobanteID); l["D67311"] != p1.Interes || l["H37311"] != p1.Interes {
		t.Errorf("asiento del devengo: %v", l)
	}
	if _, err := s.Devengar(ctx, emp, 0, 2026, 3); err == nil {
		t.Error("mes devengado dos veces")
	}
	filas, total, _ := s.CuadroDevengo(ctx, emp, Pagar, day("2026-04-30"))
	p3 := porPagar[2]
	if len(filas) != 4 || total.Devengado != p1.Interes+p2.Interes || total.Pendiente != p3.Interes+nueva.Interes {
		t.Errorf("cuadro de devengo: %+v", total)
	}

	// aging: the last receivable, back to protested, is 15 days overdue;
	// the first one, 75
	if err := s.AnularEvento(ctx, emp, l3.ID); err != nil {
		t.Fatal(err)
	}
	ant, tot, _ := s.Antiguedad(ctx, emp, Cobrar, day("2026-05-01"), 0)
	if len(ant) != 1 || tot.Vencidas[0] != 300000 || tot.Vencidas[2] != 300000 || ant[0].AnexoNombre != "CLIENTE UNO" || tot.Letras != 2 ||
		tot.TotalVencidas() != 600000 {
		t.Errorf("antigüedad: %+v", tot)
	}

	// undoing the renewal deletes the new bill and the recognition it made
	if err := s.AnularCanje(ctx, emp, pc.ID); err == nil {
		t.Error("canje con letras movidas anulado")
	}
	if err := s.AnularEvento(ctx, emp, p2.ID); err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Letra(ctx, emp, p2.ID); x.Estado != Aceptada || x.Devengado {
		t.Errorf("tras anular la renovación: %+v", x)
	}
	if _, err := s.Letra(ctx, emp, nueva.ID); err == nil {
		t.Error("la letra de la renovación debe desaparecer")
	}
	if err := s.EliminarDevengo(ctx, emp, 2026, 3); err != nil {
		t.Fatal(err)
	}
	libre, err := s.Canjear(ctx, emp, 0, Canje{Tipo: Cobrar, Fecha: day("2026-05-01"), AnexoCodigo: "CLI1", CtaOrigen: "12121", DocTipo: "FT",
		DocNumero: "F001-300", Principal: amt("500"), Cantidad: 1, PrimerVencimiento: day("2026-06-01"), Numeros: []string{"L-000002"}})
	if err == nil || !strings.Contains(err.Error(), "ya se usó") {
		t.Errorf("número de letra repetido: %v", err)
	}
	libre, err = s.Canjear(ctx, emp, 0, Canje{Tipo: Cobrar, Fecha: day("2026-05-01"), AnexoCodigo: "CLI1", CtaOrigen: "12121", DocTipo: "FT",
		DocNumero: "F001-300", Principal: amt("500"), Cantidad: 1, PrimerVencimiento: day("2026-06-01")})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AnularCanje(ctx, emp, libre.ID); err != nil {
		t.Fatal(err)
	}

	// tags narrow the list and the aging
	et := etiquetas.New(s.pool)
	dim, _ := et.GuardarDimension(ctx, etiquetas.Dimension{Codigo: "PROY", Nombre: "Proyecto", Activo: true})
	tag, _ := et.GuardarEtiqueta(ctx, etiquetas.Etiqueta{DimensionID: dim, Codigo: "G", Nombre: "Galería", Activo: true})
	if err := et.Asignar(ctx, etiquetas.Letra, l3.ID, []int{tag}); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Letras(ctx, emp, Filtro{Etiqueta: tag}); len(list) != 1 || list[0].ID != l3.ID {
		t.Errorf("letras de la etiqueta: %+v", list)
	}
	if _, tot, _ := s.Antiguedad(ctx, emp, Cobrar, day("2026-05-01"), tag); tot.Letras != 1 {
		t.Errorf("antigüedad de la etiqueta: %+v", tot)
	}
}
