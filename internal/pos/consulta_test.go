package pos

import (
	"context"
	"errors"
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// sinConexion signs like the direct channel but cannot reach SUNAT.
type sinConexion struct{ aceptaTodo }

func (sinConexion) Firmar(ctx context.Context, v *cpe.Comprobante) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Firmado, XMLFirmado: []byte("<Invoice/>"), Hash: "hash="}, nil
}
func (sinConexion) EnviarFirmado(ctx context.Context, v *cpe.Comprobante, firmado []byte, hash string) (facturacion.Resultado, error) {
	return facturacion.Resultado{}, errors.New("sin conexión con SUNAT")
}

// TestConsultaYFirmado fills a new customer from SUNAT or RENIEC and, with
// the direct channel down, leaves the sale's voucher signed and printable.
func TestConsultaYFirmado(t *testing.T) {
	s, _, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	consultas := 0
	s.UsarConsulta(func(ctx context.Context, doc string) (string, string, error) {
		consultas++
		if doc == "20100070970" {
			return "SUPERMERCADOS PERUANOS S.A.", "CAL. MORELLI 181", nil
		}
		return "", "", errors.New("no encontrado")
	})
	_, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, direccion, email) VALUES ($1, 'C', '12345678', 'ANA RUIZ', 'JR. A 1', 'ana@x.pe')`, emp)
	must(err)
	if nombre, _, email, origen, err := s.Cliente(ctx, emp, "12345678"); err != nil || nombre != "ANA RUIZ" || email != "ana@x.pe" || origen != "registrado" {
		t.Errorf("registered customer %q %q %q %v", nombre, email, origen, err)
	}
	if nombre, dir, _, origen, err := s.Cliente(ctx, emp, "20100070970"); err != nil || nombre != "SUPERMERCADOS PERUANOS S.A." || dir == "" || origen != "SUNAT" {
		t.Errorf("new customer %q %q %q %v", nombre, dir, origen, err)
	}
	if consultas != 1 {
		t.Errorf("lookups %d, want 1: a registered customer is not looked up", consultas)
	}

	// the direct channel cannot send: the voucher is signed, not a draft
	s.fac.UsarCanal(&sinConexion{})
	_, err = s.pool.Exec(ctx, `UPDATE facturacion_config SET canal = 'sunat' WHERE empresa_id=$1`, emp)
	must(err)
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101", Activo: true})
	must(err)
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	// a factura to a RUC not registered, typed with no name: SUNAT's
	r, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Factura, ClienteDoc: "20100070970", Items: []ItemVenta{{Producto: "CAFE"}}})
	must(err)
	if !r.Firmado || !strings.Contains(r.Aviso, "firmado") {
		t.Fatalf("sale %+v", r)
	}
	d, err := s.fac.Documento(ctx, emp, r.CpeID)
	must(err)
	if d.Estado != facturacion.Firmado || d.Datos.Numero == 0 || d.Hash == "" || d.Datos.ClienteNombre != "SUPERMERCADOS PERUANOS S.A." ||
		d.Datos.ClienteDireccion != "CAL. MORELLI 181" {
		t.Errorf("voucher %s %d %q %q", d.Estado, d.Datos.Numero, d.Hash, d.Datos.ClienteNombre)
	}
	pend, err := s.fac.PorEnviarLista(ctx, emp)
	must(err)
	if len(pend) != 1 || pend[0].ID != r.CpeID {
		t.Errorf("to send %+v", pend)
	}
}
