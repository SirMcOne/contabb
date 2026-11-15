package see

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/localization/pe/cpe"
)

// TestBetaDolares sends SUNAT's beta vouchers in dollars: an advance and a
// factura that deducts it, the credit note of an advance, an advance in
// dollars deducted in soles (to learn whether SUNAT takes it) and lodging
// exported in dollars.
func TestBetaDolares(t *testing.T) {
	if os.Getenv("CONTABB_SUNAT_BETA") != "1" {
		t.Skip("CONTABB_SUNAT_BETA no está activado")
	}
	cert := certificado(t)
	cli := NuevoCliente(URLBeta, rucPrueba+"MODDATOS", "moddatos")
	n := int(time.Now().Unix()%90000000) + 900
	ctx := context.Background()
	enviar := func(nombre string, v *cpe.Comprobante) bool {
		t.Helper()
		doc, err := XML(emisor(), v)
		if err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		signed, _, _ := Firmar(doc, cert)
		var cdr CDR
		for intento := 0; intento < 5; intento++ {
			time.Sleep(3 * time.Second)
			if cdr, err = cli.EnviarComprobante(ctx, Nombre(rucPrueba, v), signed); err == nil || !strings.Contains(err.Error(), "401") {
				break
			}
		}
		if err != nil {
			t.Logf("%s: %v", nombre, err)
			return false
		}
		t.Logf("%s: %s %s %v", nombre, cdr.Codigo, cdr.Descripcion, cdr.Notas)
		return cdr.Aceptado()
	}
	usd := func(v *cpe.Comprobante) *cpe.Comprobante {
		v.Moneda = "USD"
		if err := cpe.Calcular(v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	deduce := func(serie string, numero int, valor string) cpe.Item {
		return cpe.Item{Unidad: "ZZ", Descripcion: "ANTICIPO", Cantidad: "1", ValorUnitario: valor, TipoIGV: 1, AnticipoRegularizacion: true,
			AnticipoSerie: serie, AnticipoNumero: numero}
	}
	if !enviar("anticipo en dólares", usd(base(cpe.Factura, "F001", n, gravado("ANTICIPO DE HOSPEDAJE", "1", "100")))) {
		t.Error("an advance in dollars rejected")
	}
	if !enviar("factura en dólares que lo deduce", usd(base(cpe.Factura, "F001", n+1, gravado("ALOJAMIENTO", "2", "150"), deduce("F001", n, "100")))) {
		t.Error("a factura in dollars deducting an advance in dollars rejected")
	}
	nc := usd(base(cpe.NotaCredito, "FC01", n, gravado("ANTICIPO DE HOSPEDAJE", "1", "100")))
	nc.RefTipo, nc.RefSerie, nc.RefNumero, nc.TipoNotaCredito, nc.Observaciones = cpe.Factura, "F001", n, 6, "DEVOLUCION DEL ANTICIPO"
	if !enviar("nota de crédito en dólares del anticipo", nc) {
		t.Error("a credit note in dollars rejected")
	}
	// informative: an advance in dollars deducted in a factura in soles
	enviar("anticipo en dólares", usd(base(cpe.Factura, "F001", n+2, gravado("ANTICIPO DE HOSPEDAJE", "1", "100"))))
	cruzado := base(cpe.Factura, "F001", n+3, gravado("ALOJAMIENTO", "2", "500"), deduce("F001", n+2, "100"))
	if enviar("factura en soles que deduce un anticipo en dólares", cruzado) {
		t.Log("SUNAT took an advance in dollars deducted in soles")
	} else {
		t.Log("SUNAT refused an advance in dollars deducted in soles")
	}
	h := &cpe.Hospedaje{DocTipo: "7", DocNumero: "X1234567", Nombre: "SMITH, JOHN", PaisResidencia: "US", PaisPasaporte: "US",
		IngresoPais: time.Now().AddDate(0, 0, -4).Format("2006-01-02"), Ingreso: time.Now().AddDate(0, 0, -3).Format("2006-01-02"),
		Salida: time.Now().Format("2006-01-02"), Dias: 3}
	exp := &cpe.Comprobante{Tipo: cpe.Boleta, Serie: "B001", Numero: n, FechaEmision: time.Now().Format("2006-01-02"), Moneda: "USD",
		Operacion: cpe.OperacionHospedaje, ClienteTipoDoc: "7", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Hospedaje: h,
		Items: []cpe.Item{{Unidad: "ZZ", Descripcion: "ALOJAMIENTO", Cantidad: "3", ValorUnitario: "100", TipoIGV: cpe.IGVExportacion}}}
	if err := cpe.Calcular(exp); err != nil {
		t.Fatal(err)
	}
	if enviar("hospedaje exportado en boleta", exp) {
		t.Log("SUNAT took lodging exported in a boleta")
	}
	for _, moneda := range []string{"USD", "PEN"} {
		f := *exp
		f.Tipo, f.Serie, f.Moneda = cpe.Factura, "F001", moneda
		if moneda == "PEN" {
			f.Numero = n + 4
		}
		if err := cpe.Calcular(&f); err != nil {
			t.Fatal(err)
		}
		if !enviar("hospedaje exportado en factura "+moneda, &f) {
			t.Errorf("lodging exported in a factura in %s rejected", moneda)
		}
	}
}
