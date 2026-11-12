package facturacion

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/see"
)

// cdrRetencion is a CDR zip with a response code, base64 encoded.
func cdrRetencion(t *testing.T, codigo string) string {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("R-20101710913-20-R001-1.xml")
	w.Write([]byte(`<ApplicationResponse xmlns="urn:oasis:names:specification:ubl:schema:xsd:ApplicationResponse-2"
		xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
		xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">
		<cac:DocumentResponse><cac:Response><cbc:ResponseCode>` + codigo + `</cbc:ResponseCode>
		<cbc:Description>El Comprobante de Retencion ha sido aceptado</cbc:Description></cac:Response></cac:DocumentResponse></ApplicationResponse>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestRetenciones(t *testing.T) {
	s, _, ctx, emp := setup(t)
	// SUNAT's service for other vouchers: keeps what it receives
	var recibido []byte
	var accion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		accion = r.Header.Get("SOAPAction")
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.Contains(string(body), "sendBill"):
			recibido = body
			w.Write([]byte(`<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><br:sendBillResponse xmlns:br="http://service.sunat.gob.pe">
				<applicationResponse>` + cdrRetencion(t, "0") + `</applicationResponse></br:sendBillResponse></soap:Body></soap:Envelope>`))
		case strings.Contains(string(body), "sendSummary"):
			w.Write([]byte(`<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><br:sendSummaryResponse xmlns:br="http://service.sunat.gob.pe">
				<ticket>tk-rr</ticket></br:sendSummaryResponse></soap:Body></soap:Envelope>`))
		case strings.Contains(string(body), "getStatus"):
			w.Write([]byte(`<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><br:getStatusResponse xmlns:br="http://service.sunat.gob.pe">
				<status><statusCode>0</statusCode><content>` + cdrRetencion(t, "0") + `</content></status></br:getStatusResponse></soap:Body></soap:Envelope>`))
		}
	}))
	t.Cleanup(srv.Close)
	s.urlOtros = srv.URL

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PRUEBA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	cert, _ := x509.ParseCertificate(der)
	pfx, _ := pkcs12.Modern.Encode(key, cert, nil, "clave-pfx")
	// the vouchers go by NUBEFACT; the withholding receipts still go direct with the certificate
	cfg := Config{EmpresaID: emp, Canal: "nubefact", Ambiente: "beta", SolUsuario: "MODDATOS", Ubigeo: "150101", Direccion: "AV. PRUEBA 123",
		Distrito: "LIMA", Provincia: "LIMA", Departamento: "LIMA", NubefactRuta: "https://api.nubefact.com/x"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{NubefactToken: "tk", ClaveSOL: "clave", Certificado: pfx, CertificadoClave: "clave-pfx"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: see.TipoRetencion, Activo: true}); err == nil {
		t.Error("withholding series starting with F accepted")
	}

	// a paid batch: invoice of S/ 1,180 paid with S/ 35.40 withheld
	s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal) VALUES ($1, $2, 'FT', 'FACTURA', '01')
		ON CONFLICT (empresa_id, tabla, clave) DO UPDATE SET codigo_fiscal='01'`, emp, contab.TablaTiposDocumento)
	var asiento, compra int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO comprobantes (empresa_id, anio, mes, subdiario, numero, fecha, moneda, tipo_cambio)
		VALUES ($1, 2026, 11, '06', '110001', '2026-11-10', 'MN', 1) RETURNING id`, emp).Scan(&asiento); err != nil {
		t.Fatal(err)
	}
	s.pool.QueryRow(ctx, `INSERT INTO comprobantes (empresa_id, anio, mes, subdiario, numero, fecha, moneda, tipo_cambio)
		VALUES ($1, 2026, 11, '05', '110001', '2026-11-02', 'MN', 1) RETURNING id`, emp).Scan(&compra)
	if _, err := s.pool.Exec(ctx, `INSERT INTO registros (empresa_id, comprobante_id, libro, anio, mes, fecha_emision, tipo_doc, serie, numero,
			doc_identidad_tipo, doc_identidad, razon_social, base, igv, total)
		VALUES ($1, $2, 'C', 2026, 11, '2026-11-02', 'FT', 'E001', '45', '6', '20100070970', 'PROVEEDOR SAC', 1000, 180, 1180)`, emp, compra); err != nil {
		t.Fatal(err)
	}
	var pago int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO programaciones_pago (empresa_id, numero, fecha, moneda, cuenta_caja, comprobante_id)
		VALUES ($1, 1, '2026-11-10', 'MN', '104101', NULL) RETURNING id`, emp).Scan(&pago); err != nil {
		t.Fatal(err)
	}
	s.pool.Exec(ctx, `INSERT INTO programaciones_pago_lineas (programacion_id, linea, cuenta, anexo_codigo, proveedor, tipo_doc, num_doc, importe, retencion)
		VALUES ($1, 1, '421201', '20100070970', 'PROVEEDOR SAC', 'FT', 'E001-45', 1180, 35.40)`, pago)

	if _, err := s.GenerarRetenciones(ctx, emp, 0, pago); err == nil || !strings.Contains(err.Error(), "registre primero el pago") {
		t.Fatalf("unpaid batch: %v", err)
	}
	s.pool.Exec(ctx, `UPDATE programaciones_pago SET comprobante_id=$2 WHERE id=$1`, pago, asiento)
	if _, err := s.GenerarRetenciones(ctx, emp, 0, pago); err == nil || !strings.Contains(err.Error(), "agregue una serie") {
		t.Fatalf("without a series: %v", err)
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "R001", Tipo: see.TipoRetencion, Activo: true}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.GenerarRetenciones(ctx, emp, 0, pago)
	if err != nil || len(ids) != 1 {
		t.Fatalf("drafts %v %v", ids, err)
	}
	if _, err := s.GenerarRetenciones(ctx, emp, 0, pago); err == nil {
		t.Error("withholdings issued twice")
	}
	r, _ := s.Retencion(ctx, emp, ids[0])
	d := r.Datos.Documentos[0]
	if r.Estado != Borrador || r.TotalRetenido != 3540 || r.TotalPagado != 114460 || d.Tipo != "01" || d.Numero != "E001-45" ||
		d.Fecha != "2026-11-02" || d.Total != "1180.00" || r.Datos.Nombre != "PROVEEDOR SAC" {
		t.Fatalf("draft %+v", r)
	}

	msg, err := s.EmitirRetencion(ctx, emp, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	r, _ = s.Retencion(ctx, emp, ids[0])
	if !strings.Contains(msg, "aceptó") || r.Estado != Aceptado || r.Datos.Numero != 1 || !r.TieneXML || !r.TieneCDR || r.Hash == "" {
		t.Fatalf("issued %q %+v", msg, r)
	}
	if accion != "urn:sendBill" {
		t.Errorf("SOAP action %q", accion)
	}
	// the zip sent holds the signed Retention
	xml, nombre, err := s.ArchivoRetencion(ctx, emp, ids[0], "xml")
	if err != nil || nombre != "20101710913-20-R001-1.xml" {
		t.Fatalf("file %q %v", nombre, err)
	}
	for _, w := range []string{`<Retention xmlns="urn:sunat:names:specification:ubl:peru:schema:xsd:Retention-1"`, `<cbc:ID>R001-1</cbc:ID>`,
		`<sac:SUNATRetentionSystemCode>01</sac:SUNATRetentionSystemCode>`, `<cbc:TotalInvoiceAmount currencyID="PEN">35.40</cbc:TotalInvoiceAmount>`,
		`<sac:SUNATTotalPaid currencyID="PEN">1144.60</sac:SUNATTotalPaid>`, `<cbc:ID schemeID="01">E001-45</cbc:ID>`,
		`<sac:SUNATNetTotalPaid currencyID="PEN">1144.60</sac:SUNATNetTotalPaid>`, `<ds:Signature`, `<cbc:ID schemeID="6">20100070970</cbc:ID>`} {
		if !strings.Contains(string(xml), w) {
			t.Errorf("XML without %s", w)
		}
	}
	if !strings.Contains(string(recibido), "20101710913-20-R001-1.zip") {
		t.Error("zip name not sent")
	}
	if err := s.EliminarRetencion(ctx, emp, ids[0]); err == nil {
		t.Error("accepted receipt deleted")
	}

	// reversal: comunicación de reversión with a ticket
	if _, err := s.RevertirRetencion(ctx, emp, ids[0], ""); err == nil {
		t.Error("reversal without a reason")
	}
	msg, err = s.RevertirRetencion(ctx, emp, ids[0], "pago anulado")
	if err != nil {
		t.Fatal(err)
	}
	r, _ = s.Retencion(ctx, emp, ids[0])
	if r.Estado != Anulado || !strings.Contains(msg, "anulado") || r.MotivoBaja != "pago anulado" {
		t.Fatalf("reverted %q %+v", msg, r)
	}
	// once reverted, the batch's withholdings can be issued again
	if ids2, err := s.GenerarRetenciones(ctx, emp, 0, pago); err != nil || len(ids2) != 1 {
		t.Fatalf("again after the reversal %v %v", ids2, err)
	}
}
