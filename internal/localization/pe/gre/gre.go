// Package gre models the guía de remisión electrónica remitente (SUNAT
// type 09): the document that supports a transfer of goods, with where
// they leave from and arrive, how they travel and what is carried.
package gre

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"contabb/internal/localization/pe/cpe"
)

// Remitente is the SUNAT type of the guía issued by the owner of the goods.
const Remitente = "09"

// Opcion is a code of a SUNAT catalogue with its name.
type Opcion struct{ Codigo, Nombre string }

// Motivos are the reasons for the transfer (catalogue 20).
var Motivos = []Opcion{
	{"01", "Venta"}, {"14", "Venta sujeta a confirmación del comprador"}, {"03", "Venta con entrega a terceros"},
	{"02", "Compra"}, {"04", "Traslado entre establecimientos de la misma empresa"},
	{"18", "Traslado emisor itinerante de comprobantes de pago"}, {"05", "Consignación"}, {"06", "Devolución"},
	{"07", "Recojo de bienes transformados"}, {"17", "Traslado de bienes para transformación"}, {"08", "Importación"},
	{"09", "Exportación"}, {"19", "Traslado a zona primaria"}, {"13", "Otros"},
}

// Relacionados are the documents a guía can refer to (catalogue 61).
var Relacionados = []Opcion{
	{"01", "Factura"}, {"03", "Boleta de venta"}, {"04", "Liquidación de compra"}, {"09", "Guía de remisión remitente"},
	{"12", "Ticket de máquina registradora"}, {"31", "Guía de remisión transportista"}, {"50", "Declaración aduanera de mercancías"},
}

// Nombre returns the name of a code in a catalogue.
func Nombre(cat []Opcion, codigo string) string {
	for _, o := range cat {
		if o.Codigo == codigo {
			return o.Nombre
		}
	}
	return ""
}

// Transport modes (catalogue 18).
const (
	Publico = "01" // a carrier company moves the goods
	Privado = "02" // the issuer's own vehicle and driver
)

// Guia is a despatch advice as entered by the user.
type Guia struct {
	Serie         string `json:"serie"`
	Numero        int    `json:"numero"`
	FechaEmision  string `json:"fecha_emision"`          // YYYY-MM-DD
	HoraEmision   string `json:"hora_emision,omitempty"` // set when it is sent
	Observaciones string `json:"observaciones,omitempty"`

	DestinatarioTipoDoc string `json:"destinatario_tipo_doc"` // 6 RUC, 1 DNI, 4, 7, A…
	DestinatarioDoc     string `json:"destinatario_doc"`
	DestinatarioNombre  string `json:"destinatario_nombre"`
	DestinatarioEmail   string `json:"destinatario_email,omitempty"`

	Motivo            string `json:"motivo"` // catalogue 20
	MotivoDescripcion string `json:"motivo_descripcion,omitempty"`
	Modalidad         string `json:"modalidad"`      // Publico or Privado
	FechaTraslado     string `json:"fecha_traslado"` // start of the transfer
	Peso              string `json:"peso"`           // gross weight
	UnidadPeso        string `json:"unidad_peso"`    // KGM, TNE
	Bultos            int    `json:"bultos,omitempty"`
	// VehiculoM1L marks a transfer in a vehicle of category M1 or L (cars,
	// motorcycles): SUNAT does not ask for the vehicle and driver.
	VehiculoM1L bool `json:"vehiculo_m1l,omitempty"`

	TransportistaRUC    string `json:"transportista_ruc,omitempty"`
	TransportistaNombre string `json:"transportista_nombre,omitempty"`
	TransportistaMTC    string `json:"transportista_mtc,omitempty"` // registration at the transport ministry

	Placa     string    `json:"placa,omitempty"`
	Conductor Conductor `json:"conductor"`

	Partida Punto `json:"partida"`
	Llegada Punto `json:"llegada"`

	Documentos []Documento `json:"documentos,omitempty"`
	Items      []Item      `json:"items"`
}

// Conductor is the driver in a private transfer.
type Conductor struct {
	TipoDoc   string `json:"tipo_doc,omitempty"` // 1 DNI, 4, 7
	Doc       string `json:"doc,omitempty"`
	Nombres   string `json:"nombres,omitempty"`
	Apellidos string `json:"apellidos,omitempty"`
	Licencia  string `json:"licencia,omitempty"`
}

// Punto is where the goods leave from or arrive.
type Punto struct {
	Ubigeo    string `json:"ubigeo"`
	Direccion string `json:"direccion"`
	// Establecimiento is the SUNAT code of the annex (0000 main address);
	// required when the transfer is between the issuer's own premises.
	Establecimiento string `json:"establecimiento,omitempty"`
}

// Documento is a document related to the transfer (the invoice, a DAM…).
type Documento struct {
	Tipo   string `json:"tipo"`          // catalogue 61
	Numero string `json:"numero"`        // serie-número
	RUC    string `json:"ruc,omitempty"` // issuer of the document; empty: the guía's issuer
}

// Item is a good carried.
type Item struct {
	Codigo      string   `json:"codigo,omitempty"`
	CodigoSunat string   `json:"codigo_sunat,omitempty"`
	Descripcion string   `json:"descripcion"`
	Unidad      string   `json:"unidad"`
	Cantidad    string   `json:"cantidad"`
	LineaOrden  int      `json:"linea_orden,omitempty"` // line of the sales order it delivers
	Series      []string `json:"series,omitempty"`      // serial numbers of a good kept by unit
}

// Normalizar uppercases and trims what SUNAT compares.
func (g *Guia) Normalizar() {
	up := func(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
	g.Serie, g.DestinatarioDoc, g.DestinatarioNombre = up(g.Serie), strings.TrimSpace(g.DestinatarioDoc), strings.TrimSpace(g.DestinatarioNombre)
	g.MotivoDescripcion, g.Observaciones = strings.TrimSpace(g.MotivoDescripcion), strings.TrimSpace(g.Observaciones)
	g.TransportistaRUC, g.TransportistaNombre, g.TransportistaMTC = strings.TrimSpace(g.TransportistaRUC), strings.TrimSpace(g.TransportistaNombre), up(g.TransportistaMTC)
	g.Placa = strings.NewReplacer("-", "", " ", "").Replace(up(g.Placa))
	c := &g.Conductor
	c.Doc, c.Nombres, c.Apellidos, c.Licencia = strings.TrimSpace(c.Doc), up(c.Nombres), up(c.Apellidos), up(c.Licencia)
	for _, p := range []*Punto{&g.Partida, &g.Llegada} {
		p.Ubigeo, p.Direccion, p.Establecimiento = strings.TrimSpace(p.Ubigeo), up(p.Direccion), strings.TrimSpace(p.Establecimiento)
	}
	for i := range g.Documentos {
		d := &g.Documentos[i]
		d.Numero, d.RUC = up(d.Numero), strings.TrimSpace(d.RUC)
	}
	for i := range g.Items {
		it := &g.Items[i]
		it.Codigo, it.Unidad, it.Descripcion, it.Cantidad = up(it.Codigo), up(it.Unidad), strings.TrimSpace(it.Descripcion), strings.TrimSpace(it.Cantidad)
		if it.Unidad == "" {
			it.Unidad = "NIU"
		}
	}
	if g.UnidadPeso == "" {
		g.UnidadPeso = "KGM"
	}
	if g.Modalidad == "" {
		g.Modalidad = Privado
	}
}

// Validar checks the guía against SUNAT's rules; rucEmisor is the issuer's.
func Validar(g *Guia, rucEmisor string) error {
	g.Normalizar()
	var errs cpe.Errores
	if len(g.Serie) != 4 || g.Serie[0] != 'T' {
		errs = append(errs, "la serie de la guía de remisión tiene 4 caracteres y empieza con T")
	}
	emision, err := time.Parse("2006-01-02", g.FechaEmision)
	if err != nil {
		errs = append(errs, "fecha de emisión inválida")
	}
	if t, err := time.Parse("2006-01-02", g.FechaTraslado); err != nil || t.Before(emision) {
		errs = append(errs, "la fecha de inicio del traslado no puede ser anterior a la emisión")
	}
	if Nombre(Motivos, g.Motivo) == "" {
		errs = append(errs, "indique el motivo del traslado")
	}
	if g.Motivo == "13" && g.MotivoDescripcion == "" {
		errs = append(errs, "describa el motivo del traslado")
	}
	if g.DestinatarioNombre == "" {
		errs = append(errs, "falta el nombre o razón social del destinatario")
	}
	switch {
	case g.DestinatarioTipoDoc == "6" && !RUCValido(g.DestinatarioDoc):
		errs = append(errs, "el RUC del destinatario no es válido")
	case g.DestinatarioTipoDoc == "1" && !digitos(g.DestinatarioDoc, 8):
		errs = append(errs, "el DNI del destinatario debe tener 8 dígitos")
	case g.DestinatarioDoc == "":
		errs = append(errs, "falta el documento del destinatario")
	}
	if g.Motivo == "04" {
		if g.DestinatarioDoc != rucEmisor {
			errs = append(errs, "en un traslado entre establecimientos de la misma empresa el destinatario es la propia empresa")
		}
		if g.Partida.Establecimiento == "" || g.Llegada.Establecimiento == "" {
			errs = append(errs, "en un traslado entre establecimientos indique el código SUNAT de ambos establecimientos")
		}
	}
	if p, ok := new(big.Rat).SetString(g.Peso); !ok || p.Sign() <= 0 {
		errs = append(errs, "indique el peso bruto total")
	}
	if g.UnidadPeso != "KGM" && g.UnidadPeso != "TNE" {
		errs = append(errs, "el peso va en kilogramos o toneladas")
	}
	if g.Bultos < 0 {
		errs = append(errs, "número de bultos inválido")
	}
	switch g.Modalidad {
	case Publico:
		if !RUCValido(g.TransportistaRUC) || g.TransportistaNombre == "" {
			errs = append(errs, "en el transporte público indique el RUC y la razón social del transportista")
		}
		if g.TransportistaRUC == rucEmisor {
			errs = append(errs, "en el transporte público el transportista es otra empresa; si traslada con su vehículo elija transporte privado")
		}
	case Privado:
		if g.VehiculoM1L {
			break
		}
		if len(g.Placa) < 6 || len(g.Placa) > 8 || strings.Trim(g.Placa, "ABCDEFGHIJKLMNÑOPQRSTUVWXYZ0123456789") != "" {
			errs = append(errs, "indique la placa del vehículo (6 a 8 letras y números)")
		}
		c := g.Conductor
		if c.Doc == "" || c.Nombres == "" || c.Apellidos == "" || c.Licencia == "" {
			errs = append(errs, "indique el documento, nombres, apellidos y licencia del conductor")
		} else if c.TipoDoc == "1" && !digitos(c.Doc, 8) {
			errs = append(errs, "el DNI del conductor debe tener 8 dígitos")
		}
		if len(c.Licencia) > 10 {
			errs = append(errs, "la licencia de conducir tiene hasta 10 caracteres")
		}
	default:
		errs = append(errs, "indique la modalidad del traslado")
	}
	for nombre, p := range map[string]Punto{"partida": g.Partida, "llegada": g.Llegada} {
		if !digitos(p.Ubigeo, 6) || p.Direccion == "" {
			errs = append(errs, "indique el ubigeo y la dirección del punto de "+nombre)
		}
		if p.Establecimiento != "" && !digitos(p.Establecimiento, 4) {
			errs = append(errs, "el código de establecimiento del punto de "+nombre+" tiene 4 dígitos")
		}
	}
	for i, d := range g.Documentos {
		if Nombre(Relacionados, d.Tipo) == "" || d.Numero == "" {
			errs = append(errs, fmt.Sprintf("documento relacionado %d: indique el tipo y el número", i+1))
		} else if d.RUC != "" && !RUCValido(d.RUC) {
			errs = append(errs, fmt.Sprintf("documento relacionado %d: RUC del emisor inválido", i+1))
		}
	}
	if len(g.Items) == 0 {
		errs = append(errs, "agregue al menos un bien a trasladar")
	}
	for i, it := range g.Items {
		if q, ok := new(big.Rat).SetString(it.Cantidad); !ok || q.Sign() <= 0 || it.Descripcion == "" {
			errs = append(errs, fmt.Sprintf("bien %d: indique la descripción y una cantidad mayor que cero", i+1))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func digitos(s string, n int) bool { return len(s) == n && strings.Trim(s, "0123456789") == "" }

// RUCValido checks the length and check digit of a RUC.
func RUCValido(s string) bool {
	if !digitos(s, 11) {
		return false
	}
	w := []int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2}
	sum := 0
	for i, x := range w {
		sum += int(s[i]-'0') * x
	}
	d := 11 - sum%11
	if d == 10 {
		d = 0
	} else if d == 11 {
		d = 1
	}
	return int(s[10]-'0') == d
}
