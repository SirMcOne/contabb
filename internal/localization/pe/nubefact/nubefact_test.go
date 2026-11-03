package nubefact

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
)

func factura() *cpe.Comprobante {
	v := &cpe.Comprobante{Tipo: cpe.Factura, Serie: "FFF1", Numero: 7, FechaEmision: "2026-10-29", Moneda: "USD", TipoCambio: "3.452",
		Operacion: 1, ClienteTipoDoc: "6", ClienteDoc: "20101710913", ClienteNombre: "INMUEBLES SAN DIEGO S A", ClienteDireccion: "LIMA",
		Items:  []cpe.Item{{Unidad: "ZZ", Descripcion: "SERVICIO", Cantidad: "5", ValorUnitario: "20", TipoIGV: 1}},
		Cuotas: []cpe.Cuota{{Fecha: "2026-11-30", Importe: "118"}},
		Extra:  map[string]any{"nubecont_tipo_de_venta_codigo": "V01", "total": "999"}}
	if err := cpe.Calcular(v); err != nil {
		panic(err)
	}
	return v
}

func TestDocumento(t *testing.T) {
	d, err := Documento(factura())
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{"tipo_de_comprobante": 1, "moneda": 2, "fecha_de_emision": "29-10-2026", "total_gravada": "100.00",
		"total_igv": "18.00", "total": "118.00", "total_exonerada": "", "medio_de_pago": "credito",
		"nubecont_tipo_de_venta_codigo": "V01", "codigo_unico": "01-FFF1-7"}
	for k, want := range checks {
		if d[k] != want {
			t.Errorf("%s = %#v, want %#v", k, d[k], want)
		}
	}
	it := d["items"].([]map[string]any)[0]
	if it["precio_unitario"] != "23.6" || it["subtotal"] != "100.00" || it["tipo_de_igv"] != 1 || it["total"] != "118.00" {
		t.Errorf("item %v", it)
	}
	q := d["venta_al_credito"].([]map[string]any)[0]
	if q["fecha_de_pago"] != "30-11-2026" || q["cuota"] != 1 {
		t.Errorf("cuota %v", q)
	}
}

func TestEnvio(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tk" || r.Header.Get("Content-Type") != "application/json" {
			w.Write([]byte(`{"errors":"No se pudo autenticar","codigo":10}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		switch got["operacion"] {
		case "generar_comprobante":
			w.Write([]byte(`{"tipo_de_comprobante":1,"serie":"FFF1","numero":7,"enlace":"https://x/cpe/1","enlace_del_pdf":"https://x/cpe/1.pdf",
				"aceptada_por_sunat":true,"sunat_description":"La Factura numero FFF1-7, ha sido aceptada","sunat_note":null,
				"sunat_responsecode":"0","sunat_soap_error":"","cadena_para_codigo_qr":"20101710913 | 01 | FFF1 | 000007","codigo_hash":"abc="}`))
		case "consultar_comprobante":
			w.Write([]byte(`{"errors":"El documento indicado no existe o no fue enviado a NubeFacT","codigo":24}`))
		default:
			w.Write([]byte(`{"numero":7,"sunat_ticket_numero":"1494358661332","aceptada_por_sunat":false,"sunat_responsecode":null}`))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tk")
	c.Ruta = "http://127.0.0.1" + srv.URL[len("http://127.0.0.1"):]
	ctx := context.Background()
	r, err := c.Generar(ctx, factura())
	if err != nil || !r.AceptadaPorSunat || r.EnlacePDF == "" || r.Hash != "abc=" || r.Rechazada() {
		t.Fatalf("generar: %+v %v", r, err)
	}
	if got["total"] != "118.00" {
		t.Errorf("Extra overwrote a computed field: total %v", got["total"])
	}
	_, err = c.Consultar(ctx, cpe.Factura, "FFF1", 9)
	var ne *Error
	if !errors.As(err, &ne) || ne.Codigo != 24 {
		t.Fatalf("consultar: %v", err)
	}
	r, err = c.Anular(ctx, cpe.Factura, "FFF1", 7, "ERROR DEL SISTEMA")
	if err != nil || r.TicketSunat != "1494358661332" || got["motivo"] != "ERROR DEL SISTEMA" {
		t.Fatalf("anular: %+v %v", r, err)
	}
	c.Token = "malo"
	if _, err := c.Generar(ctx, factura()); !errors.As(err, &ne) || ne.Codigo != 10 {
		t.Fatalf("bad token: %v", err)
	}
	if (Respuesta{SunatCodigo: "2017"}).Rechazada() != true || (Respuesta{SunatCodigo: "4252"}).Rechazada() {
		t.Error("Rechazada")
	}
}

func TestDocumentoGuia(t *testing.T) {
	g := &gre.Guia{Serie: "T001", Numero: 3, FechaEmision: "2026-11-03", FechaTraslado: "2026-11-04", DestinatarioTipoDoc: "6",
		DestinatarioDoc: "20101710913", DestinatarioNombre: "CLIENTE", Motivo: "01", Modalidad: gre.Publico, Peso: "5", UnidadPeso: "KGM",
		TransportistaRUC: "20100070970", TransportistaNombre: "TRANSPORTES S.A.", Placa: "ABC123",
		Partida: gre.Punto{Ubigeo: "150101", Direccion: "AV. 1"}, Llegada: gre.Punto{Ubigeo: "040101", Direccion: "CALLE 2", Establecimiento: "0001"},
		Documentos: []gre.Documento{{Tipo: "01", Numero: "F001-9"}}, Items: []gre.Item{{Codigo: "P1", Descripcion: "CAJAS", Unidad: "NIU", Cantidad: "2"}}}
	d := DocumentoGuia(g)
	checks := map[string]any{"operacion": "generar_guia", "tipo_de_comprobante": 7, "numero": 3, "fecha_de_inicio_de_traslado": "04-11-2026",
		"tipo_de_transporte": "01", "transportista_documento_numero": "20100070970", "punto_de_llegada_codigo_establecimiento_sunat": "0001",
		"cliente_direccion": "CALLE 2"}
	for k, want := range checks {
		if d[k] != want {
			t.Errorf("%s = %#v, want %#v", k, d[k], want)
		}
	}
	if _, ok := d["transportista_placa_numero"]; ok {
		t.Error("public transport sends no vehicle")
	}
	if r := d["documento_relacionado"].([]map[string]any)[0]; r["serie"] != "F001" || r["numero"] != "9" {
		t.Errorf("related %v", r)
	}
	if it := d["items"].([]map[string]any)[0]; it["cantidad"] != "2" || it["codigo"] != "P1" {
		t.Errorf("item %v", it)
	}
}
