package facturacion

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"contabb/internal/localization/pe/cpe"
)

// firmadorFalso signs and sends like the direct channel: F001-3 is
// rejected and a network failure can be forced.
type firmadorFalso struct {
	canalFalso
	firmados, enviados []string
	caido              bool
}

func (f *firmadorFalso) Firmar(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	f.firmados = append(f.firmados, v.Serie)
	return Resultado{Estado: Firmado, XMLFirmado: []byte("<xml " + v.Serie + ">"), Hash: "hash-" + v.Serie}, nil
}

func (f *firmadorFalso) EnviarFirmado(ctx context.Context, v *cpe.Comprobante, firmado []byte, hash string) (Resultado, error) {
	if f.caido {
		return Resultado{}, errors.New("sin conexión")
	}
	f.enviados = append(f.enviados, string(firmado)+" "+hash)
	if v.Numero == 3 {
		return Resultado{Estado: Rechazado, Codigo: "2017", Descripcion: "rechazado", XMLFirmado: firmado, Hash: hash}, nil
	}
	return Resultado{Estado: Aceptado, Codigo: "0", Descripcion: "aceptada", XMLFirmado: firmado, Hash: hash, CDRZip: []byte("cdr")}, nil
}

func TestFirmarYEnviarPorLotes(t *testing.T) {
	s, _, ctx, emp := setup(t)
	f := &firmadorFalso{}
	s.canal = func(c Config) (Canal, error) { return f, nil }
	cfg := Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x", Subdiario: "02",
		CtaCobrarMN: "1212", CtaIGV: "4011", CtaVentas: "7032"}
	if err := s.GuardarConfig(ctx, cfg, Credenciales{NubefactToken: "tk"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, fecha := range []string{"2026-11-02", "2026-11-03", "2026-11-03"} {
		v := factura()
		v.FechaEmision = fecha
		id, err := s.Guardar(ctx, emp, 0, 0, v)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := s.Firmar(ctx, emp, ids[0]); err == nil || !strings.Contains(err.Error(), "envío directo") {
		t.Fatalf("signing through an OSE: %v", err)
	}
	s.pool.Exec(ctx, `UPDATE facturacion_config SET canal='sunat' WHERE empresa_id=$1`, emp)
	for _, id := range ids {
		if err := s.Firmar(ctx, emp, id); err != nil {
			t.Fatal(err)
		}
	}
	d, _ := s.Documento(ctx, emp, ids[0])
	if d.Estado != Firmado || d.Datos.Numero != 1 || d.Hash != "hash-F001" || !d.TieneXML || d.ComprobanteID != 0 || d.Editable() {
		t.Fatalf("signed voucher %+v", d)
	}
	if err := s.Firmar(ctx, emp, ids[0]); err == nil {
		t.Error("signed twice")
	}
	if _, err := s.Anular(ctx, emp, ids[0], "ERROR"); err == nil {
		t.Error("an unsent voucher was voided")
	}

	lista, err := s.PorEnviarLista(ctx, emp)
	if err != nil || len(lista) != 3 || lista[0].Numero != 1 || lista[2].Numero != 3 {
		t.Fatalf("to send %+v %v", lista, err)
	}
	if l := lista[0].Limite(); !l.Equal(time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("deadline %v", l)
	}
	if n := lista[0].DiasRestantes(time.Date(2026, 11, 5, 15, 0, 0, 0, time.UTC)); n != 0 {
		t.Errorf("days left on the last day: %d", n)
	}
	if n := lista[0].DiasRestantes(time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)); n != -1 {
		t.Errorf("days left after the term: %d", n)
	}

	// a failed sending leaves it signed, with the reason
	f.caido = true
	if _, err := s.Enviar(ctx, emp, 0, ids[0]); err == nil {
		t.Fatal("sent with the network down")
	}
	if d, _ := s.Documento(ctx, emp, ids[0]); d.Estado != Firmado || !strings.Contains(d.Descripcion, "sin conexión") {
		t.Fatalf("after a failed sending %+v", d)
	}
	f.caido = false

	res, err := s.EnviarLote(ctx, emp, 0, ids)
	if err != nil {
		t.Fatal(err)
	}
	if res.Enviados != 3 || res.Aceptados != 2 || res.Rechazados != 1 {
		t.Fatalf("batch %+v", res)
	}
	// sent exactly as signed, in order of issue
	if strings.Join(f.enviados, "|") != "<xml F001> hash-F001|<xml F001> hash-F001|<xml F001> hash-F001" || len(f.firmados) != 3 {
		t.Errorf("sent %q", f.enviados)
	}
	d, _ = s.Documento(ctx, emp, ids[0])
	if d.Estado != Aceptado || d.ComprobanteID == 0 || !d.TieneCDR {
		t.Errorf("accepted voucher %+v", d)
	}
	if d, _ := s.Documento(ctx, emp, ids[2]); d.Estado != Rechazado || d.ComprobanteID != 0 {
		t.Errorf("rejected voucher %+v", d)
	}
	if l, _ := s.PorEnviarLista(ctx, emp); len(l) != 0 {
		t.Errorf("still to send: %+v", l)
	}
	if _, err := s.Enviar(ctx, emp, 0, ids[0]); err == nil {
		t.Error("sent twice")
	}
}
