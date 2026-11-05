package facturacion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// canalDirecto answers like SUNAT's billService: it returns the signed
// XML and the CDR, which contabb keeps.
type canalDirecto struct{ canalFalso }

func (c *canalDirecto) Emitir(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	return Resultado{Estado: Aceptado, Codigo: "0", Descripcion: "aceptada", XMLFirmado: []byte("<Invoice/>"), CDRZip: []byte("PKcdr"),
		Hash: "abc="}, nil
}

func TestEnviarCorreo(t *testing.T) {
	s, _, ctx, emp := setup(t)
	s.canal = func(c Config) (Canal, error) { return &canalDirecto{}, nil }
	var enviados []correo.Mensaje
	var cuentas []correo.Config
	s.enviar = func(ctx context.Context, c correo.Config, m correo.Mensaje) error {
		cuentas, enviados = append(cuentas, c), append(enviados, m)
		return nil
	}
	s.Representar = func(ctx context.Context, empresa int, id int64) ([]byte, error) {
		return []byte("<html>impresa</html>"), nil
	}
	cfg := Config{EmpresaID: emp, Canal: "sunat", NombreComercial: "MI TIENDA", SMTPServidor: "smtp.empresa.pe", SMTPPuerto: 465,
		SMTPUsuario: "facturas@empresa.pe", SMTPRemitente: "facturas@empresa.pe"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{SMTPClave: "clave-smtp"}); err != nil {
		t.Fatal(err)
	}
	s.pool.Exec(ctx, `INSERT INTO series (empresa_id, serie, tipo) VALUES ($1,'F001','01')`, emp)
	v := factura()
	v.ClienteEmail, v.EnviarCliente = "pagos@cliente.pe", true
	id, err := s.Guardar(ctx, emp, 0, 0, v)
	if err != nil {
		t.Fatal(err)
	}
	// a draft is not mailed
	if err := s.EnviarCorreo(ctx, emp, id, "a@b.pe"); err == nil {
		t.Error("draft mailed")
	}
	aviso, err := s.Emitir(ctx, emp, 0, id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(aviso, "Se envió al correo pagos@cliente.pe") || len(enviados) != 1 {
		t.Fatalf("not mailed on acceptance: %q %d", aviso, len(enviados))
	}
	m, c := enviados[0], cuentas[0]
	if c.Clave != "clave-smtp" || c.Puerto != 465 || c.Nombre != "MI TIENDA" || m.ResponderA != "facturas@empresa.pe" {
		t.Errorf("account %+v reply %q", c, m.ResponderA)
	}
	var nombres []string
	for _, a := range m.Adjuntos {
		nombres = append(nombres, a.Nombre)
	}
	want := "20101710913-01-F001-1.html 20101710913-01-F001-1.xml R-20101710913-01-F001-1.zip"
	if strings.Join(nombres, " ") != want || !strings.Contains(m.Asunto, "Factura electrónica F001-1") {
		t.Errorf("attachments %v subject %q", nombres, m.Asunto)
	}
	d, _ := s.Documento(ctx, emp, id)
	if d.CorreoDestino != "pagos@cliente.pe" || d.CorreoEnviado.IsZero() {
		t.Errorf("mail not recorded: %+v", d)
	}
	// sent again by hand to two addresses, through the server's account
	s.GuardarConfig(ctx, Config{EmpresaID: emp, Canal: "sunat"}, Credenciales{})
	if err := s.EnviarCorreo(ctx, emp, id, "x@y.pe"); err == nil {
		t.Error("mailed without any account")
	}
	s.CorreoGlobal = correo.Config{Servidor: "smtp.servidor.pe", Remitente: "no-responder@servidor.pe"}
	if err := s.EnviarCorreo(ctx, emp, id, "x@y.pe; z@y.pe"); err != nil {
		t.Fatal(err)
	}
	if last := enviados[len(enviados)-1]; len(last.Para) != 2 || last.ResponderA != "" || cuentas[len(cuentas)-1].Nombre != "EMPRESA" {
		t.Errorf("manual mail %+v", last)
	}
}

// sunatAPI answers the validity query: F001-2 was voided.
func sunatAPI(t *testing.T, s *Service) *[]string {
	var vistos []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/clientesextranet/cid/oauth2/token/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"tok"}`))
	})
	mux.HandleFunc("POST /v1/contribuyente/contribuyentes/20101710913/validarcomprobante", func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		json.NewDecoder(r.Body).Decode(&q)
		vistos = append(vistos, q["numRuc"]+" "+q["codComp"]+" "+q["numeroSerie"]+"-"+q["numero"]+" "+q["monto"])
		estado := "1"
		if q["numero"] == "2" {
			estado = "2"
		}
		w.Write([]byte(`{"success":true,"data":{"estadoCp":"` + estado + `","estadoRuc":"00","condDomiRuc":"00"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.api.Seguridad, s.api.API, s.api.SIRE, s.api.Espera = srv.URL, srv.URL, srv.URL, time.Millisecond
	return &vistos
}

func TestValidarRegistros(t *testing.T) {
	s, _, ctx, emp := setup(t)
	vistos := sunatAPI(t, s)
	if _, err := s.ValidarRegistros(ctx, emp, "C", 2026, 10); err != nil {
		t.Fatalf("an empty month needs no credentials: %v", err)
	}
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','PROVEEDOR')`, emp)
	a := func(s string) money.Amount { v, _ := money.ParseAmount(s); return v }
	for _, n := range []string{"F001-1", "F001-2"} {
		if _, err := s.contab.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "01", Fecha: time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC),
			Moneda: "MN", Glosa: "COMPRA", Lines: []contab.LineInput{
				{Cuenta: "6361", DH: "D", Importe: a("100.00")}, {Cuenta: "4011", DH: "D", Importe: a("18.00")},
				{Cuenta: "4212", DH: "H", Importe: a("118.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: n}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ValidarRegistros(ctx, emp, "C", 2026, 10); err == nil || !strings.Contains(err.Error(), "client ID") {
		t.Fatalf("missing credentials: %v", err)
	}
	if err := s.GuardarConfig(ctx, Config{EmpresaID: emp, APIClientID: "cid"}, Credenciales{APISecreto: "sec"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ValidarRegistros(ctx, emp, "C", 2026, 10)
	if err != nil {
		t.Fatal(err)
	}
	if res.Consultados != 2 || res.Validos != 1 || len(res.Observados) != 1 || !strings.Contains(res.Observados[0], "ANULADO") {
		t.Fatalf("result %+v", res)
	}
	if strings.Join(*vistos, "|") != "20100070970 01 F001-1 118.00|20100070970 01 F001-2 118.00" {
		t.Errorf("queries %q", *vistos)
	}
	regs, _, _ := s.contab.Registros(ctx, emp, "C", 2026, 10)
	if regs[0].Validez != "1" || regs[1].Validez != "2" || !strings.HasPrefix(regs[1].ValidezDetalle, "ANULADO") {
		t.Errorf("stored %q %q %q", regs[0].Validez, regs[1].Validez, regs[1].ValidezDetalle)
	}
	// valid documents are not asked again
	*vistos = nil
	if res, _ := s.ValidarRegistros(ctx, emp, "C", 2026, 10); res.Consultados != 1 || len(*vistos) != 1 {
		t.Errorf("second run %+v %q", res, *vistos)
	}
}

func TestPropuestaSIRETicket(t *testing.T) {
	s, _, ctx, emp := setup(t)
	pedidos, listo := 0, false
	base := "/v1/contribuyente/migeigv/libros/"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/clientessol/cid/oauth2/token/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"tok"}`))
	})
	mux.HandleFunc("GET "+base+"rce/propuesta/web/propuesta/202610/exportacioncomprobantepropuesta", func(w http.ResponseWriter, r *http.Request) {
		pedidos++
		w.Write([]byte(fmt.Sprintf(`{"numTicket":"2026030000000%d"}`, pedidos)))
	})
	mux.HandleFunc("GET "+base+"rvierce/gestionprocesosmasivos/web/masivo/consultaestadotickets", func(w http.ResponseWriter, r *http.Request) {
		tk := r.URL.Query().Get("numTicket")
		if !listo {
			w.Write([]byte(`{"registros":[{"numTicket":"` + tk + `","desEstadoProceso":"En proceso","archivoReporte":[]}]}`))
			return
		}
		w.Write([]byte(`{"registros":[{"numTicket":"` + tk + `","desEstadoProceso":"Terminado",
			"archivoReporte":[{"codTipoAchivoReporte":"01","nomArchivoReporte":"` + tk + `.zip"}]}]}`))
	})
	mux.HandleFunc("GET "+base+"rvierce/gestionprocesosmasivos/web/masivo/archivoreporte", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.URL.Query().Get("nomArchivoReporte")))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.api.Seguridad, s.api.SIRE, s.api.Espera, s.api.Intentos = srv.URL, srv.URL, time.Millisecond, 2
	if err := s.GuardarConfig(ctx, Config{EmpresaID: emp, APIClientID: "cid", SolUsuario: "MODDATOS"},
		Credenciales{APISecreto: "sec", ClaveSOL: "x"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.PropuestaSIRE(ctx, emp, "C", 2026, 10, false); err == nil || !strings.Contains(err.Error(), "20260300000001") {
			t.Fatalf("check %d: %v", i, err)
		}
	}
	tk, err := s.TicketPendienteSIRE(ctx, emp, "C", 2026, 10)
	if err != nil || tk == nil || tk.Ticket != "20260300000001" || tk.Estado != "En proceso" || pedidos != 1 {
		t.Fatalf("stored ticket %+v %v, %d proposals asked for", tk, err, pedidos)
	}
	listo = true
	data, err := s.PropuestaSIRE(ctx, emp, "C", 2026, 10, false)
	if err != nil || string(data) != "20260300000001.zip" {
		t.Fatalf("download: %q %v", data, err)
	}
	if tk, _ := s.TicketPendienteSIRE(ctx, emp, "C", 2026, 10); tk != nil {
		t.Errorf("ticket kept after the download: %+v", tk)
	}
	if data, err := s.PropuestaSIRE(ctx, emp, "C", 2026, 10, true); err != nil || string(data) != "20260300000002.zip" {
		t.Errorf("new proposal: %q %v", data, err)
	}
}
