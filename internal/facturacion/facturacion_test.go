package facturacion

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"contabb/internal/contab"
	"contabb/internal/db"
	_ "contabb/internal/localization/pe"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/secreto"
)

// canalFalso answers like an OSE and remembers what it got.
type canalFalso struct {
	estado  string
	enviado []cpe.Comprobante
}

func (c *canalFalso) Emitir(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	c.enviado = append(c.enviado, *v)
	return Resultado{Estado: c.estado, PDF: "https://ose/cpe.pdf", Descripcion: "respuesta"}, nil
}
func (c *canalFalso) Consultar(ctx context.Context, tipo, serie string, n int) (Resultado, error) {
	return Resultado{Estado: Aceptado}, nil
}
func (c *canalFalso) Anular(ctx context.Context, v *cpe.Comprobante, m, idBaja string) (Resultado, error) {
	return Resultado{Estado: Anulado}, nil
}
func (c *canalFalso) ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (Resultado, error) {
	return Resultado{Estado: Anulado}, nil
}

func setup(t *testing.T) (*Service, *canalFalso, context.Context, int) {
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
	pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-10-29',3.446,3.452)`)
	k := make([]byte, 32)
	rand.Read(k)
	caja, _ := secreto.New(base64.StdEncoding.EncodeToString(k))
	s := New(pool, cs, caja)
	falso := &canalFalso{estado: Aceptado}
	s.canal = func(c Config) (Canal, error) { return falso, nil }
	return s, falso, ctx, emp
}

func factura() cpe.Comprobante {
	return cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", FechaEmision: "2026-10-29", Moneda: "PEN", ClienteTipoDoc: "6",
		ClienteDoc: "20101710913", ClienteNombre: "INMUEBLES SAN DIEGO S A", ClienteDireccion: "LIMA",
		Items: []cpe.Item{
			{Unidad: "ZZ", Descripcion: "SERVICIO", Cantidad: "1", ValorUnitario: "1000", TipoIGV: 1},
			{Unidad: "NIU", Descripcion: "LIBRO", Cantidad: "2", ValorUnitario: "50", TipoIGV: 8},
		}}
}

func TestEmisionCompleta(t *testing.T) {
	s, falso, ctx, emp := setup(t)
	cfg := Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x", Subdiario: "02",
		CtaCobrarMN: "1212", CtaIGV: "4011", CtaVentas: "7032"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{NubefactToken: "tk-secreto"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Config(ctx, emp)
	if !got.TieneToken || got.token != "tk-secreto" {
		t.Fatalf("token not stored encrypted and readable: %+v", got)
	}
	var crudo []byte
	s.pool.QueryRow(ctx, `SELECT nubefact_token FROM facturacion_config WHERE empresa_id=$1`, emp).Scan(&crudo)
	if string(crudo) == "tk-secreto" || len(crudo) == 0 {
		t.Fatal("token stored in clear")
	}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Config(ctx, emp); got.token != "tk-secreto" {
		t.Fatal("empty token field erased the stored one")
	}

	if _, err := s.Guardar(ctx, emp, 0, 0, factura()); err == nil {
		t.Fatal("draft accepted without an enabled series")
	}
	for _, x := range []Serie{{Serie: "F001", Tipo: cpe.Factura, Activo: true}, {Serie: "FC01", Tipo: cpe.NotaCredito, Activo: true}} {
		if err := s.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "B001", Tipo: cpe.Factura, Activo: true}); err == nil {
		t.Error("factura series starting with B accepted")
	}
	id, err := s.Guardar(ctx, emp, 0, 0, factura())
	if err != nil {
		t.Fatal(err)
	}
	aviso, err := s.Emitir(ctx, emp, 0, id)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Documento(ctx, emp, id)
	if d.Estado != Aceptado || d.Datos.Numero != 1 || d.ComprobanteID == 0 || d.PDF == "" {
		t.Fatalf("emitted %+v (aviso %q)", d, aviso)
	}
	if len(falso.enviado) != 1 || falso.enviado[0].Totales.Total != "1280.00" {
		t.Fatalf("sent %+v", falso.enviado)
	}
	v, err := s.contab.Get(ctx, emp, d.ComprobanteID)
	if err != nil || v.TotalDebe != v.TotalHaber || v.TotalDebe != money.Amount(128000) {
		t.Fatalf("entry %+v %v", v, err)
	}
	reg, err := s.contab.RegistroDeComprobante(ctx, emp, d.ComprobanteID)
	if err != nil || reg == nil || reg.Base != 100000 || reg.IGV != 18000 || reg.NoGravado != 10000 || reg.Origen != contab.OrigenCPE ||
		reg.TipoFiscal != "01" || reg.Serie != "F001" || reg.Numero != "1" {
		t.Fatalf("register %+v %v", reg, err)
	}

	// credit note: reversed entry, negative register
	nc := factura()
	nc.Tipo, nc.Serie, nc.RefTipo, nc.RefSerie, nc.RefNumero, nc.TipoNotaCredito = cpe.NotaCredito, "FC01", cpe.Factura, "F001", 1, 1
	ncID, err := s.Guardar(ctx, emp, 0, 0, nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Emitir(ctx, emp, 0, ncID); err != nil {
		t.Fatal(err)
	}
	dnc, _ := s.Documento(ctx, emp, ncID)
	regNC, _ := s.contab.RegistroDeComprobante(ctx, emp, dnc.ComprobanteID)
	if regNC == nil || regNC.Total != -128000 || regNC.RefSerie != "F001" || regNC.RefFecha.IsZero() {
		t.Fatalf("credit note register %+v", regNC)
	}

	// cancellation voids the entry
	if _, err := s.Anular(ctx, emp, id, "error en el precio"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Documento(ctx, emp, id)
	v, _ = s.contab.Get(ctx, emp, d.ComprobanteID)
	if d.Estado != Anulado || v.Estado != "A" || d.MotivoBaja != "ERROR EN EL PRECIO" {
		t.Fatalf("after cancellation: %s, entry %s", d.Estado, v.Estado)
	}

	// a rejected voucher keeps its number and gets no entry
	falso.estado = Rechazado
	id2, _ := s.Guardar(ctx, emp, 0, 0, factura())
	if _, err := s.Emitir(ctx, emp, 0, id2); err != nil {
		t.Fatal(err)
	}
	d2, _ := s.Documento(ctx, emp, id2)
	if d2.Estado != Rechazado || d2.Datos.Numero != 2 || d2.ComprobanteID != 0 {
		t.Fatalf("rejected %+v", d2)
	}
	if _, err := s.Guardar(ctx, emp, 0, id2, factura()); err == nil {
		t.Error("a sent voucher was edited")
	}
}

func TestProductos(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "srv1", Descripcion: "Asesoría", Unidad: "zz", ValorUnitario: "150.5", TipoIGV: 1,
		CuentaVentas: "7032", Activo: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "X", Descripcion: "X", ValorUnitario: "-1", TipoIGV: 1}); err == nil {
		t.Error("negative price accepted")
	}
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "Y", Descripcion: "Y", ValorUnitario: "1", TipoIGV: 1, CuentaVentas: "70"}); err == nil {
		t.Error("title account accepted as sales account")
	}
	l, err := s.Productos(ctx, emp, "ase", true)
	if err != nil || len(l) != 1 || l[0].Codigo != "SRV1" || l[0].Unidad != "ZZ" || l[0].ValorUnitario != "150.5" {
		t.Fatalf("%+v %v", l, err)
	}
}

// TestSunatBeta issues a voucher through the direct channel against
// SUNAT's public beta (fictitious RUC, generic MODDATOS user).
func TestSunatBeta(t *testing.T) {
	if os.Getenv("CONTABB_SUNAT_BETA") != "1" {
		t.Skip("CONTABB_SUNAT_BETA no está activado")
	}
	s, _, ctx, _ := setup(t)
	s.canal = s.canalReal
	emp, err := s.contab.CrearEmpresa(ctx, "0002", "EMPRESA DE PRUEBA SAC", "20000000001", "PE")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PRUEBA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	cert, _ := x509.ParseCertificate(der)
	pfx, err := pkcs12.Modern.Encode(key, cert, nil, "clave-pfx")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{EmpresaID: emp, Canal: "sunat", Ambiente: "beta", SolUsuario: "MODDATOS", Ubigeo: "150101",
		Direccion: "AV. PRUEBA 123", Distrito: "LIMA", Provincia: "LIMA", Departamento: "LIMA", Subdiario: "02",
		CtaCobrarMN: "1212", CtaIGV: "4011", CtaVentas: "7032"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{ClaveSOL: "moddatos", Certificado: pfx, CertificadoClave: "clave-pfx"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{Certificado: pfx, CertificadoClave: "mala"}); err == nil {
		t.Error("certificate with a wrong password accepted")
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Ultimo: int(time.Now().Unix() % 90000000), Activo: true}); err != nil {
		t.Fatal(err)
	}
	v := factura()
	v.ClienteDoc = "20123456786"
	id, err := s.Guardar(ctx, emp, 0, 0, v)
	if err != nil {
		t.Fatal(err)
	}
	aviso, err := s.Emitir(ctx, emp, 0, id)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Documento(ctx, emp, id)
	t.Logf("estado %s, %s %s · %s", d.Estado, d.Codigo, d.Descripcion, aviso)
	if d.Estado != Aceptado || !d.TieneXML || !d.TieneCDR || d.Hash == "" || d.ComprobanteID == 0 {
		t.Fatalf("direct emission: %+v", d)
	}
	xml, nombre, err := s.Archivo(ctx, emp, id, "xml")
	if err != nil || len(xml) == 0 || nombre != fmt.Sprintf("20000000001-01-F001-%d.xml", d.Datos.Numero) {
		t.Fatalf("archivo %q %v", nombre, err)
	}

	// cancellation: comunicación de baja with a ticket, queried until SUNAT answers
	time.Sleep(3 * time.Second)
	msg, err := s.Anular(ctx, emp, id, "error en el precio")
	if err != nil {
		t.Fatal(err)
	}
	d, _ = s.Documento(ctx, emp, id)
	if d.Estado != BajaPendiente || d.TicketBaja == "" || d.IDBaja != "RA-"+time.Now().Format("20060102")+"-1" {
		t.Fatalf("after Anular: %s %q %q (%s)", d.Estado, d.TicketBaja, d.IDBaja, msg)
	}
	for i := 0; i < 10 && d.Estado == BajaPendiente; i++ {
		time.Sleep(3 * time.Second)
		if msg, err = s.Consultar(ctx, emp, 0, id); err != nil {
			t.Fatal(err)
		}
		d, _ = s.Documento(ctx, emp, id)
	}
	t.Logf("baja: %s · %s", d.Estado, msg)
	entry, _ := s.contab.Get(ctx, emp, d.ComprobanteID)
	if d.Estado != Anulado || entry.Estado != "A" {
		t.Fatalf("cancellation: %s, entry %s", d.Estado, entry.Estado)
	}
	var cdrBaja []byte
	s.pool.QueryRow(ctx, `SELECT cdr_baja FROM cpe WHERE id=$1`, id).Scan(&cdrBaja)
	if len(cdrBaja) == 0 {
		t.Error("the cancellation CDR was not kept")
	}
}

// TestGenerarAsiento covers a voucher accepted without entry (the setup was
// incomplete) and the rebuilding of an existing entry.
func TestGenerarAsiento(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	cfg := Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x", Subdiario: "02",
		CtaCobrarMN: "1212", CtaIGV: "4011"} // no sales account yet
	if err := s.GuardarConfig(ctx, cfg, Credenciales{NubefactToken: "tk"}); err != nil {
		t.Fatal(err)
	}
	f := factura()
	f.Items[0].CuentaVentas = "1212" // a receivable, not an income account
	if _, err := s.Guardar(ctx, emp, 0, 0, f); err == nil || !strings.Contains(err.Error(), "1212") {
		t.Fatalf("draft with a receivable as sales account: %v", err)
	}
	f.Items[0].CuentaVentas = ""
	id, err := s.Guardar(ctx, emp, 0, 0, f)
	if err != nil {
		t.Fatal(err)
	}
	if aviso, err := s.Emitir(ctx, emp, 0, id); err != nil || !strings.Contains(aviso, "No se generó") {
		t.Fatalf("emission without sales account: %q %v", aviso, err)
	}
	if _, err := s.GenerarAsiento(ctx, emp, 0, id, []string{"1212"}); err == nil {
		t.Fatal("receivable accepted as sales account")
	}
	cfg.CtaVentas = "7011" // the setup is completed afterwards
	if err := s.GuardarConfig(ctx, cfg, Credenciales{}); err != nil {
		t.Fatal(err)
	}
	// receivables of the full plan ask for a due date; a cash sale is due when issued
	s.pool.Exec(ctx, `UPDATE cuentas SET requiere_venc=true WHERE empresa_id=$1 AND codigo='1212'`, emp)
	if aviso, err := s.GenerarAsiento(ctx, emp, 0, id, []string{"7032", ""}); err != nil || !strings.Contains(aviso, "generado") {
		t.Fatalf("generate: %q %v", aviso, err)
	}
	d, _ := s.Documento(ctx, emp, id)
	if d.ComprobanteID == 0 || d.Datos.Items[0].CuentaVentas != "7032" {
		t.Fatalf("entry not linked or accounts not kept: %+v", d)
	}
	primero := d.ComprobanteID
	if aviso, err := s.GenerarAsiento(ctx, emp, 0, id, []string{"7032", "7032"}); err != nil || !strings.Contains(aviso, "actualizado") {
		t.Fatalf("rebuild: %q %v", aviso, err)
	}
	d, _ = s.Documento(ctx, emp, id)
	v, err := s.contab.Get(ctx, emp, d.ComprobanteID)
	if d.ComprobanteID != primero || err != nil || v.TotalDebe != v.TotalHaber || v.TotalDebe != money.Amount(128000) {
		t.Fatalf("rebuilt entry %d (was %d): %+v %v", d.ComprobanteID, primero, v, err)
	}
	cuentas := map[string]bool{}
	for _, l := range v.Lines {
		cuentas[l.Cuenta] = true
	}
	if cuentas["7011"] || !cuentas["7032"] {
		t.Fatalf("lines %+v", v.Lines)
	}
	var registros int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM registros WHERE comprobante_id=$1`, primero).Scan(&registros)
	if registros != 1 {
		t.Fatalf("%d register entries", registros)
	}
}

func TestProgramarYEliminarPruebas(t *testing.T) {
	s, falso, ctx, emp := setup(t)
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	cfg := Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x", Subdiario: "02",
		CtaCobrarMN: "1212", CtaIGV: "4011", CtaVentas: "7032"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{NubefactToken: "tk"}); err != nil {
		t.Fatal(err)
	}
	hoy := time.Now().In(zonaPeru)
	f := factura()
	f.FechaEmision = hoy.Format("2006-01-02")
	s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US',$1,3.4,3.5) ON CONFLICT DO NOTHING`, hoy.Format("2006-01-02"))
	id, err := s.Guardar(ctx, emp, 0, 0, f)
	if err != nil {
		t.Fatal(err)
	}
	for _, mal := range []time.Time{hoy.Add(-time.Hour), hoy.AddDate(0, 0, PlazoEnvio+1)} {
		if err := s.Programar(ctx, emp, 0, id, mal); err == nil {
			t.Errorf("schedule %v accepted", mal)
		}
	}
	if err := s.Programar(ctx, emp, 0, id, hoy.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.EnviarProgramados(context.Background())
	if d, _ := s.Documento(ctx, emp, id); d.Estado != Borrador || d.Programado.IsZero() {
		t.Fatalf("sent before its time: %+v", d)
	}
	s.pool.Exec(ctx, `UPDATE cpe SET envio_programado = now() - interval '1 minute' WHERE id=$1`, id)
	s.EnviarProgramados(context.Background())
	d, _ := s.Documento(ctx, emp, id)
	if d.Estado != Aceptado || !d.Programado.IsZero() || d.ComprobanteID == 0 || !d.EsPrueba() || len(falso.enviado) != 1 {
		t.Fatalf("scheduled sending: %+v", d)
	}

	// a test voucher goes away with its entry and register document
	if err := s.Eliminar(ctx, emp, id); err != nil {
		t.Fatal(err)
	}
	var quedan int
	s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM cpe WHERE id=$1) + (SELECT count(*) FROM comprobantes WHERE id=$2)
		+ (SELECT count(*) FROM registros WHERE comprobante_id=$2)`, id, d.ComprobanteID).Scan(&quedan)
	if quedan != 0 {
		t.Fatalf("%d rows left", quedan)
	}

	// a production voucher stays
	cfg.Ambiente = "produccion"
	s.GuardarConfig(ctx, cfg, Credenciales{})
	id2, _ := s.Guardar(ctx, emp, 0, 0, f)
	if _, err := s.Emitir(ctx, emp, 0, id2); err != nil {
		t.Fatal(err)
	}
	if err := s.Eliminar(ctx, emp, id2); err == nil {
		t.Fatal("production voucher deleted")
	}
}
