package sunatapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// sunatFalsa answers like SUNAT's APIs; the SIRE ticket is ready on the
// second check.
func sunatFalsa(t *testing.T) (*Cliente, *[]string) {
	t.Helper()
	var vistos []string
	checks := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/clientesextranet/cid/oauth2/token/", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_secret") != "sec" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"invalid_client","error_description":"cliente no autorizado"}`))
			return
		}
		w.Write([]byte(`{"access_token":"tok-api","token_type":"JWT","expires_in":3600}`))
	})
	mux.HandleFunc("POST /v1/clientessol/cid/oauth2/token/", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		vistos = append(vistos, "usuario="+r.Form.Get("username"))
		if r.Form.Get("username") == "20100070970SINSIRE" {
			w.Write([]byte(`{"access_token":"tok-sin-sire"}`))
			return
		}
		w.Write([]byte(`{"access_token":"tok-sire"}`))
	})
	mux.HandleFunc("POST /v1/contribuyente/contribuyentes/20100070970/validarcomprobante", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-api" {
			w.WriteHeader(401)
			return
		}
		var q map[string]string
		json.NewDecoder(r.Body).Decode(&q)
		vistos = append(vistos, q["numRuc"]+" "+q["codComp"]+" "+q["numeroSerie"]+"-"+q["numero"]+" "+q["fechaEmision"]+" "+q["monto"])
		if q["numero"] == "999" {
			w.Write([]byte(`{"success":false,"message":"El comprobante no se encontró"}`))
			return
		}
		w.Write([]byte(`{"success":true,"message":"Operation Success! ","data":{"estadoCp":"1","estadoRuc":"00","condDomiRuc":"12","observaciones":[]}}`))
	})
	base := "/v1/contribuyente/migeigv/libros/"
	mux.HandleFunc("GET "+base+"rce/propuesta/web/propuesta/202610/exportacioncomprobantepropuesta", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-sire" {
			w.WriteHeader(401)
			w.Write([]byte(`<html><head><title>401 Authorization Required</title><script src="/x.js"></script></head></html>`))
			return
		}
		vistos = append(vistos, "pedido")
		w.Write([]byte(`{"numTicket":"20260300000042"}`))
	})
	mux.HandleFunc("GET "+base+"rvierce/gestionprocesosmasivos/web/masivo/consultaestadotickets", func(w http.ResponseWriter, r *http.Request) {
		checks++
		if r.URL.Query().Get("numTicket") == "20260300000099" {
			w.Write([]byte(`{"registros":[]}`))
			return
		}
		if checks == 1 {
			w.Write([]byte(`{"registros":[{"numTicket":"20260300000042","codEstadoProceso":"02","desEstadoProceso":"En proceso","archivoReporte":[]}]}`))
			return
		}
		w.Write([]byte(`{"registros":[{"numTicket":"20260300000042","codEstadoProceso":"06","desEstadoProceso":"Terminado",
			"archivoReporte":[{"codTipoAchivoReporte":"01","nomArchivoReporte":"LE2010007097020261000080400021112.zip"}]}]}`))
	})
	mux.HandleFunc("GET "+base+"rvierce/gestionprocesosmasivos/web/masivo/archivoreporte", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		vistos = append(vistos, q.Get("nomArchivoReporte")+" "+q.Get("codTipoArchivoReporte")+" "+q.Get("codLibro"))
		w.Write([]byte("PK-zip"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New()
	c.Seguridad, c.API, c.SIRE, c.Espera = srv.URL, srv.URL, srv.URL, time.Millisecond
	return c, &vistos
}

func TestValidar(t *testing.T) {
	c, vistos := sunatFalsa(t)
	ctx := context.Background()
	if _, err := c.Validador(ctx, Credenciales{ClientID: "cid", ClientSecret: "malo", RUC: "20100070970"}); err == nil ||
		!strings.Contains(err.Error(), "cliente no autorizado") {
		t.Fatalf("bad secret: %v", err)
	}
	v, err := c.Validador(ctx, Credenciales{ClientID: "cid", ClientSecret: "sec", RUC: "20100070970"})
	if err != nil {
		t.Fatal(err)
	}
	fecha := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	r, err := v.Validar(ctx, Consulta{RUCEmisor: "20601234567", Tipo: "01", Serie: "f001", Numero: "00000123", Fecha: fecha, Monto: "118.00"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valido() || r.Descripcion() != "ACEPTADO · RUC ACTIVO · NO HABIDO" {
		t.Errorf("answer %+v %q", r, r.Descripcion())
	}
	if (*vistos)[0] != "20601234567 01 F001-123 05/10/2026 118.00" {
		t.Errorf("query sent %q", (*vistos)[0])
	}
	if _, err := v.Validar(ctx, Consulta{RUCEmisor: "20601234567", Tipo: "01", Serie: "F001", Numero: "999", Fecha: fecha}); err == nil {
		t.Error("an unsuccessful answer must be an error, never a state")
	}
}

func TestPropuesta(t *testing.T) {
	c, vistos := sunatFalsa(t)
	cr := Credenciales{ClientID: "cid", ClientSecret: "sec", RUC: "20100070970", Usuario: "MODDATOS", Clave: "x"}
	data, err := c.Propuesta(context.Background(), cr, RCE, "202610", "")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "PK-zip" {
		t.Errorf("file %q", data)
	}
	want := []string{"usuario=20100070970MODDATOS", "pedido", "LE2010007097020261000080400021112.zip 01 080000"}
	if strings.Join(*vistos, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests %q", *vistos)
	}
	if _, err := c.Propuesta(context.Background(), Credenciales{ClientID: "cid", ClientSecret: "sec"}, RCE, "202610", ""); err == nil {
		t.Error("SIRE without SOL user accepted")
	}
	// a token for a user without the SIRE profile: SUNAT's HTML 401
	cr.Usuario = "SINSIRE"
	if _, err := c.Propuesta(context.Background(), cr, RCE, "202610", ""); err == nil || !strings.Contains(err.Error(), "perfil del SIRE") ||
		!strings.Contains(err.Error(), "usuario SOL SINSIRE") {
		t.Errorf("user without SIRE: %v", err)
	}
	if m := mensaje([]byte(`<html><head><title>429 Too Many Requests</title><script>x</script></head></html>`)); m != "429 Too Many Requests" {
		t.Errorf("HTML message %q", m)
	}
}

func TestPropuestaTicketPendiente(t *testing.T) {
	c, vistos := sunatFalsa(t)
	c.Intentos = 1
	ctx := context.Background()
	cr := Credenciales{ClientID: "cid", ClientSecret: "sec", RUC: "20100070970", Usuario: "MODDATOS", Clave: "x"}
	_, err := c.Propuesta(ctx, cr, RCE, "202610", "")
	pend, ok := err.(*TicketPendiente)
	if !ok || pend.Ticket != "20260300000042" || pend.Estado != "En proceso" {
		t.Fatalf("pending ticket: %v", err)
	}
	// checking the same ticket later asks for no new proposal
	data, err := c.Propuesta(ctx, cr, RCE, "202610", pend.Ticket)
	if err != nil || string(data) != "PK-zip" {
		t.Fatalf("reused ticket: %q %v", data, err)
	}
	if n := strings.Count(strings.Join(*vistos, " "), "pedido"); n != 1 {
		t.Errorf("%d proposals asked for, want 1", n)
	}
	if _, err := c.Propuesta(ctx, cr, RCE, "202610", "20260300000099"); err == nil || !strings.Contains(err.Error(), "ya no muestra") {
		t.Errorf("unknown ticket: %v", err)
	}
}
