package alquileres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/activos"
	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	_ "contabb/internal/localization/pe"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

func day(s string) time.Time    { t, _ := time.Parse("2006-01-02", s); return t }
func rate(s string) money.Rate  { r, _ := money.ParseRate(s); return r }
func amt(s string) money.Amount { a, _ := money.ParseAmount(s); return a }

func TestProrrateo(t *testing.T) {
	if p := Prorrateo(amt("600"), day("2026-01-01"), day("2026-01-15"), day("2026-12-31")); p != amt("329.03") {
		t.Errorf("enero desde el 15: %s", p)
	}
	if p := Prorrateo(amt("600"), day("2026-02-01"), day("2026-01-15"), day("2026-12-31")); p != amt("600") {
		t.Errorf("mes completo: %s", p)
	}
	if p := Prorrateo(amt("600"), day("2026-06-01"), day("2026-01-15"), day("2026-06-10")); p != amt("200") {
		t.Errorf("junio hasta el 10: %s", p)
	}
}

type entorno struct {
	s               *Service
	act             *activos.Service
	cs              *contab.Service
	ctx             context.Context
	e1, e2, e3      int
	unidad, unidad2 int64
}

func setup(t *testing.T) entorno {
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
	en := entorno{s: New(pool, cs), act: activos.New(pool, cs), cs: cs, ctx: ctx}
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.71 FROM generate_series('2025-12-01'::date, '2027-01-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	for i, x := range [][3]string{{"0001", "GUIPOR", "20101710913"}, {"0002", "NOGALES", "20100070970"}, {"0003", "REYNA", "20100047218"}} {
		id, err := cs.CrearEmpresa(ctx, x[0], x[1], x[2], "PE")
		if err != nil {
			t.Fatal(err)
		}
		*[]*int{&en.e1, &en.e2, &en.e3}[i] = id
	}
	for _, c := range []struct{ cod, anexo, nivel string }{{"46911", "C", "3"}, {"12211", "C", "3"}, {"10411", "", "1"}, {"75911", "", "1"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_anexo, nivel_saldo) VALUES ($1,$2,$2,true,$3,$4)
			ON CONFLICT (empresa_id, codigo) DO UPDATE SET imputable=true, tipo_anexo=EXCLUDED.tipo_anexo, nivel_saldo=EXCLUDED.nivel_saldo`,
			en.e1, c.cod, c.anexo, c.nivel); err != nil {
			t.Fatal(err)
		}
	}
	inm, err := en.act.GuardarInmueble(ctx, en.e1, activos.Inmueble{Codigo: "GAM", Nombre: "GALERIA GAMARRA", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := en.act.GuardarCuotasInmueble(ctx, inm, []activos.Cuota{{EmpresaID: en.e1, Porcentaje: rate("60"), Rol: activos.Propietaria},
		{EmpresaID: en.e2, Porcentaje: rate("40"), Rol: activos.Propietaria}, {EmpresaID: en.e3, Rol: activos.Administradora}}); err != nil {
		t.Fatal(err)
	}
	en.act.GuardarNivel(ctx, en.e1, activos.Nivel{InmuebleID: inm, Codigo: "1", Nombre: "PISO 1"})
	nv, _ := en.act.Niveles(ctx, en.e1, inm)
	for i, num := range []string{"101", "102"} {
		id, err := en.act.GuardarUnidad(ctx, en.e1, activos.Unidad{InmuebleID: inm, NivelID: nv[0].ID, Numero: num, Descripcion: "TIENDA " + num,
			Seccion: activos.Exclusiva, Clasificacion: activos.Inversion, AreaInicial: rate("30")})
		if err != nil {
			t.Fatal(err)
		}
		*[]*int64{&en.unidad, &en.unidad2}[i] = id
	}
	return en
}

func TestContratosYGarantias(t *testing.T) {
	en := setup(t)
	s, ctx := en.s, en.ctx

	alquiler, err := s.RepartirPorCuotas(ctx, en.unidad, amt("1000"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(alquiler) != 2 || alquiler[0].EmpresaID != en.e1 || alquiler[0].Importe != amt("600") || alquiler[1].Importe != amt("400") {
		t.Fatalf("reparto por cuotas: %+v", alquiler)
	}
	c := Contrato{Codigo: "c-001", FechaFirma: day("2026-01-10"), Inicio: day("2026-01-15"), Fin: day("2026-12-31"), DiaPago: 5,
		InquilinoTipoDoc: "6", InquilinoDoc: "20211683199", InquilinoNombre: "Real Systems SA", Unidades: []UnidadContrato{{ID: en.unidad}}}
	c.Conceptos = append(alquiler, Concepto{Tipo: Alquiler, EmpresaID: en.e3, Importe: amt("50")})
	if _, err := s.GuardarContrato(ctx, 0, c); err == nil || !strings.Contains(err.Error(), "propietaria") {
		t.Errorf("alquiler facturado por la administradora: %v", err)
	}
	c.Conceptos = append(alquiler, Concepto{Tipo: Mantenimiento, EmpresaID: en.e3, Importe: amt("200"), AfectoIGV: true})
	id, err := s.GuardarContrato(ctx, 0, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Activar(ctx, id); err != nil {
		t.Fatal(err)
	}
	cuotas, _ := s.Cronograma(ctx, id)
	if len(cuotas) != 36 || cuotas[0].Importe != amt("329.03") || cuotas[0].Vencimiento != day("2026-01-15") || cuotas[3].Vencimiento != day("2026-02-05") || cuotas[3].Importe != amt("600") {
		t.Fatalf("cronograma: %d cuotas, primera %+v", len(cuotas), cuotas[0])
	}

	// the unit cannot be rented twice over the same dates
	otro := c
	otro.Codigo = "C-002"
	otro.Inicio, otro.Fin = day("2026-06-01"), day("2027-05-31")
	id2, err := s.GuardarContrato(ctx, 0, otro)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Activar(ctx, id2); err == nil || !strings.Contains(err.Error(), "C-001") {
		t.Errorf("contratos superpuestos: %v", err)
	}

	// ended early on June 10: later months annulled, June pays ten days
	if err := s.Terminar(ctx, id, day("2026-06-10"), true); err != nil {
		t.Fatal(err)
	}
	cuotas, _ = s.Cronograma(ctx, id)
	var anuladas int
	var junio money.Amount
	for _, q := range cuotas {
		if q.Estado == Anulada {
			anuladas++
		}
		if q.Periodo == day("2026-06-01") && q.EmpresaID == en.e1 {
			junio = q.Importe
		}
	}
	if anuladas != 18 || junio != amt("200") {
		t.Errorf("terminación: %d anuladas, junio %s", anuladas, junio)
	}
	if err := s.Activar(ctx, id2); err != nil {
		t.Errorf("tras resolver el primero, el segundo puede empezar en junio: %v", err)
	}
	if err := s.VolverABorrador(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if err := s.Reabrir(ctx, id); err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Contrato(ctx, id); x.Estado != Vigente || !x.FechaTermino.IsZero() {
		t.Errorf("reabierto: %+v", x)
	}

	// guarantee held by the owner: received, applied to damages, returned
	if err := s.GuardarConfig(ctx, en.e1, Config{Subdiario: "04", CtaGarantias: "46911", CtaAdelantos: "12211"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AgregarGarantia(ctx, GarantiaContrato{ContratoID: id, Tipo: Garantia, EmpresaID: en.e2 + 100, Importe: amt("2000")}); err == nil {
		t.Error("titular ajena al contrato")
	}
	gid, err := s.AgregarGarantia(ctx, GarantiaContrato{ContratoID: id, Tipo: Garantia, EmpresaID: en.e1, Importe: amt("2000"), Descripcion: "dos meses"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Mover(ctx, 0, gid, Movimiento{Fecha: day("2026-01-10"), Tipo: Recepcion, Importe: amt("2000"), Cuenta: "10411"})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, en, en.e1, m.ComprobanteID); l["D10411/"] != amt("2000") || l["H46911/20211683199"] != amt("2000") {
		t.Errorf("recepción: %v", l)
	}
	if _, err := s.Mover(ctx, 0, gid, Movimiento{Fecha: day("2026-06-15"), Tipo: Aplicacion, Importe: amt("2500"), Cuenta: "75911"}); err == nil {
		t.Error("aplicación mayor que el saldo")
	}
	if _, err := s.Mover(ctx, 0, gid, Movimiento{Fecha: day("2026-06-15"), Tipo: Aplicacion, Importe: amt("500"), Cuenta: "75911"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mover(ctx, 0, gid, Movimiento{Fecha: day("2026-06-20"), Tipo: Devolucion, Importe: amt("1500"), Cuenta: "10411"}); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Garantia(ctx, gid)
	if g.Saldo() != 0 || g.Estado() != "Aplicada y devuelta" || len(g.Movimientos) != 3 {
		t.Errorf("garantía: saldo %s, %s", g.Saldo(), g.Estado())
	}
	if err := s.AnularMovimiento(ctx, gid); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.Garantia(ctx, gid); g.Saldo() != amt("1500") || !strings.HasPrefix(g.Estado(), "En custodia") {
		t.Errorf("tras anular la devolución: %s %s", g.Saldo(), g.Estado())
	}
}

func TestEstadoComercial(t *testing.T) {
	en := setup(t)
	s, ctx := en.s, en.ctx
	conceptos, _ := s.RepartirPorCuotas(ctx, en.unidad, amt("1000"), "")
	id, err := s.GuardarContrato(ctx, 0, Contrato{Codigo: "C-9", FechaFirma: day("2026-01-01"), Inicio: day("2026-01-01"), Fin: day("2026-06-30"),
		DiaPago: 1, InquilinoTipoDoc: "1", InquilinoDoc: "12345678", InquilinoNombre: "JUAN PEREZ", Unidades: []UnidadContrato{{ID: en.unidad}},
		Conceptos: conceptos})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := en.act.Unidad(ctx, en.e1, en.unidad)
	inm := u.InmuebleID
	if e, _ := s.EstadosComerciales(ctx, en.e1, inm, day("2026-03-01")); e[en.unidad] != Vacia {
		t.Errorf("un borrador no alquila: %v", e)
	}
	if err := s.Activar(ctx, id); err != nil {
		t.Fatal(err)
	}
	e, _ := s.EstadosComerciales(ctx, en.e1, inm, day("2026-03-01"))
	if e[en.unidad] != Arrendada || e[en.unidad2] != Vacia {
		t.Errorf("estados en marzo: %v", e)
	}
	if e, _ := s.EstadosComerciales(ctx, en.e1, inm, day("2026-07-01")); e[en.unidad] != Vacia {
		t.Errorf("tras el fin: %v", e)
	}
}

func lineas(t *testing.T, en entorno, emp int, id int64) map[string]money.Amount {
	t.Helper()
	v, err := en.cs.Get(en.ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]money.Amount{}
	for _, l := range v.Lines {
		if !l.Automatica {
			out[l.DH+l.Cuenta+"/"+l.AnexoCodigo] += l.Importe
		}
	}
	return out
}

// TestFacturacionYCausalidad: each company invoices its part of the month
// to the tenant; a voided voucher frees its instalments; a co-owner that
// depreciates its share without taking part in a contract is warned.
func TestFacturacionYCausalidad(t *testing.T) {
	en := setup(t)
	s, ctx := en.s, en.ctx
	fac := facturacion.New(s.pool, en.cs, nil)
	for _, e := range []int{en.e1, en.e2} {
		if err := fac.GuardarSerie(ctx, e, facturacion.Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
			t.Fatal(err)
		}
	}
	conceptos, _ := s.RepartirPorCuotas(ctx, en.unidad, amt("1000"), "")
	id, err := s.GuardarContrato(ctx, 0, Contrato{Codigo: "C-1", FechaFirma: day("2026-01-01"), Inicio: day("2026-01-15"), Fin: day("2026-12-31"),
		DiaPago: 5, InquilinoTipoDoc: "6", InquilinoDoc: "20211683199", InquilinoNombre: "REAL SYSTEMS SA", Unidades: []UnidadContrato{{ID: en.unidad}},
		Conceptos: append(conceptos, Concepto{Tipo: Mantenimiento, EmpresaID: en.e1, Importe: amt("100"), AfectoIGV: true})})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Activar(ctx, id); err != nil {
		t.Fatal(err)
	}
	// the factura needs the tenant's address
	r, err := s.Facturar(ctx, fac, en.e1, 0, day("2026-01-01"), day("2026-01-20"), nil, false)
	if err != nil || r.Creados != 0 || len(r.Avisos) != 1 || !strings.Contains(r.Avisos[0], "dirección") {
		t.Fatalf("sin dirección: %+v %v", r, err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE contratos SET inquilino_direccion='AV. LIMA 123' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	pend, _ := s.Pendientes(ctx, en.e1, day("2026-01-01"))
	if len(pend) != 1 || len(pend[0].Cuotas) != 2 || pend[0].Subtotal != amt("329.03")+amt("54.84") {
		t.Fatalf("pendientes de la primera empresa: %+v", pend)
	}
	r, err = s.Facturar(ctx, fac, en.e1, 0, day("2026-01-01"), day("2026-01-20"), nil, true)
	if err != nil || r.Creados != 1 || r.Emitidos != 0 || len(r.Avisos) != 1 {
		t.Fatalf("facturación de enero: %+v %v", r, err)
	}
	cuotas, _ := s.Cronograma(ctx, id)
	var cpeID int64
	for _, q := range cuotas {
		if q.EmpresaID == en.e1 && q.Periodo == day("2026-01-01") {
			if q.Estado != Facturada || q.CpeID == 0 {
				t.Errorf("cuota facturada: %+v", q)
			}
			cpeID = q.CpeID
		}
	}
	var items int
	var obs, cliente string
	s.pool.QueryRow(ctx, `SELECT jsonb_array_length(datos->'items'), datos->>'observaciones', cliente_doc FROM cpe WHERE id=$1`, cpeID).Scan(&items, &obs, &cliente)
	if items != 2 || !strings.Contains(obs, "C-1") || cliente != "20211683199" {
		t.Errorf("comprobante: %d líneas, %q, %s", items, obs, cliente)
	}
	if pend, _ := s.Pendientes(ctx, en.e1, day("2026-01-01")); len(pend) != 0 {
		t.Errorf("ya no debe quedar nada por facturar: %+v", pend)
	}
	// the co-owner invoices its own part in its own books
	if r, err := s.Facturar(ctx, fac, en.e2, 0, day("2026-01-01"), day("2026-01-20"), nil, false); err != nil || r.Creados != 1 {
		t.Errorf("facturación de la copropietaria: %+v %v", r, err)
	}
	// a voided voucher frees its instalments
	if _, err := s.pool.Exec(ctx, `UPDATE cpe SET estado='anulado' WHERE id=$1`, cpeID); err != nil {
		t.Fatal(err)
	}
	if pend, _ := s.Pendientes(ctx, en.e1, day("2026-01-01")); len(pend) != 1 {
		t.Errorf("tras anular el comprobante: %+v", pend)
	}

	// causality: the second owner gets a component but invoices no rent
	for _, e := range []int{en.e1, en.e2} {
		for _, c := range []string{"33611", "39136", "68143"} {
			s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,$2,$2,true)
				ON CONFLICT (empresa_id, codigo) DO UPDATE SET imputable = true`, e, c)
		}
		if _, err := en.act.GuardarCategoria(ctx, e, activos.Categoria{Codigo: "EQ", Descripcion: "EQUIPOS", Naturaleza: "tangible",
			CtaActivo: "33611", CtaDepreciacion: "39136", CtaGasto: "68143", VidaUtilMeses: 120, TasaTributaria: 1000, ClaseTributaria: "maquinaria",
			Activo: true}); err != nil {
			t.Fatal(err)
		}
	}
	cats, _ := en.act.Categorias(ctx, en.e1)
	a := en.act.Nuevo(ctx, en.e1, cats[0].ID)
	a.Codigo, a.Descripcion, a.Costo, a.UnidadID, a.Componente = "ESC-1", "ESCALERA", 10000000, en.unidad, activos.Equipos
	a.FechaAdquisicion, a.FechaInicioUso = day("2026-01-01"), day("2026-01-01")
	if _, err := en.act.RegistrarComponente(ctx, en.e1, a); err != nil {
		t.Fatal(err)
	}
	if av, _ := s.AvisosCausalidad(ctx, en.e2, 2026, 3); len(av) != 0 {
		t.Errorf("la copropietaria factura su parte del alquiler: %+v", av)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM contrato_conceptos WHERE contrato_id=$1 AND empresa_id=$2`, id, en.e2); err != nil {
		t.Fatal(err)
	}
	if av, _ := s.AvisosCausalidad(ctx, en.e2, 2026, 3); len(av) != 1 || av[0].Numero != "101" {
		t.Errorf("copropietaria sin participación en el contrato: %+v", av)
	}
	if av, _ := s.AvisosCausalidad(ctx, en.e1, 2026, 3); len(av) != 0 {
		t.Errorf("la propietaria que factura no tiene aviso: %+v", av)
	}
	if av, _ := s.AvisosCausalidad(ctx, en.e1, 2027, 2); len(av) != 1 {
		t.Errorf("sin contrato vigente, aviso: %+v", av)
	}
}
