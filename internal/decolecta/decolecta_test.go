package decolecta

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fake(t *testing.T) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tk" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/tipo-cambio/sunat" && q.Get("date") != "":
			w.Write([]byte(`{"buy_price":"3.446","sell_price":"3.452","base_currency":"USD","quote_currency":"PEN","date":"2026-10-28"}`))
		case r.URL.Path == "/tipo-cambio/sunat":
			w.Write([]byte(`[{"buy_price":"3.357","sell_price":"3.367","date":"2026-09-01"},{"buy_price":"3.360","sell_price":"3.368","date":"2026-09-02"}]`))
		case r.URL.Path == "/sunat/ruc" && q.Get("numero") == "20101710913":
			w.Write([]byte(`{"razon_social":"INMUEBLES SAN DIEGO S A","numero_documento":"20101710913","estado":"ACTIVO","condicion":"HABIDO",
				"direccion":"AV. 28 DE JULIO NRO 2560 ","distrito":"LA VICTORIA","provincia":"LIMA","departamento":"LIMA"}`))
		case r.URL.Path == "/reniec/dni" && q.Get("numero") == "46027897":
			w.Write([]byte(`{"first_name":"ROXANA KARINA","first_last_name":"DELGADO","second_last_name":"HUAMAN","document_number":"46027897"}`))
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"message":"ruc no valido"}`))
		}
	}))
	t.Cleanup(srv.Close)
	c := New("tk")
	c.BaseURL = srv.URL
	return c
}

func TestTipoCambio(t *testing.T) {
	c := fake(t)
	ctx := context.Background()
	f, compra, venta, err := c.TipoCambioDia(ctx, time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC))
	if err != nil || f.Format("2006-01-02") != "2026-10-28" || compra.String() != "3.446000" || venta.String() != "3.452000" {
		t.Fatalf("%v %v %v %v", f, compra, venta, err)
	}
	mes, err := c.TipoCambioMes(ctx, 2026, 9)
	if err != nil || len(mes) != 2 || mes[1].Venta.String() != "3.368000" {
		t.Fatalf("%+v %v", mes, err)
	}
}

func TestDocumentos(t *testing.T) {
	c := fake(t)
	ctx := context.Background()
	p, err := c.RUC(ctx, "20101710913")
	if err != nil || p.Nombre != "INMUEBLES SAN DIEGO S A" || p.Direccion != "AV. 28 DE JULIO NRO 2560 - LA VICTORIA - LIMA - LIMA" || p.Condicion != "HABIDO" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = c.DNI(ctx, "46027897")
	if err != nil || p.Nombre != "DELGADO HUAMAN ROXANA KARINA" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := c.RUC(ctx, "20101710914"); !errors.Is(err, ErrNoEncontrado) {
		t.Fatalf("invalid RUC: %v", err)
	}
	c.Token = "otro"
	if _, err := c.RUC(ctx, "20101710913"); err == nil || errors.Is(err, ErrNoEncontrado) {
		t.Fatalf("bad token: %v", err)
	}
}
