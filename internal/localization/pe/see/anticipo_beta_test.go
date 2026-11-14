package see

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/localization/pe/cpe"
)

// TestBetaAnticipo sends SUNAT's beta an advance at the special IGV rate,
// a voucher that deducts part of it and one paid in full by it (a hotel's
// penalty, total zero).
func TestBetaAnticipo(t *testing.T) {
	if os.Getenv("CONTABB_SUNAT_BETA") != "1" {
		t.Skip("CONTABB_SUNAT_BETA no está activado")
	}
	cert := certificado(t)
	cli := NuevoCliente(URLBeta, rucPrueba+"MODDATOS", "moddatos")
	n := int(time.Now().Unix()%90000000) + 900
	ctx := context.Background()
	enviar := func(nombre string, v *cpe.Comprobante) {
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
			t.Errorf("%s: %v", nombre, err)
			return
		}
		t.Logf("%s: %s %s %v", nombre, cdr.Codigo, cdr.Descripcion, cdr.Notas)
		if !cdr.Aceptado() {
			t.Errorf("%s rejected", nombre)
		}
	}
	tasa := func(v *cpe.Comprobante) *cpe.Comprobante {
		v.PorcentajeIGV = "10.50"
		if err := cpe.Calcular(v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	deduce := func(valor string) cpe.Item {
		return cpe.Item{Unidad: "ZZ", Descripcion: "ANTICIPO", Cantidad: "1", ValorUnitario: valor, TipoIGV: 1, AnticipoRegularizacion: true,
			AnticipoSerie: "B001", AnticipoNumero: n}
	}
	enviar("anticipo", tasa(base(cpe.Boleta, "B001", n, gravado("ANTICIPO DE HOSPEDAJE", "1", "100"))))
	enviar("deduce parte", tasa(base(cpe.Boleta, "B001", n+1, gravado("ALOJAMIENTO", "2", "150"), deduce("100"))))
	cero := tasa(base(cpe.Boleta, "B001", n+2, gravado("PENALIDAD POR CANCELACION", "1", "100"), deduce("100")))
	if cero.Totales.Total != "0.00" {
		t.Fatalf("penalty total %s", cero.Totales.Total)
	}
	enviar("pagado con el anticipo", cero)
}
