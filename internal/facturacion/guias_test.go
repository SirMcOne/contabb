package facturacion

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"contabb/internal/localization/pe/gre"
)

// cdrGuia is the CDR SUNAT gives a guía, with the address of its QR code.
func cdrGuia(t *testing.T, codigo string) string {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("R-20101710913-09-T001-1.xml")
	w.Write([]byte(`<ApplicationResponse xmlns="urn:oasis:names:specification:ubl:schema:xsd:ApplicationResponse-2"
		xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
		xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">
		<cac:DocumentResponse><cac:Response><cbc:ResponseCode>` + codigo + `</cbc:ResponseCode><cbc:Description>La Guia ha sido procesada</cbc:Description></cac:Response>
		<cac:DocumentReference><cbc:ID>T001-1</cbc:ID><cbc:DocumentDescription>https://e-factura.sunat.gob.pe/v1/contribuyente/gre/comprobantes/descargaqr?hashqr=abc</cbc:DocumentDescription></cac:DocumentReference>
		</cac:DocumentResponse></ApplicationResponse>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestGuiaDirecta(t *testing.T) {
	s, _, ctx, emp := setup(t)
	// SUNAT's guías API: each ticket answers with the next state of the queue
	var respuestas []string
	var enviados []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/clientessol/cid/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"tok"}`))
	})
	mux.HandleFunc("POST /v1/contribuyente/gem/comprobantes/{nombre}", func(w http.ResponseWriter, r *http.Request) {
		enviados = append(enviados, r.PathValue("nombre"))
		w.Write([]byte(`{"numTicket":"tk-` + r.PathValue("nombre") + `"}`))
	})
	mux.HandleFunc("GET /v1/contribuyente/gem/comprobantes/envios/{ticket}", func(w http.ResponseWriter, r *http.Request) {
		if len(respuestas) == 0 {
			w.Write([]byte(`{"codRespuesta":"98"}`))
			return
		}
		w.Write([]byte(respuestas[0]))
		respuestas = respuestas[1:]
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.api.GREBeta, s.api.Espera = srv.URL, time.Millisecond

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PRUEBA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	cert, _ := x509.ParseCertificate(der)
	pfx, _ := pkcs12.Modern.Encode(key, cert, nil, "clave-pfx")
	cfg := Config{EmpresaID: emp, Canal: "sunat", Ambiente: "beta", SolUsuario: "GUIAS", Ubigeo: "150101", Direccion: "AV. PRUEBA 123",
		APIClientID: "cid"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{ClaveSOL: "clave", Certificado: pfx, CertificadoClave: "clave-pfx", APISecreto: "sec"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F002", Tipo: gre.Remitente, Activo: true}); err == nil {
		t.Error("guía series starting with F accepted")
	}
	for _, x := range []Serie{{Serie: "T001", Tipo: gre.Remitente, Activo: true}, {Serie: "F001", Tipo: "01", Activo: true}} {
		if err := s.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}

	// from an issued invoice (through the fake OSE): its customer, goods and number
	fid, err := s.Guardar(ctx, emp, 0, 0, factura())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuiaDesdeCPE(ctx, emp, fid); err == nil {
		t.Error("guía made from a draft")
	}
	if _, err := s.Emitir(ctx, emp, 0, fid); err != nil {
		t.Fatal(err)
	}
	g, err := s.GuiaDesdeCPE(ctx, emp, fid)
	if err != nil {
		t.Fatal(err)
	}
	if g.DestinatarioDoc != "20101710913" || len(g.Items) != 2 || g.Items[1].Cantidad != "2" || g.Documentos[0].Numero != "F001-1" ||
		g.Partida.Ubigeo != "150101" || g.Llegada.Direccion != "LIMA" {
		t.Fatalf("guía from the invoice: %+v", g)
	}
	g.Serie, g.Peso, g.Llegada.Ubigeo, g.Placa = "T001", "30", "150131", "ABC123"
	g.Conductor = gre.Conductor{TipoDoc: "1", Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q12345678"}
	if _, err := s.GuardarGuia(ctx, emp, 0, 0, fid, gre.Guia{Serie: "T001"}); err == nil {
		t.Error("empty guía saved")
	}
	id, err := s.GuardarGuia(ctx, emp, 0, 0, fid, g)
	if err != nil {
		t.Fatal(err)
	}

	// SUNAT is still processing on the first check, then accepts
	respuestas = []string{`{"codRespuesta":"98"}`, `{"codRespuesta":"0","indCdrGenerado":"1","arcCdr":"` + cdrGuia(t, "0") + `"}`}
	aviso, err := s.EmitirGuia(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Guia(ctx, emp, id)
	if !strings.Contains(aviso, "aceptó") || d.Estado != Aceptado || !d.TieneXML || !d.TieneCDR || d.Hash == "" || d.Ticket != "tk-20101710913-09-T001-1" ||
		!strings.HasPrefix(d.QR, "https://e-factura.sunat.gob.pe/") || d.Datos.Numero != 1 || d.Datos.HoraEmision == "" || d.CPEID != fid {
		t.Fatalf("%q %+v", aviso, d)
	}
	if l, _ := s.GuiasDeCPE(ctx, emp, fid); len(l) != 1 || l[0].ID != id {
		t.Errorf("guías of the invoice: %+v", l)
	}
	if _, nombre, err := s.ArchivoGuia(ctx, emp, id, "cdr"); err != nil || nombre != "R-20101710913-09-T001-1.zip" {
		t.Errorf("CDR %q %v", nombre, err)
	}
	if _, err := s.EmitirGuia(ctx, emp, id); err == nil {
		t.Error("guía sent twice")
	}

	// not processed (exception): back to draft with its number, then sent again
	g.Documentos = nil
	id2, err := s.GuardarGuia(ctx, emp, 0, 0, 0, g)
	if err != nil {
		t.Fatal(err)
	}
	respuestas = []string{`{"codRespuesta":"99","error":{"numError":"1085","desError":"Debe enviar el documento"}}`}
	aviso, _ = s.EmitirGuia(ctx, emp, id2)
	d, _ = s.Guia(ctx, emp, id2)
	if d.Estado != Borrador || d.Datos.Numero != 2 || !strings.Contains(aviso, "Debe enviar el documento") {
		t.Fatalf("exception: %q %+v", aviso, d)
	}
	g.Observaciones = "corregida"
	if _, err := s.GuardarGuia(ctx, emp, 0, id2, 0, g); err != nil {
		t.Fatal(err)
	}
	respuestas = nil // stays in process: checked later
	if aviso, _ = s.EmitirGuia(ctx, emp, id2); !strings.Contains(aviso, "aún no responde") {
		t.Errorf("pending: %q", aviso)
	}
	respuestas = []string{`{"codRespuesta":"99","indCdrGenerado":"1","arcCdr":"` + cdrGuia(t, "2775") + `"}`}
	if aviso, err = s.ConsultarGuia(ctx, emp, id2); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Guia(ctx, emp, id2)
	if d.Estado != Rechazado || d.Codigo != "2775" || d.Datos.Numero != 2 || d.Datos.Observaciones != "corregida" {
		t.Fatalf("rejected: %q %+v", aviso, d)
	}
	if strings.Join(enviados, " ") != "20101710913-09-T001-1 20101710913-09-T001-2 20101710913-09-T001-2" {
		t.Errorf("sent %q", enviados)
	}

	// cancelled in SUNAT Operaciones en Línea, recorded here; test guías can be deleted
	if err := s.AnularGuia(ctx, emp, id2, "x"); err == nil {
		t.Error("a rejected guía cancelled")
	}
	if err := s.AnularGuia(ctx, emp, id, "se canceló el traslado"); err != nil {
		t.Fatal(err)
	}
	if d, _ = s.Guia(ctx, emp, id); d.Estado != Anulado || d.MotivoBaja != "SE CANCELÓ EL TRASLADO" {
		t.Errorf("cancelled: %+v", d)
	}
	if err := s.EliminarGuia(ctx, emp, id); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Guias(ctx, emp, time.Now().Year(), 0); len(l) != 1 {
		t.Errorf("list after deleting: %+v", l)
	}
}
