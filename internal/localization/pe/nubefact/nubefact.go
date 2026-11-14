// Package nubefact sends electronic vouchers to the OSE NUBEFACT through
// its JSON API: generar_comprobante, consultar_comprobante,
// generar_anulacion and consultar_anulacion. Each company has its own
// route (URL) and token.
package nubefact

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
)

type Client struct {
	Ruta  string // https://api.nubefact.com/api/v1/<id>
	Token string
	HTTP  *http.Client
}

func New(ruta, token string) *Client {
	return &Client{Ruta: ruta, Token: token, HTTP: &http.Client{Timeout: 60 * time.Second}}
}

// Respuesta is NUBEFACT's answer for a voucher or a cancellation.
type Respuesta struct {
	TipoComprobante  int    `json:"tipo_de_comprobante,omitempty"`
	Serie            string `json:"serie,omitempty"`
	Numero           int    `json:"numero,omitempty"`
	Enlace           string `json:"enlace,omitempty"`
	EnlacePDF        string `json:"enlace_del_pdf,omitempty"`
	EnlaceXML        string `json:"enlace_del_xml,omitempty"`
	EnlaceCDR        string `json:"enlace_del_cdr,omitempty"`
	AceptadaPorSunat bool   `json:"aceptada_por_sunat"`
	SunatDescripcion string `json:"sunat_description,omitempty"`
	SunatNota        string `json:"sunat_note,omitempty"`
	SunatCodigo      string `json:"sunat_responsecode,omitempty"`
	SunatErrorSOAP   string `json:"sunat_soap_error,omitempty"`
	Anulado          bool   `json:"anulado,omitempty"`
	TicketSunat      string `json:"sunat_ticket_numero,omitempty"`
	CadenaQR         string `json:"cadena_para_codigo_qr,omitempty"`
	Hash             string `json:"codigo_hash,omitempty"`
}

// Rechazada tells whether SUNAT answered with an error code (2000-3999
// reject the voucher; 4000+ are observations on an accepted one).
func (r Respuesta) Rechazada() bool {
	if r.AceptadaPorSunat || r.SunatCodigo == "" || r.SunatCodigo == "0" {
		return false
	}
	var n int
	fmt.Sscan(r.SunatCodigo, &n)
	return n >= 2000 && n < 4000
}

// Error is an error answered by NUBEFACT ({"errors": "...", "codigo": 20}).
type Error struct {
	Codigo  int
	Mensaje string
}

func (e *Error) Error() string { return fmt.Sprintf("NUBEFACT %d: %s", e.Codigo, e.Mensaje) }

// Duplicado reports code 23: the voucher already exists in NUBEFACT.
func (e *Error) Duplicado() bool { return e.Codigo == 23 }

var tipoNubefact = map[string]int{cpe.Factura: 1, cpe.Boleta: 2, cpe.NotaCredito: 3, cpe.NotaDebito: 4}
var monedaNubefact = map[string]int{"PEN": 1, "USD": 2, "EUR": 3, "GBP": 4}

// Generar sends a computed and validated voucher.
func (c *Client) Generar(ctx context.Context, v *cpe.Comprobante) (Respuesta, error) {
	body, err := Documento(v)
	if err != nil {
		return Respuesta{}, err
	}
	return c.post(ctx, body)
}

// Consultar asks for the state of a voucher at SUNAT.
func (c *Client) Consultar(ctx context.Context, tipo, serie string, numero int) (Respuesta, error) {
	return c.post(ctx, map[string]any{"operacion": "consultar_comprobante", "tipo_de_comprobante": tipoNubefact[tipo], "serie": serie, "numero": numero})
}

// Anular requests the cancellation (comunicación de baja or resumen) of
// a voucher already accepted.
func (c *Client) Anular(ctx context.Context, tipo, serie string, numero int, motivo string) (Respuesta, error) {
	return c.post(ctx, map[string]any{"operacion": "generar_anulacion", "tipo_de_comprobante": tipoNubefact[tipo], "serie": serie,
		"numero": numero, "motivo": motivo})
}

// ConsultarAnulacion asks for the state of a cancellation.
func (c *Client) ConsultarAnulacion(ctx context.Context, tipo, serie string, numero int) (Respuesta, error) {
	return c.post(ctx, map[string]any{"operacion": "consultar_anulacion", "tipo_de_comprobante": tipoNubefact[tipo], "serie": serie, "numero": numero})
}

func (c *Client) post(ctx context.Context, body any) (Respuesta, error) {
	var r Respuesta
	if !strings.HasPrefix(c.Ruta, "https://") && !strings.HasPrefix(c.Ruta, "http://localhost") && !strings.HasPrefix(c.Ruta, "http://127.0.0.1") {
		return r, fmt.Errorf("la ruta de NUBEFACT debe empezar con https://")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return r, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Ruta, bytes.NewReader(data))
	if err != nil {
		return r, err
	}
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return r, fmt.Errorf("no se pudo conectar con NUBEFACT: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return r, err
	}
	var e struct {
		Errors any `json:"errors"`
		Codigo int `json:"codigo"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Errors != nil {
		return r, &Error{Codigo: e.Codigo, Mensaje: fmt.Sprint(e.Errors)}
	}
	if resp.StatusCode != http.StatusOK {
		return r, &Error{Codigo: resp.StatusCode, Mensaje: strings.TrimSpace(string(raw))}
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("respuesta inválida de NUBEFACT: %w", err)
	}
	return r, nil
}

// Documento builds the generar_comprobante JSON of a voucher.
func Documento(v *cpe.Comprobante) (map[string]any, error) {
	tipo, ok := tipoNubefact[v.Tipo]
	if !ok {
		return nil, fmt.Errorf("tipo de comprobante %q", v.Tipo)
	}
	moneda, ok := monedaNubefact[v.Moneda]
	if !ok {
		return nil, fmt.Errorf("moneda %q no admitida por NUBEFACT", v.Moneda)
	}
	if v.Operacion == cpe.OperacionHospedaje {
		// the operation and the guest's fields of NUBEFACT for it are not confirmed
		return nil, fmt.Errorf("la exportación de hospedaje a no domiciliados se emite por el envío directo a SUNAT; con NUBEFACT aún no está disponible")
	}
	t := v.Totales
	d := map[string]any{
		"operacion": "generar_comprobante", "tipo_de_comprobante": tipo, "serie": v.Serie, "numero": v.Numero,
		"sunat_transaction": v.Operacion, "cliente_tipo_de_documento": v.ClienteTipoDoc,
		"cliente_numero_de_documento": v.ClienteDoc, "cliente_denominacion": v.ClienteNombre,
		"cliente_direccion": v.ClienteDireccion, "cliente_email": v.ClienteEmail, "cliente_email_1": v.ClienteEmail1,
		"cliente_email_2": v.ClienteEmail2, "fecha_de_emision": fecha(v.FechaEmision), "fecha_de_vencimiento": fecha(v.FechaVencimiento),
		"moneda": moneda, "tipo_de_cambio": v.TipoCambio, "porcentaje_de_igv": v.PorcentajeIGV,
		"descuento_global": nz(v.DescuentoGlobal), "total_descuento": nz(t.Descuento), "total_anticipo": nz(t.Anticipo),
		"total_gravada": nz(t.Gravada), "total_inafecta": nz(t.Inafecta), "total_exonerada": nz(t.Exonerada),
		"total_igv": nz(t.IGV), "total_gratuita": nz(t.Gratuita), "total_otros_cargos": nz(t.OtrosCargos),
		"total_isc": nz(t.ISC), "total_impuestos_bolsas": nz(t.Bolsas), "total": t.Total,
		"detraccion": v.Detraccion, "observaciones": v.Observaciones,
		"enviar_automaticamente_a_la_sunat": true, "enviar_automaticamente_al_cliente": v.EnviarCliente,
		"condiciones_de_pago": v.CondicionesPago, "medio_de_pago": v.MedioPago, "orden_compra_servicio": v.OrdenCompra,
		"placa_vehiculo": v.Placa, "formato_de_pdf": v.FormatoPDF, "codigo_unico": v.Tipo + "-" + v.Serie + "-" + fmt.Sprint(v.Numero),
	}
	if v.Contingencia {
		d["generado_por_contingencia"] = true
	}
	if v.BienesSelva {
		d["bienes_region_selva"] = true
	}
	if v.ServiciosSelva {
		d["servicios_region_selva"] = true
	}
	if v.CodigoPais != "" {
		d["codigo_de_pais"] = v.CodigoPais
	}
	if v.PercepcionTipo != 0 {
		d["percepcion_tipo"], d["percepcion_base_imponible"], d["total_percepcion"], d["total_incluido_percepcion"] =
			v.PercepcionTipo, t.PercepcionBase, t.Percepcion, t.TotalConPercepcion
	}
	if v.RetencionTipo != 0 {
		d["retencion_tipo"], d["retencion_base_imponible"], d["total_retencion"] = v.RetencionTipo, t.RetencionBase, t.Retencion
	}
	if v.Detraccion {
		d["detraccion_tipo"], d["detraccion_total"] = v.DetraccionTipo, v.DetraccionTotal
		if v.DetraccionPorcentaje != "" {
			d["detraccion_porcentaje"] = v.DetraccionPorcentaje
		}
		if v.DetraccionMedioPago != 0 {
			d["medio_de_pago_detraccion"] = v.DetraccionMedioPago
		}
	}
	if v.Tipo == cpe.NotaCredito || v.Tipo == cpe.NotaDebito {
		d["documento_que_se_modifica_tipo"] = map[string]int{cpe.Factura: 1, cpe.Boleta: 2}[v.RefTipo]
		d["documento_que_se_modifica_serie"], d["documento_que_se_modifica_numero"] = v.RefSerie, v.RefNumero
		if v.Tipo == cpe.NotaCredito {
			d["tipo_de_nota_de_credito"] = v.TipoNotaCredito
		} else {
			d["tipo_de_nota_de_debito"] = v.TipoNotaDebito
		}
	}
	items := make([]map[string]any, len(v.Items))
	for i, it := range v.Items {
		m := map[string]any{
			"unidad_de_medida": it.Unidad, "codigo": it.Producto, "codigo_producto_sunat": it.CodigoSunat,
			"descripcion": it.Descripcion, "cantidad": it.Cantidad, "valor_unitario": it.ValorUnitario,
			"precio_unitario": it.PrecioUnitario, "descuento": nz(it.Descuento), "subtotal": it.Subtotal, "igv": it.IGV,
			"total": it.Total, "anticipo_regularizacion": it.AnticipoRegularizacion,
		}
		if it.TipoIVAP != 0 {
			m["tipo_de_ivap"] = fmt.Sprint(it.TipoIVAP)
		} else {
			m["tipo_de_igv"] = it.TipoIGV
		}
		if it.TipoISC != 0 {
			m["tipo_de_isc"], m["isc"] = it.TipoISC, it.ISC
		}
		if it.ImpuestoBolsas != "" {
			m["impuesto_bolsas"] = it.ImpuestoBolsas
		}
		if it.AnticipoRegularizacion {
			m["anticipo_documento_serie"], m["anticipo_documento_numero"] = it.AnticipoSerie, it.AnticipoNumero
		}
		items[i] = m
	}
	d["items"] = items
	if len(v.Guias) > 0 {
		g := make([]map[string]any, len(v.Guias))
		for i, x := range v.Guias {
			g[i] = map[string]any{"guia_tipo": x.Tipo, "guia_serie_numero": x.SerieNumero}
		}
		d["guias"] = g
	}
	if len(v.Cuotas) > 0 {
		q := make([]map[string]any, len(v.Cuotas))
		for i, x := range v.Cuotas {
			q[i] = map[string]any{"cuota": i + 1, "fecha_de_pago": fecha(x.Fecha), "importe": x.Importe}
		}
		d["venta_al_credito"] = q
		if d["medio_de_pago"] == "" {
			d["medio_de_pago"] = "credito"
		}
	}
	for k, x := range v.Extra { // less common fields, named as in the API
		if _, taken := d[k]; !taken {
			d[k] = x
		}
	}
	return d, nil
}

// fecha turns YYYY-MM-DD into the DD-MM-YYYY NUBEFACT expects.
func fecha(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return ""
	}
	return t.Format("02-01-2006")
}

// nz leaves zero amounts empty, as in the NUBEFACT examples.
func nz(s string) string {
	if strings.Trim(s, "0.") == "" {
		return ""
	}
	return s
}

// tipoGuia is NUBEFACT's number for the guía de remisión remitente.
const tipoGuia = 7

// GenerarGuia sends a validated guía de remisión remitente. NUBEFACT
// answers at once; SUNAT's acceptance comes later through ConsultarGuia.
func (c *Client) GenerarGuia(ctx context.Context, g *gre.Guia) (Respuesta, error) {
	return c.post(ctx, DocumentoGuia(g))
}

// ConsultarGuia asks for the state of a guía at SUNAT.
func (c *Client) ConsultarGuia(ctx context.Context, serie string, numero int) (Respuesta, error) {
	return c.post(ctx, map[string]any{"operacion": "consultar_guia", "tipo_de_comprobante": tipoGuia, "serie": serie, "numero": numero})
}

// DocumentoGuia builds the generar_guia JSON of a guía.
func DocumentoGuia(g *gre.Guia) map[string]any {
	d := map[string]any{
		"operacion": "generar_guia", "tipo_de_comprobante": tipoGuia, "serie": g.Serie, "numero": g.Numero,
		"cliente_tipo_de_documento": g.DestinatarioTipoDoc, "cliente_numero_de_documento": g.DestinatarioDoc,
		"cliente_denominacion": g.DestinatarioNombre, "cliente_direccion": g.Llegada.Direccion, "cliente_email": g.DestinatarioEmail,
		"fecha_de_emision": fecha(g.FechaEmision), "observaciones": g.Observaciones, "motivo_de_traslado": g.Motivo,
		"peso_bruto_total": g.Peso, "peso_bruto_unidad_de_medida": g.UnidadPeso, "tipo_de_transporte": g.Modalidad,
		"fecha_de_inicio_de_traslado": fecha(g.FechaTraslado),
		"punto_de_partida_ubigeo":     g.Partida.Ubigeo, "punto_de_partida_direccion": g.Partida.Direccion,
		"punto_de_llegada_ubigeo": g.Llegada.Ubigeo, "punto_de_llegada_direccion": g.Llegada.Direccion,
		"enviar_automaticamente_al_cliente": g.DestinatarioEmail != "",
	}
	if g.Motivo == "13" {
		d["motivo_de_traslado_otros_descripcion"] = g.MotivoDescripcion
	}
	if g.Bultos > 0 {
		d["numero_de_bultos"] = g.Bultos
	}
	if g.Partida.Establecimiento != "" {
		d["punto_de_partida_codigo_establecimiento_sunat"] = g.Partida.Establecimiento
	}
	if g.Llegada.Establecimiento != "" {
		d["punto_de_llegada_codigo_establecimiento_sunat"] = g.Llegada.Establecimiento
	}
	if g.Modalidad == gre.Publico {
		d["transportista_documento_tipo"], d["transportista_documento_numero"], d["transportista_denominacion"] =
			"6", g.TransportistaRUC, g.TransportistaNombre
	} else {
		d["transportista_placa_numero"] = g.Placa
		c := g.Conductor
		d["conductor_documento_tipo"], d["conductor_documento_numero"], d["conductor_nombre"], d["conductor_apellidos"],
			d["conductor_numero_licencia"] = c.TipoDoc, c.Doc, c.Nombres, c.Apellidos, c.Licencia
	}
	items := make([]map[string]any, len(g.Items))
	for i, it := range g.Items {
		items[i] = map[string]any{"unidad_de_medida": it.Unidad, "codigo": it.Codigo, "descripcion": it.Descripcion, "cantidad": it.Cantidad}
	}
	d["items"] = items
	if len(g.Documentos) > 0 {
		docs := make([]map[string]any, len(g.Documentos))
		for i, x := range g.Documentos {
			serie, numero, _ := strings.Cut(x.Numero, "-")
			docs[i] = map[string]any{"tipo": x.Tipo, "serie": serie, "numero": numero}
		}
		d["documento_relacionado"] = docs
	}
	return d
}
