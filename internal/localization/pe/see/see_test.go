package see

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"

	"contabb/internal/localization/pe/cpe"
)

// rucPrueba is a fictitious RUC with a valid check digit; SUNAT's beta
// accepts it with the generic MODDATOS user.
const rucPrueba = "20000000001"

func emisor() Emisor {
	return Emisor{RUC: rucPrueba, RazonSocial: "EMPRESA DE PRUEBA S.A.C.", Ubigeo: "150101", Direccion: "AV. PRUEBA 123",
		Distrito: "LIMA", Provincia: "LIMA", Departamento: "LIMA"}
}

func certificado(t *testing.T) *Certificado {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PRUEBA CONTABB"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return NuevoCertificado(key, c)
}

func base(tipo, serie string, numero int, items ...cpe.Item) *cpe.Comprobante {
	v := &cpe.Comprobante{Tipo: tipo, Serie: serie, Numero: numero, FechaEmision: time.Now().Format("2006-01-02"), Moneda: "PEN",
		Operacion: 1, ClienteTipoDoc: "6", ClienteDoc: "20123456786", ClienteNombre: "CLIENTE DE PRUEBA S.A.", ClienteDireccion: "LIMA",
		Items: items}
	if err := cpe.Calcular(v); err != nil {
		panic(err)
	}
	return v
}

func gravado(desc, cant, vu string) cpe.Item {
	return cpe.Item{Unidad: "NIU", Descripcion: desc, Cantidad: cant, ValorUnitario: vu, TipoIGV: 1, Producto: "P1"}
}

func TestFirmaVerificable(t *testing.T) {
	cert := certificado(t)
	doc, err := XML(emisor(), base(cpe.Factura, "F001", 1, gravado("SERVICIO", "2", "100")))
	if err != nil {
		t.Fatal(err)
	}
	signed, digest, err := Firmar(doc, cert)
	if err != nil || digest == "" {
		t.Fatalf("%v %q", err, digest)
	}
	// verify as a third party would: parse, validate against the certificate
	d := etree.NewDocument()
	if err := d.ReadFromBytes(signed); err != nil {
		t.Fatal(err)
	}
	store := dsig.MemoryX509CertificateStore{Roots: []*x509.Certificate{cert.cert}}
	vctx := dsig.NewDefaultValidationContext(&store)
	if _, err := vctx.Validate(d.Root()); err != nil {
		t.Fatalf("signature does not validate: %v", err)
	}
	s := string(signed)
	for _, want := range []string{`<ext:ExtensionContent><ds:Signature`, `Id="SignatureSP"`, `<cbc:ID>F001-1</cbc:ID>`,
		`<cbc:PayableAmount currencyID="PEN">236.00</cbc:PayableAmount>`, `languageLocaleID="1000">DOSCIENTOS TREINTA Y SEIS CON 00/100 SOLES`,
		`<cbc:PaymentMeansID>Contado</cbc:PaymentMeansID>`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	// tampering breaks it
	d2 := etree.NewDocument()
	d2.ReadFromBytes([]byte(strings.Replace(s, ">236.00<", ">999.00<", 1)))
	if _, err := vctx.Validate(d2.Root()); err == nil {
		t.Error("altered document validates")
	}
}

func TestLetras(t *testing.T) {
	for monto, want := range map[string]string{
		"1260.00":    "MIL DOSCIENTOS SESENTA CON 00/100 SOLES",
		"21000.50":   "VEINTIUN MIL CON 50/100 SOLES",
		"100.00":     "CIEN CON 00/100 SOLES",
		"1000001.1":  "UN MILLON UNO CON 10/100 SOLES",
		"0.99":       "CERO CON 99/100 SOLES",
		"2531231.00": "DOS MILLONES QUINIENTOS TREINTA Y UN MIL DOSCIENTOS TREINTA Y UNO CON 00/100 SOLES",
	} {
		if monto == "1000001.1" {
			monto = "1000001.10"
		}
		if got := Letras(monto, "PEN"); got != want {
			t.Errorf("%s: %q, want %q", monto, got, want)
		}
	}
}

// TestBeta sends real (fictitious) vouchers to SUNAT's public beta. It
// runs only with CONTABB_SUNAT_BETA=1.
func TestBeta(t *testing.T) {
	if os.Getenv("CONTABB_SUNAT_BETA") != "1" {
		t.Skip("CONTABB_SUNAT_BETA no está activado")
	}
	cert := certificado(t)
	cli := NuevoCliente(URLBeta, rucPrueba+"MODDATOS", "moddatos")
	n := int(time.Now().Unix() % 90000000)
	exo := cpe.Item{Unidad: "NIU", Descripcion: "LIBRO", Cantidad: "1", ValorUnitario: "50", TipoIGV: 8}
	ina := cpe.Item{Unidad: "ZZ", Descripcion: "SERVICIO INAFECTO", Cantidad: "1", ValorUnitario: "30", TipoIGV: 9}
	gratis := cpe.Item{Unidad: "NIU", Descripcion: "MUESTRA GRATIS", Cantidad: "1", ValorUnitario: "10", TipoIGV: 6}
	bolsa := cpe.Item{Unidad: "NIU", Descripcion: "BOLSA", Cantidad: "2", ValorUnitario: "0.10", TipoIGV: 1, ImpuestoBolsas: "1.00"}
	conISC := cpe.Item{Unidad: "NIU", Descripcion: "LICOR", Cantidad: "1", ValorUnitario: "100", TipoIGV: 1, TipoISC: 1, ISC: "20"}
	exp := cpe.Item{Unidad: "ZZ", Descripcion: "SERVICIO EXPORTADO", Cantidad: "1", ValorUnitario: "500", TipoIGV: 16}

	casos := map[string]*cpe.Comprobante{
		"factura gravada":      base(cpe.Factura, "F001", n, gravado("SERVICIO", "2", "100")),
		"factura combinada":    base(cpe.Factura, "F001", n+1, gravado("SERVICIO", "1", "100"), exo, ina, gratis),
		"factura bolsas e ISC": base(cpe.Factura, "F001", n+2, gravado("PRODUCTO", "1", "100"), bolsa, conISC),
		"boleta":               base(cpe.Boleta, "B001", n+3, gravado("PRODUCTO", "1", "50")),
	}
	desc := base(cpe.Factura, "F001", n+4, gravado("A", "1", "500"), gravado("B", "5", "20"))
	desc.DescuentoGlobal = "100"
	desc.Items[0].Descuento = "50"
	cpe.Calcular(desc)
	casos["factura descuentos"] = desc
	cred := base(cpe.Factura, "F001", n+5, gravado("SERVICIO", "1", "1000"))
	cred.Cuotas = []cpe.Cuota{{Fecha: time.Now().AddDate(0, 1, 0).Format("2006-01-02"), Importe: "590"},
		{Fecha: time.Now().AddDate(0, 2, 0).Format("2006-01-02"), Importe: "590"}}
	casos["factura al crédito"] = cred
	det := base(cpe.Factura, "F001", n+6, gravado("SERVICIO", "1", "1000"))
	det.Operacion, det.Detraccion, det.DetraccionTipo, det.DetraccionPorcentaje, det.DetraccionMedioPago = 30, true, 35, "12", 1
	det.Extra = map[string]any{"cuenta_detracciones": "00000123456"}
	cpe.Calcular(det)
	casos["factura con detracción"] = det
	perc := base(cpe.Factura, "F001", n+7, gravado("PRODUCTO", "1", "1000"))
	perc.Operacion, perc.PercepcionTipo = 34, 1
	cpe.Calcular(perc)
	casos["factura con percepción"] = perc
	ex := base(cpe.Factura, "F001", n+8, exp)
	ex.Operacion, ex.ClienteTipoDoc, ex.ClienteDoc, ex.ClienteNombre, ex.Moneda, ex.TipoCambio = 18, "0", "-", "FOREIGN CLIENT LLC", "USD", "3.45"
	cpe.Calcular(ex)
	casos["exportación de servicios"] = ex
	nc := base(cpe.NotaCredito, "F001", n+9, gravado("SERVICIO", "2", "100"))
	nc.RefTipo, nc.RefSerie, nc.RefNumero, nc.TipoNotaCredito = cpe.Factura, "F001", n, 1
	casos["nota de crédito"] = nc
	nd := base(cpe.NotaDebito, "F001", n+10, gravado("INTERESES", "1", "10"))
	nd.RefTipo, nd.RefSerie, nd.RefNumero, nd.TipoNotaDebito = cpe.Factura, "F001", n, 1
	casos["nota de débito"] = nd
	ant := base(cpe.Factura, "F001", n+12, gravado("SALDO DEL SERVICIO", "1", "2000"),
		cpe.Item{Unidad: "ZZ", Descripcion: "ANTICIPO", Cantidad: "1", ValorUnitario: "500", TipoIGV: 1, AnticipoRegularizacion: true,
			AnticipoSerie: "F001", AnticipoNumero: n})
	ant.Operacion = 4
	cpe.Calcular(ant)
	if _, err := XML(emisor(), ant); err == nil {
		t.Error("advance regularization should be refused for now")
	}
	usd := base(cpe.Factura, "F001", n+11, gravado("SERVICIO", "1", "100"))
	usd.Moneda, usd.TipoCambio = "USD", "3.452"
	casos["factura en dólares"] = usd

	ctx := context.Background()
	for nombre, v := range casos {
		doc, err := XML(emisor(), v)
		if err != nil {
			t.Errorf("%s: %v", nombre, err)
			continue
		}
		signed, _, err := Firmar(doc, cert)
		if err != nil {
			t.Errorf("%s: %v", nombre, err)
			continue
		}
		var cdr CDR
		for intento := 0; intento < 5; intento++ { // the beta answers 401 when called too often
			time.Sleep(3 * time.Second)
			if cdr, err = cli.EnviarComprobante(ctx, Nombre(rucPrueba, v), signed); err == nil || !strings.Contains(err.Error(), "401") {
				break
			}
		}
		if err != nil {
			t.Errorf("%s: %v", nombre, err)
			continue
		}
		t.Logf("%s: %s %s %v", nombre, cdr.Codigo, cdr.Descripcion, cdr.Notas)
		if !cdr.Aceptado() {
			t.Errorf("%s rejected: %s %s", nombre, cdr.Codigo, cdr.Descripcion)
		}
	}
}

// TestBetaBajas cancels a factura (comunicación de baja) and a boleta
// (resumen diario, status 3) in SUNAT's beta and reads the tickets.
func TestBetaBajas(t *testing.T) {
	if os.Getenv("CONTABB_SUNAT_BETA") != "1" {
		t.Skip("CONTABB_SUNAT_BETA no está activado")
	}
	cert := certificado(t)
	cli := NuevoCliente(URLBeta, rucPrueba+"MODDATOS", "moddatos")
	ctx := context.Background()
	n := int(time.Now().Unix()%90000000) + 100
	fac := base(cpe.Factura, "F001", n, gravado("SERVICIO", "1", "100"))
	bol := base(cpe.Boleta, "B001", n, gravado("PRODUCTO", "2", "50"))
	bol.ClienteTipoDoc, bol.ClienteDoc, bol.ClienteNombre = "1", "12345678", "CLIENTE DNI"
	cpe.Calcular(bol)
	enviar := func(v *cpe.Comprobante) {
		doc, _ := XML(emisor(), v)
		signed, _, _ := Firmar(doc, cert)
		time.Sleep(3 * time.Second)
		if cdr, err := cli.EnviarComprobante(ctx, Nombre(rucPrueba, v), signed); err != nil || !cdr.Aceptado() {
			t.Fatalf("%s: %v %v", v.Serie, cdr, err)
		}
	}
	enviar(fac)
	enviar(bol)
	hoy := time.Now().Format("2006-01-02")
	dia := time.Now().Format("20060102")
	pruebas := []struct {
		nombre string
		doc    func(id string) ([]byte, error)
		id     string
	}{
		{"comunicación de baja", func(id string) ([]byte, error) {
			d, err := XMLBaja(emisor(), id, hoy, []*cpe.Comprobante{fac}, "ERROR EN EL PRECIO")
			if err != nil {
				return nil, err
			}
			b, _, err := Firmar(d, cert)
			return b, err
		}, fmt.Sprintf("RA-%s-%d", dia, n%1000)},
		{"resumen diario (anulación)", func(id string) ([]byte, error) {
			d, err := XMLResumen(emisor(), id, hoy, []*cpe.Comprobante{bol}, 3)
			if err != nil {
				return nil, err
			}
			b, _, err := Firmar(d, cert)
			return b, err
		}, fmt.Sprintf("RC-%s-%d", dia, n%1000)},
	}
	for _, p := range pruebas {
		signed, err := p.doc(p.id)
		if err != nil {
			t.Fatalf("%s: %v", p.nombre, err)
		}
		time.Sleep(3 * time.Second)
		ticket, err := cli.EnviarResumen(ctx, rucPrueba+"-"+p.id, signed)
		if err != nil {
			t.Errorf("%s: %v", p.nombre, err)
			continue
		}
		var estado string
		var cdr CDR
		for i := 0; i < 10; i++ {
			time.Sleep(3 * time.Second)
			if estado, cdr, err = cli.ConsultarTicket(ctx, ticket); err != nil || estado != TicketEnProceso {
				break
			}
		}
		t.Logf("%s: ticket %s, estado %s, CDR %s %s %v", p.nombre, ticket, estado, cdr.Codigo, cdr.Descripcion, err)
		if err != nil || estado != TicketAceptado || !cdr.Aceptado() {
			t.Errorf("%s no aceptada: %s %s %v", p.nombre, estado, cdr.Descripcion, err)
		}
	}
}
