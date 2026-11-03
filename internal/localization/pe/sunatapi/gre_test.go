package sunatapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGRE(t *testing.T) {
	var vistos []string
	consultas := 0
	mux := http.NewServeMux()
	token := func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		vistos = append(vistos, r.URL.Path+" "+r.Form.Get("scope")+" "+r.Form.Get("username"))
		w.Write([]byte(`{"access_token":"tok-gre"}`))
	}
	mux.HandleFunc("POST /v1/clientessol/cid/oauth2/token/", token) // SUNAT
	mux.HandleFunc("POST /v1/clientessol/cid/oauth2/token", token)  // test server
	mux.HandleFunc("POST /v1/contribuyente/gem/comprobantes/20101710913-09-T001-1", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Archivo struct{ NomArchivo, ArcGreZip, HashZip string } `json:"archivo"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		zip, _ := base64.StdEncoding.DecodeString(b.Archivo.ArcGreZip)
		suma := sha256.Sum256(zip)
		if r.Header.Get("Authorization") != "Bearer tok-gre" || b.Archivo.NomArchivo != "20101710913-09-T001-1.zip" ||
			b.Archivo.HashZip != hex.EncodeToString(suma[:]) || string(zip) != "PKzip" {
			w.WriteHeader(422)
			w.Write([]byte(`{"cod":"422","msg":"Unprocessable Entity","errors":[{"cod":"1033","msg":"archivo inválido"}]}`))
			return
		}
		w.Write([]byte(`{"numTicket":"6ad0c4cf-3d6a","fecRecepcion":"2026-11-03T10:15:00"}`))
	})
	mux.HandleFunc("GET /v1/contribuyente/gem/comprobantes/envios/6ad0c4cf-3d6a", func(w http.ResponseWriter, r *http.Request) {
		consultas++
		switch consultas {
		case 1:
			w.Write([]byte(`{"codRespuesta":"98"}`))
		case 2:
			w.Write([]byte(`{"codRespuesta":"0","indCdrGenerado":"1","arcCdr":"` + base64.StdEncoding.EncodeToString([]byte("PKcdr")) + `"}`))
		default:
			w.Write([]byte(`{"codRespuesta":"99","indCdrGenerado":"0","error":{"numError":"2775","desError":"El ubigeo no existe"}}`))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New()
	c.Seguridad, c.CPE, c.GREBeta = srv.URL, srv.URL, srv.URL
	cr := Credenciales{ClientID: "cid", ClientSecret: "sec", RUC: "20101710913", Usuario: "GUIAS", Clave: "x"}
	ctx := context.Background()

	if _, err := c.GRE(ctx, Credenciales{ClientID: "cid", ClientSecret: "sec"}, false); err == nil || !strings.Contains(err.Error(), "usuario secundario") {
		t.Fatalf("missing SOL user: %v", err)
	}
	for _, beta := range []bool{false, true} {
		api, err := c.GRE(ctx, cr, beta)
		if err != nil {
			t.Fatal(err)
		}
		ticket, err := api.Enviar(ctx, "20101710913-09-T001-1", []byte("PKzip"))
		if err != nil || ticket != "6ad0c4cf-3d6a" {
			t.Fatalf("%q %v", ticket, err)
		}
		if _, err := api.Enviar(ctx, "20101710913-09-T001-1", []byte("otro")); err == nil || !strings.Contains(err.Error(), "archivo inválido") {
			t.Errorf("rejected sending: %v", err)
		}
	}
	want := "/v1/clientessol/cid/oauth2/token/ https://api-cpe.sunat.gob.pe 20101710913GUIAS|/v1/clientessol/cid/oauth2/token https://api-cpe.sunat.gob.pe 20101710913GUIAS"
	if strings.Join(vistos, "|") != want {
		t.Errorf("tokens %q", vistos)
	}

	api, _ := c.GRE(ctx, cr, true)
	for i, want := range []EstadoGRE{{Codigo: "98"}, {Codigo: "0", CDR: []byte("PKcdr")}, {Codigo: "99", Error: "2775", Motivo: "El ubigeo no existe"}} {
		e, err := api.Consultar(ctx, "6ad0c4cf-3d6a")
		if err != nil || e.Codigo != want.Codigo || string(e.CDR) != string(want.CDR) || e.Error != want.Error || e.Motivo != want.Motivo {
			t.Errorf("check %d: %+v %v", i+1, e, err)
		}
	}
}
