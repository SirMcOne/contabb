package activos

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

func p4(s string) money.Precise { p, _ := money.ParsePrecise(s); return p }
func day(s string) time.Time    { t, _ := time.Parse("2006-01-02", s); return t }

func TestCargoTopeYUltimoMes(t *testing.T) {
	base := p4("1000")
	regular := base.MulDiv(1, 3) // 333.3333
	var acum money.Precise
	var cargos []money.Precise
	for range 5 {
		c := cargo(base, acum, regular)
		cargos = append(cargos, c)
		acum += c
	}
	if cargos[0] != p4("333.3333") || cargos[1] != p4("333.3333") || cargos[2] != p4("333.3334") || cargos[3] != 0 || cargos[4] != 0 {
		t.Errorf("cargos = %v", cargos)
	}
	if acum != base {
		t.Errorf("acumulada %s, se esperaba %s", acum, base)
	}
	// an opening balance beyond the base never produces a negative charge
	if c := cargo(base, p4("1200"), regular); c != 0 {
		t.Errorf("sobre-depreciado: cargo %s", c)
	}
	// less than a cent left after the regular charge goes in the same month
	if c := cargo(base, p4("666.6600"), regular); c != p4("333.3400") {
		t.Errorf("remanente menor a un céntimo: %s", c)
	}
}

func TestCargosPorLibro(t *testing.T) {
	maq := Activo{Naturaleza: pe.Tangible, Costo: p4("12000"), ValorResidual: p4("2000"), VidaUtilMeses: 60, TasaTributaria: 1000}
	if c := CargoNIIF(maq, 0); c != p4("166.6667") {
		t.Errorf("NIIF = %s", c)
	}
	if c := CargoTributario(maq, 0); c != p4("100") { // 10 % of the whole cost, no residual
		t.Errorf("tributario = %s", c)
	}
	if c := CargoTributario(maq, p4("11950")); c != p4("50") {
		t.Errorf("último cargo tributario = %s", c)
	}
	terreno := Activo{Naturaleza: pe.Tangible, Costo: p4("50000")}
	if CargoNIIF(terreno, 0) != 0 || CargoTributario(terreno, 0) != 0 {
		t.Error("un terreno no se deprecia")
	}

	soft := Activo{Naturaleza: pe.Intangible, Costo: p4("9000"), VidaUtilMeses: 36, OpcionTributaria: pe.IntangibleUnico, TasaTributaria: 10000}
	if c := CargoTributario(soft, 0); c != p4("9000") {
		t.Errorf("intangible al 100 %%: %s", c)
	}
	if c := CargoTributario(soft, p4("9000")); c != 0 {
		t.Errorf("intangible ya deducido: %s", c)
	}
	if c := CargoNIIF(soft, 0); c != p4("250") {
		t.Errorf("amortización NIIF del intangible: %s", c)
	}
	soft.OpcionTributaria, soft.TasaTributaria = pe.IntangibleLineal, 1000
	if c := CargoTributario(soft, 0); c != p4("75") {
		t.Errorf("intangible lineal 10 %%: %s", c)
	}
	marca := Activo{Naturaleza: pe.Intangible, Costo: p4("9000"), VidaIndefinida: true, TasaTributaria: 1000, VidaUtilMeses: 12}
	if CargoNIIF(marca, 0) != 0 || CargoTributario(marca, 0) != 0 {
		t.Error("un intangible de vida indefinida no se amortiza")
	}
}

func TestValidarIntangibles(t *testing.T) {
	base := Activo{Naturaleza: pe.Intangible, Costo: p4("100"), FechaAdquisicion: day("2026-01-01"), FechaInicioUso: day("2026-01-01")}
	a := base
	a.VidaIndefinida, a.TasaTributaria, a.OpcionTributaria = true, 2000, pe.IntangibleLineal
	if errs := validarValores(&a); len(errs) != 0 || a.TasaTributaria != 0 || a.OpcionTributaria != "" || a.VidaUtilMeses != 0 {
		t.Errorf("vida indefinida debe bloquear la amortización: %v %+v", errs, a)
	}
	a = base
	a.VidaUtilMeses, a.OpcionTributaria, a.TasaTributaria = 24, pe.IntangibleLineal, 500
	if errs := validarValores(&a); len(errs) != 1 || !strings.Contains(errs[0], "10 años") {
		t.Errorf("tasa menor a 10 %% aceptada: %v", errs)
	}
	a = base
	a.VidaUtilMeses, a.OpcionTributaria = 24, pe.IntangibleUnico
	if errs := validarValores(&a); len(errs) != 0 || a.TasaTributaria != 10000 {
		t.Errorf("opción 100 %%: %v tasa %s", errs, a.TasaTributaria)
	}
	a = base
	a.VidaUtilMeses = 24
	if errs := validarValores(&a); len(errs) != 1 {
		t.Errorf("intangible sin tratamiento tributario: %v", errs)
	}
	v := Activo{Naturaleza: pe.Tangible, ClaseTributaria: "vehiculos", TasaTributaria: 2500, Costo: p4("100"), VidaIndefinida: true,
		FechaAdquisicion: day("2026-02-01"), FechaInicioUso: day("2026-01-01")}
	if errs := validarValores(&v); len(errs) != 3 {
		t.Errorf("se esperaban 3 errores (fechas, vida indefinida, tasa máxima): %v", errs)
	}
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
	for _, c := range [][2]string{{"33611", "EQUIPOS DE COMPUTO"}, {"39136", "DEP. EQUIPOS DIVERSOS"}, {"68143", "DEP. EQUIPOS DIVERSOS"},
		{"34311", "PROGRAMAS DE COMPUTADORA"}, {"39431", "AMORT. PROGRAMAS"}, {"68231", "AMORT. PROGRAMAS"},
		{"65513", "COSTO NETO IME"}, {"6596", "CASTIGO DE ACTIVOS"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,$2,$3,true)
			ON CONFLICT DO NOTHING`, emp, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	s := New(pool, cs)
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "04", CtaBajaVenta: "65513", CtaBajaCastigo: "6596"}); err != nil {
		t.Fatal(err)
	}
	return s, cs, ctx, emp
}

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

func TestDepreciacionYBaja(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	cat, err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "comp", Descripcion: "EQUIPOS DE COMPUTO", Naturaleza: pe.Tangible,
		CtaActivo: "33611", CtaDepreciacion: "39136", CtaGasto: "68143", VidaUtilMeses: 3, TasaTributaria: 2500,
		ClaseTributaria: "computo", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "X", Descripcion: "X", Naturaleza: pe.Tangible, CtaActivo: "34311",
		CtaDepreciacion: "68143", CtaGasto: "39136", TasaTributaria: 3000, ClaseTributaria: "computo"}); err == nil {
		t.Error("categoría con cuentas y tasa inválidas aceptada")
	}
	laptop := s.Nuevo(ctx, emp, cat)
	laptop.Codigo, laptop.Descripcion = "AF-001", "LAPTOP"
	laptop.FechaAdquisicion, laptop.FechaInicioUso, laptop.Costo = day("2026-01-10"), day("2026-01-15"), p4("1000")
	idLaptop, err := s.Guardar(ctx, emp, laptop)
	if err != nil {
		t.Fatal(err)
	}
	servidor := s.Nuevo(ctx, emp, cat)
	servidor.Codigo, servidor.Descripcion, servidor.Serie = "AF-002", "SERVIDOR", "SRV-9"
	servidor.FechaAdquisicion, servidor.FechaInicioUso, servidor.Costo, servidor.VidaUtilMeses = day("2025-12-20"), day("2026-01-01"), p4("2400"), 24
	idServidor, err := s.Guardar(ctx, emp, servidor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Guardar(ctx, emp, servidor); err == nil {
		t.Error("código duplicado aceptado")
	}

	// starting in February would lose January for good
	if _, err := s.Calcular(ctx, emp, 0, 2026, 2); err == nil || !strings.Contains(err.Error(), "AF-001 se usa desde 01/2026") {
		t.Errorf("primer cálculo después del inicio de uso: %v", err)
	}
	var calcs []Calculo
	for mes := 1; mes <= 3; mes++ {
		c, err := s.Calcular(ctx, emp, 0, 2026, mes)
		if err != nil {
			t.Fatalf("mes %d: %v", mes, err)
		}
		calcs = append(calcs, c)
	}
	if l := lineas(t, cs, ctx, emp, calcs[0].ComprobanteID); l["D68143"] != 43333 || l["H39136"] != 43333 {
		t.Errorf("asiento de enero: %v", l)
	}
	// one credit line per asset, with its code as the document
	if v, err := cs.Get(ctx, emp, calcs[0].ComprobanteID); err == nil {
		var docs []string
		for _, l := range v.Lines {
			if l.DH == "H" && !l.Automatica {
				docs = append(docs, l.NumDoc)
			}
		}
		if strings.Join(docs, " ") != "AF-001 AF-002" {
			t.Errorf("abonos de enero por activo: %q", docs)
		}
	}
	// the voucher posts the change of the accumulated amount in cents:
	// 333.3333 -> 666.6666 is 333.34, and the last charge (the remainder,
	// 333.3334) closes at exactly 1,000.00
	if l := lineas(t, cs, ctx, emp, calcs[1].ComprobanteID); l["D68143"] != 43334 || l["H39136"] != 43334 {
		t.Errorf("asiento de febrero: %v", l)
	}
	if l := lineas(t, cs, ctx, emp, calcs[2].ComprobanteID); l["D68143"] != 43333 || l["H39136"] != 43333 {
		t.Errorf("asiento de marzo: %v", l)
	}
	lap, _ := s.Activo(ctx, emp, idLaptop)
	if lap.AcumNIIF != p4("1000") || lap.AcumTrib != p4("62.4999") {
		t.Errorf("laptop: acumulada NIIF %s, tributaria %s", lap.AcumNIIF, lap.AcumTrib)
	}
	if !lap.Calculado {
		t.Error("el activo debe figurar como calculado")
	}
	lap.Costo = p4("1100")
	if _, err := s.Guardar(ctx, emp, lap); err == nil {
		t.Error("se cambió el costo de un activo con depreciación calculada")
	}
	lap.Costo, lap.Ubicacion = p4("1000"), "OFICINA 2"
	if _, err := s.Guardar(ctx, emp, lap); err != nil {
		t.Errorf("cambio descriptivo rechazado: %v", err)
	}

	// an asset registered late, used since February: April needs its
	// earlier depreciation entered first
	tarde := s.Nuevo(ctx, emp, cat)
	tarde.Codigo, tarde.Descripcion = "AF-009", "IMPRESORA"
	tarde.FechaAdquisicion, tarde.FechaInicioUso, tarde.Costo = day("2026-02-01"), day("2026-02-01"), p4("300")
	idTarde, err := s.Guardar(ctx, emp, tarde)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Calcular(ctx, emp, 0, 2026, 4); err == nil || !strings.Contains(err.Error(), "AF-009") {
		t.Errorf("activo registrado tarde: %v", err)
	}
	if err := s.Eliminar(ctx, emp, idTarde); err != nil {
		t.Fatal(err)
	}

	// running March again rebuilds the same voucher
	again, err := s.Calcular(ctx, emp, 0, 2026, 3)
	if err != nil || again.ComprobanteID != calcs[2].ComprobanteID || again.NIIF != calcs[2].NIIF {
		t.Errorf("recálculo de marzo: %+v %v", again, err)
	}
	if _, err := s.Calcular(ctx, emp, 0, 2026, 2); err == nil || !strings.Contains(err.Error(), "03/2026") {
		t.Errorf("recalcular un mes anterior al último: %v", err)
	}
	if _, err := s.Calcular(ctx, emp, 0, 2026, 5); err == nil || !strings.Contains(err.Error(), "04/2026") {
		t.Errorf("saltar un mes: %v", err)
	}

	// disposal in a computed month is refused
	if _, err := s.DarDeBaja(ctx, emp, 0, idServidor, Baja{Fecha: day("2026-03-05"), Tipo: Venta, PrecioVenta: 250000}); err == nil {
		t.Error("baja en un mes ya calculado")
	}
	b, err := s.DarDeBaja(ctx, emp, 0, idServidor, Baja{Fecha: day("2026-04-10"), Tipo: Venta, PrecioVenta: 250000})
	if err != nil {
		t.Fatal(err)
	}
	if b.DepNIIF != p4("300") || b.CostoNeto() != p4("2100") || b.Resultado() != p4("400") || b.DepTrib != p4("150") {
		t.Errorf("baja: %+v neto %s resultado %s", b, b.CostoNeto(), b.Resultado())
	}
	if l := lineas(t, cs, ctx, emp, b.ComprobanteID); l["D39136"] != 30000 || l["D65513"] != 210000 || l["H33611"] != 240000 {
		t.Errorf("asiento de la baja: %v", l)
	}
	abr, err := s.Calcular(ctx, emp, 0, 2026, 4)
	if err != nil {
		t.Fatal(err)
	}
	// the laptop is fully depreciated in the NIIF book and the server is gone:
	// only the laptop's tax charge remains, and no voucher
	if abr.NIIF != 0 || abr.Trib != p4("20.8333") || abr.ComprobanteID != 0 || abr.Activos != 1 {
		t.Errorf("abril: %+v", abr)
	}
	if err := s.AnularBaja(ctx, emp, idServidor); err == nil {
		t.Error("anular una baja con meses posteriores calculados")
	}
	if err := s.EliminarCalculo(ctx, emp, 2026, 3); err == nil {
		t.Error("eliminar un mes que no es el último")
	}
	if err := s.EliminarCalculo(ctx, emp, 2026, 4); err != nil {
		t.Fatal(err)
	}
	if err := s.EliminarCalculo(ctx, emp, 2026, 3); err == nil || !strings.Contains(err.Error(), "bajas posteriores") {
		t.Errorf("eliminar marzo con una baja en abril: %v", err)
	}
	if err := s.AnularBaja(ctx, emp, idServidor); err != nil {
		t.Fatal(err)
	}
	if v, _ := cs.Get(ctx, emp, b.ComprobanteID); v.Estado != "A" {
		t.Error("el asiento de la baja debe quedar anulado")
	}
	if _, err := s.DarDeBaja(ctx, emp, 0, idServidor, Baja{Fecha: day("2026-04-10"), Tipo: Venta, PrecioVenta: 250000}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Calcular(ctx, emp, 0, 2026, 4); err != nil {
		t.Fatal(err)
	}

	// register and reports
	movs, err := s.Movimientos(ctx, emp, 2026, 1, 4)
	if err != nil || len(movs) != 2 {
		t.Fatalf("movimientos: %d %v", len(movs), err)
	}
	srv := movs[1]
	if srv.Activo.Codigo != "AF-002" || srv.Costo.Inicial != p4("2400") || srv.Costo.Retiros != p4("2400") || srv.Costo.Final() != 0 ||
		srv.NIIF.Cargos != p4("300") || srv.NIIF.Retiros != p4("300") || srv.NIIF.Final() != 0 {
		t.Errorf("movimiento del servidor: %+v", srv)
	}
	lp := movs[0]
	if lp.Costo.Cargos != p4("1000") || lp.NIIF.Final() != p4("1000") || lp.Trib.Final() != p4("83.3332") || lp.Neto() != 0 {
		t.Errorf("movimiento de la laptop: %+v", lp)
	}
	rf := RollForward(movs)
	if len(rf) != 2 || rf[1].Costo.Final() != p4("1000") || rf[1].NIIF.Cargos != p4("1300") || rf[1].Activos != 2 {
		t.Errorf("roll-forward: %+v", rf)
	}
	difs, total := Diferencias(movs)
	// laptop: books 0, tax base 916.6668 -> deductible difference
	if difs[0].Temporaria != p4("-916.6668") || difs[0].Adicion != p4("916.6668") || difs[0].ImpuestoDiferido != p4("-270.4167") {
		t.Errorf("NIC 12 laptop: %+v", difs[0])
	}
	// server: 300 booked vs 150 for tax, reversed on disposal
	if difs[1].Temporaria != 0 || difs[1].Adicion != 0 || difs[1].Deduccion != 0 {
		t.Errorf("NIC 12 servidor: %+v", difs[1])
	}
	if total.Adicion != p4("916.6668") {
		t.Errorf("total NIC 12: %+v", total)
	}

	ple, err := s.PLE(ctx, emp, 2026)
	if err != nil {
		t.Fatal(err)
	}
	filas := strings.Split(strings.TrimSuffix(ple, "\r\n"), "\r\n")
	if len(filas) != 2 {
		t.Fatalf("PLE: %q", ple)
	}
	f := strings.Split(filas[1], "|")
	if len(f) != 38 || f[0] != "20260000" || f[4] != "AF-002" || f[13] != "SRV-9" || f[14] != "2400.00" || f[15] != "0.00" ||
		f[17] != "-2400.00" || f[27] != "25.00" || f[28] != "0.00" || f[29] != "150.00" || f[30] != "-150.00" ||
		!strings.HasPrefix(f[1], "04-") || !strings.HasPrefix(f[2], "M") {
		t.Errorf("PLE servidor: %q", f)
	}
	l := strings.Split(filas[0], "|")
	if l[15] != "1000.00" || l[29] != "83.33" || l[12] != "-" || l[1] != "04-030001" || l[2] != "M0002" {
		t.Errorf("PLE laptop: %q", l)
	}

	// a closed period blocks the run and leaves the charges untouched
	if err := s.EliminarCalculo(ctx, emp, 2026, 4); err != nil {
		t.Fatal(err)
	}
	s.pool.Exec(ctx, `INSERT INTO periodos (empresa_id, anio, mes, cerrado) VALUES ($1, 2026, 4, true)`, emp)
	s.pool.Exec(ctx, `UPDATE activos_bajas SET fecha='2026-05-02', comprobante_id=NULL WHERE activo_id=$1`, idServidor)
	var verr contab.ValidationError
	if _, err := s.Calcular(ctx, emp, 0, 2026, 4); !errors.As(err, &verr) || !strings.Contains(err.Error(), "cerrado") {
		t.Errorf("periodo cerrado: %v", err)
	}
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM activos_calculos WHERE empresa_id=$1 AND anio=2026 AND mes=4`, emp).Scan(&n)
	if n != 0 {
		t.Error("el cálculo rechazado dejó registros")
	}
}

func TestIntangibles(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	cat, err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "SOFT", Descripcion: "SOFTWARE", Naturaleza: pe.Intangible,
		CtaActivo: "34311", CtaDepreciacion: "39431", CtaGasto: "68231", VidaUtilMeses: 36, Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	erp := s.Nuevo(ctx, emp, cat)
	if erp.OpcionTributaria != pe.IntangibleLineal {
		t.Errorf("opción por defecto: %q", erp.OpcionTributaria)
	}
	erp.Codigo, erp.Descripcion, erp.OpcionTributaria = "INT-01", "ERP", pe.IntangibleUnico
	erp.FechaAdquisicion, erp.FechaInicioUso, erp.Costo = day("2026-02-01"), day("2026-02-01"), p4("36000")
	idERP, err := s.Guardar(ctx, emp, erp)
	if err != nil {
		t.Fatal(err)
	}
	marca := s.Nuevo(ctx, emp, cat)
	marca.Codigo, marca.Descripcion, marca.VidaIndefinida = "INT-02", "MARCA", true
	marca.FechaAdquisicion, marca.FechaInicioUso, marca.Costo, marca.TasaTributaria = day("2026-02-01"), day("2026-02-01"), p4("50000"), 1000
	idMarca, err := s.Guardar(ctx, emp, marca)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Activo(ctx, emp, idMarca); m.TasaTributaria != 0 || m.VidaUtilMeses != 0 {
		t.Errorf("intangible indefinido guardado con amortización: %+v", m)
	}
	ene, err := s.Calcular(ctx, emp, 0, 2026, 1)
	if err != nil || ene.Activos != 0 || ene.ComprobanteID != 0 {
		t.Errorf("enero, antes del inicio de uso: %+v %v", ene, err)
	}
	feb, err := s.Calcular(ctx, emp, 0, 2026, 2)
	if err != nil {
		t.Fatal(err)
	}
	if feb.Activos != 1 || feb.NIIF != p4("1000") || feb.Trib != p4("36000") {
		t.Errorf("febrero: %+v", feb)
	}
	if l := lineas(t, cs, ctx, emp, feb.ComprobanteID); l["D68231"] != 100000 || l["H39431"] != 100000 {
		t.Errorf("asiento: el libro tributario no se contabiliza: %v", l)
	}
	mar, _ := s.Calcular(ctx, emp, 0, 2026, 3)
	if mar.NIIF != p4("1000") || mar.Trib != 0 {
		t.Errorf("marzo, ya deducido al 100 %%: %+v", mar)
	}
	movs, _ := s.Movimientos(ctx, emp, 2026, 1, 12)
	difs, _ := Diferencias(movs)
	if difs[0].Activo.ID != idERP || difs[0].Temporaria != p4("34000") || difs[0].Deduccion != p4("34000") ||
		difs[0].ImpuestoDiferido != p4("10030") {
		t.Errorf("NIC 12 del intangible deducido al 100 %%: %+v", difs[0])
	}
	if difs[1].Temporaria != 0 {
		t.Errorf("marca: %+v", difs[1])
	}
	// write-off of the brand: no accumulated amortisation, all to the write-off account
	b, err := s.DarDeBaja(ctx, emp, 0, idMarca, Baja{Fecha: day("2026-04-30"), Tipo: Castigo, PrecioVenta: 999})
	if err != nil {
		t.Fatal(err)
	}
	if b.PrecioVenta != 0 || b.Resultado() != p4("-50000") {
		t.Errorf("castigo: %+v", b)
	}
	if l := lineas(t, cs, ctx, emp, b.ComprobanteID); len(l) != 2 || l["D6596"] != 5000000 || l["H34311"] != 5000000 {
		t.Errorf("asiento del castigo: %v", l)
	}
	if err := s.Eliminar(ctx, emp, idERP); err == nil {
		t.Error("se eliminó un activo con amortización calculada")
	}
}

// TestRepartoCentrosYGastos: an asset's expense splits among cost centers,
// each line takes the class 9 destination of its center (here inherited
// from the parent), the expense statement reads what each month posted,
// and the category's own disposal account takes the net cost.
func TestRepartoCentrosYGastos(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	for _, sql := range []string{
		`INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1,'centros_costo','1','INMOBILIARIA'),
			($1,'centros_costo','101','GALERIA'),($1,'centros_costo','102','HOTEL')`,
		`INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,'911101','COSTO INMOBILIARIO',true),
			($1,'791101','CARGAS IMPUTABLES',true),($1,'65514','COSTO NETO INMUEBLES',true) ON CONFLICT DO NOTHING`,
		`UPDATE cuentas SET destino_cc = true, imputable = true WHERE empresa_id=$1 AND codigo = '68143'`,
	} {
		if _, err := s.pool.Exec(ctx, sql, emp); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := cs.GuardarDestino(ctx, emp, "1", "911101", "791101"); err != nil {
		t.Fatal(err)
	}
	cat, err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "EQ", Descripcion: "EQUIPOS", Naturaleza: pe.Tangible, CtaActivo: "33611",
		CtaDepreciacion: "39136", CtaGasto: "68143", VidaUtilMeses: 12, TasaTributaria: 1000, ClaseTributaria: "maquinaria",
		CtaBajaVenta: "65514", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	a := s.Nuevo(ctx, emp, cat)
	a.Codigo, a.Descripcion, a.Costo = "EQ-1", "ASCENSOR", p4("1200")
	a.FechaAdquisicion, a.FechaInicioUso = day("2026-01-01"), day("2026-01-01")
	a.Centros = []Reparto{{"101", rate("60")}, {"102", rate("30")}}
	if _, err := s.Guardar(ctx, emp, a); err == nil || !strings.Contains(err.Error(), "suma 90") {
		t.Errorf("reparto que no suma 100: %v", err)
	}
	a.Centros[1].Porcentaje = rate("40")
	id, err := s.Guardar(ctx, emp, a)
	if err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Activo(ctx, emp, id); len(x.Centros) != 2 || x.CentroCosto != "101" {
		t.Errorf("reparto guardado: %+v %s", x.Centros, x.CentroCosto)
	}
	ene, err := s.Calcular(ctx, emp, 0, 2026, 1)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := cs.Get(ctx, emp, ene.ComprobanteID)
	por := map[string]money.Amount{}
	for _, l := range v.Lines {
		por[l.DH+l.Cuenta+"/"+l.CentroCosto] += l.Importe
	}
	if por["D68143/101"] != 6000 || por["D68143/102"] != 4000 || por["D911101/101"] != 6000 || por["D911101/102"] != 4000 ||
		por["H791101/101"]+por["H791101/102"] != 10000 {
		t.Errorf("asiento de enero por centro: %v", por)
	}

	// the split can change after a month is computed: January keeps its own
	x, _ := s.Activo(ctx, emp, id)
	x.Centros, x.CentroCosto = nil, "102"
	if _, err := s.Guardar(ctx, emp, x); err != nil {
		t.Fatalf("cambio de centro tras el cálculo: %v", err)
	}
	g, err := s.GastosDepreciacion(ctx, emp, 2026, 1, 12, FiltroGastos{})
	if err != nil {
		t.Fatal(err)
	}
	filas := map[string]FilaGasto{}
	for _, f := range g.Centros {
		filas[f.Centro] = f
	}
	if g.Total != 10000 || filas["1"].Total != 10000 || filas["1"].Propio != 0 || filas["101"].Total != 6000 || filas["102"].Total != 4000 ||
		len(g.Cuentas) != 1 || g.Cuentas[0].Cuenta != "68143" || len(g.Categorias) != 1 {
		t.Errorf("estado de gastos: %+v", g)
	}

	// the category's disposal account, at the asset's (new) cost center
	b, err := s.DarDeBaja(ctx, emp, 0, id, Baja{Fecha: day("2026-02-15"), Tipo: Venta, PrecioVenta: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, b.ComprobanteID); l["D65514"] != 110000 || l["D65513"] != 0 {
		t.Errorf("costo neto en la cuenta de la categoría: %v", l)
	}
}
