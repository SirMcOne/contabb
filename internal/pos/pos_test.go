package pos

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	_ "contabb/internal/localization/pe"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/secreto"
)

// aceptaTodo answers like an OSE that accepts every voucher.
type aceptaTodo struct{ enviados int }

func (c *aceptaTodo) Emitir(ctx context.Context, v *cpe.Comprobante) (facturacion.Resultado, error) {
	c.enviados++
	return facturacion.Resultado{Estado: facturacion.Aceptado, PDF: "https://ose/cpe.pdf"}, nil
}
func (c *aceptaTodo) Consultar(ctx context.Context, tipo, serie string, n int) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Aceptado}, nil
}
func (c *aceptaTodo) Anular(ctx context.Context, v *cpe.Comprobante, m, idBaja string) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Anulado}, nil
}
func (c *aceptaTodo) ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Anulado}, nil
}

func setup(t *testing.T) (*Service, *crm.Service, context.Context, int) {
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
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.72 FROM generate_series('2025-01-01'::date, '2028-12-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	k := make([]byte, 32)
	rand.Read(k)
	caja, _ := secreto.New(base64.StdEncoding.EncodeToString(k))
	fac := facturacion.New(pool, cs, caja)
	fac.UsarCanal(&aceptaTodo{})
	if err := fac.GuardarConfig(ctx, facturacion.Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x",
		Subdiario: "02", CtaCobrarMN: "121201", CtaIGV: "401111", CtaVentas: "701111"}, facturacion.Credenciales{NubefactToken: "tk"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range []facturacion.Serie{{Serie: "B001", Tipo: cpe.Boleta, Activo: true}, {Serie: "F001", Tipo: cpe.Factura, Activo: true}} {
		if err := fac.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}
	if err := fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "CAFE", Descripcion: "CAFE AMERICANO", Unidad: "NIU", ValorUnitario: "10",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "B"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1, '0', '1931234567', 'BCP CTA CTE')`, emp); err != nil {
		t.Fatal(err)
	}
	cr := crm.New(pool, cs, fac)
	if err := cr.GuardarConfig(ctx, emp, crm.Config{SubdiarioCobros: "02", ValidezCotizacion: 10}); err != nil {
		t.Fatal(err)
	}
	return New(pool, cs, fac, cr, inventario.New(pool, cs)), cr, ctx, emp
}

func TestCobro(t *testing.T) {
	cases := []struct {
		pagos            []Pago
		efectivo, vuelto money.Amount
		mal              string
	}{
		{nil, 118000, 0, ""},
		{[]Pago{{Medio: "efectivo", Importe: 200000}}, 118000, 82000, ""},
		{[]Pago{{Medio: "tarjeta", Importe: 50000}}, 68000, 0, ""},
		{[]Pago{{Medio: "tarjeta", Importe: 118000}}, 0, 0, ""},
		{[]Pago{{Medio: "efectivo", Importe: 50000}, {Medio: "tarjeta", Importe: 50000}}, 0, 0, "faltan 180.00"},
		{[]Pago{{Medio: "tarjeta", Importe: 200000}}, 0, 0, "superan el total"},
		{[]Pago{{Medio: "cheque", Importe: 1}}, 0, 0, "no válido"},
	}
	for i, c := range cases {
		ap, _, vuelto, err := Cobro(118000, c.pagos)
		if c.mal != "" {
			if err == nil || !strings.Contains(err.Error(), c.mal) {
				t.Errorf("%d: %v, want %q", i, err, c.mal)
			}
			continue
		}
		var efectivo, suma money.Amount
		for _, p := range ap {
			suma += p.Importe
			if p.Medio == "efectivo" {
				efectivo = p.Importe
			}
		}
		if err != nil || efectivo != c.efectivo || vuelto != c.vuelto || suma != 118000 {
			t.Errorf("%d: %+v vuelto %v %v", i, ap, vuelto, err)
		}
	}
}

func TestTurno(t *testing.T) {
	s, cr, ctx, emp := setup(t)
	if _, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja 1", SerieBoleta: "B999", CtaEfectivo: "101101", Activo: true}); err == nil {
		t.Error("a till with a series not enabled")
	}
	if _, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja 1", SerieBoleta: "B001", CtaEfectivo: "421201", Activo: true}); err == nil {
		t.Error("a till with a cash account that is not 10")
	}
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "c1", Nombre: "Caja 1", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{CtaTarjeta: "104101", AnexoTarjeta: "1931234567"}); err != nil {
		t.Fatal(err)
	}
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbrirTurno(ctx, emp, 0, caja, 0); err == nil {
		t.Error("two shifts open on a till")
	}

	// two coffees paid with a 50 note
	r, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "cafe", Cantidad: "2"}},
		Pagos: []Pago{{Medio: "efectivo", Importe: 5000}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 2360 || r.Vuelto != 2640 || r.CpeID == 0 {
		t.Fatalf("sale %+v", r)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Factura, Items: []ItemVenta{{Producto: "CAFE"}}}); err == nil ||
		!strings.Contains(err.Error(), "RUC") {
		t.Errorf("a factura without RUC: %v", err)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "TE"}}}); err == nil {
		t.Error("sold a product that does not exist")
	}
	r2, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Factura, ClienteDoc: "20100070970", ClienteNombre: "CLIENTE SAC", ClienteDireccion: "AV. LIMA 123",
		Items: []ItemVenta{{Producto: "CAFE"}}, Pagos: []Pago{{Medio: "tarjeta", Importe: 1180, Referencia: "VOUCHER 123"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Aviso != "" && strings.Contains(r2.Aviso, "borrador") {
		t.Fatalf("not issued: %s", r2.Aviso)
	}
	if err := s.Mover(ctx, emp, 0, turno, Movimiento{Tipo: "retiro", Importe: 1000, Motivo: "A la caja fuerte"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mover(ctx, emp, 0, turno, Movimiento{Tipo: "retiro", Importe: 1000}); err == nil {
		t.Error("a withdrawal without a reason")
	}

	res, err := s.Turno(ctx, emp, turno)
	if err != nil {
		t.Fatal(err)
	}
	if res.Turno.Ventas != 2 || res.Total != 3540 || res.PorMedio["efectivo"] != 2360 || res.PorMedio["tarjeta"] != 1180 ||
		res.EfectivoEsperado() != 10000+2360-1000 || res.PorContabilizar != 2 {
		t.Fatalf("shift %+v expected %v", res, res.EfectivoEsperado().Display())
	}
	if res.Ventas[1].Documento != "B001-1" || res.Ventas[1].Estado != facturacion.Aceptado || res.Ventas[1].Recibido != 5000 {
		t.Errorf("sales %+v", res.Ventas)
	}

	// closing: the cash is 0.60 short and the payments become receipts
	aviso, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 11300})
	if err != nil || !strings.Contains(aviso, "2 recibos") {
		t.Fatalf("closing %q %v", aviso, err)
	}
	res, _ = s.Turno(ctx, emp, turno)
	if res.Abierta() || res.Diferencia() != -60 || res.PorContabilizar != 0 {
		t.Errorf("closed %+v difference %v", res.Turno, res.Diferencia().Display())
	}
	docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy()})
	if len(docs) != 0 {
		t.Errorf("receivables left %+v", docs)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "CAFE"}}}); err == nil {
		t.Error("sold on a closed shift")
	}
	if n, _, err := s.Contabilizar(ctx, emp, 0, turno); err != nil || n != 0 {
		t.Errorf("posted twice: %d %v", n, err)
	}
}
