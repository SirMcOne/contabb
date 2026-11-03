package see

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"
)

// SUNAT web services.
const (
	URLBeta       = "https://e-beta.sunat.gob.pe/ol-ti-itcpfegem-beta/billService"
	URLProduccion = "https://e-factura.sunat.gob.pe/ol-ti-itcpfegem/billService"
)

// Cliente calls SUNAT's billService with a secondary SOL user.
type Cliente struct {
	URL     string
	Usuario string // RUC + secondary user, e.g. 20123456789MODDATOS
	Clave   string
	HTTP    *http.Client
}

func NuevoCliente(url, usuario, clave string) *Cliente {
	return &Cliente{URL: url, Usuario: usuario, Clave: clave, HTTP: &http.Client{Timeout: 90 * time.Second}}
}

// CDR is SUNAT's answer (constancia de recepción).
type CDR struct {
	Codigo      string // ResponseCode: 0 accepted; 2000-3999 rejected; 4000+ accepted with observations
	Descripcion string
	Notas       []string // observations
	Zip         []byte   // the R-*.zip as received
	// Enlace is the address SUNAT gives a guía de remisión for its QR code.
	Enlace string
}

func (c CDR) Aceptado() bool {
	var n int
	fmt.Sscan(c.Codigo, &n)
	return c.Codigo == "0" || n >= 4000
}

// Fault is a SOAP fault: the voucher was not processed (codes 0100-1999,
// it can be sent again) or was rejected (2000-3999).
type Fault struct {
	Codigo  string
	Mensaje string
}

func (f *Fault) Error() string { return "SUNAT " + f.Codigo + ": " + f.Mensaje }

// Rechazo tells whether SUNAT rejected the voucher (as opposed to an
// exception where it can be resent unchanged).
func (f *Fault) Rechazo() bool {
	var n int
	fmt.Sscan(f.Codigo, &n)
	return n >= 2000 && n < 4000
}

// Zip packs a signed XML as SUNAT expects (nombre.zip containing nombre.xml).
func Zip(nombre string, xmlFirmado []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(nombre + ".xml")
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(xmlFirmado); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EnviarComprobante sends a signed voucher (sendBill) and returns its CDR.
func (c *Cliente) EnviarComprobante(ctx context.Context, nombre string, xmlFirmado []byte) (CDR, error) {
	z, err := Zip(nombre, xmlFirmado)
	if err != nil {
		return CDR{}, err
	}
	body := `<ser:sendBill><fileName>` + nombre + `.zip</fileName><contentFile>` + base64.StdEncoding.EncodeToString(z) + `</contentFile></ser:sendBill>`
	resp, err := c.llamar(ctx, "urn:sendBill", body)
	if err != nil {
		return CDR{}, err
	}
	var r struct {
		App string `xml:"Body>sendBillResponse>applicationResponse"`
	}
	if err := xml.Unmarshal(resp, &r); err != nil || r.App == "" {
		return CDR{}, fmt.Errorf("respuesta de SUNAT sin CDR")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.App))
	if err != nil {
		return CDR{}, err
	}
	return LeerCDR(raw)
}

func (c *Cliente) llamar(ctx context.Context, accion, body string) ([]byte, error) {
	env := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ser="http://service.sunat.gob.pe" ` +
		`xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd">` +
		`<soapenv:Header><wsse:Security><wsse:UsernameToken><wsse:Username>` + html.EscapeString(c.Usuario) + `</wsse:Username>` +
		`<wsse:Password>` + html.EscapeString(c.Clave) + `</wsse:Password></wsse:UsernameToken></wsse:Security></soapenv:Header>` +
		`<soapenv:Body>` + body + `</soapenv:Body></soapenv:Envelope>`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, strings.NewReader(env))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", accion)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no se pudo conectar con SUNAT: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var f struct {
		Code   string `xml:"Body>Fault>faultcode"`
		String string `xml:"Body>Fault>faultstring"`
		Detail string `xml:"Body>Fault>detail>message"`
	}
	if xml.Unmarshal(raw, &f) == nil && (f.Code != "" || f.String != "") {
		code := f.Code
		if i := strings.LastIndexAny(code, ".:"); i >= 0 {
			code = code[i+1:]
		}
		msg := strings.TrimSpace(f.String)
		if f.Detail != "" {
			msg += " (" + strings.TrimSpace(f.Detail) + ")"
		}
		if strings.Trim(code, "0123456789") != "" { // faultstring holds the code
			code, msg = strings.TrimSpace(f.String), strings.TrimSpace(f.Detail)
		}
		return nil, &Fault{Codigo: code, Mensaje: msg}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SUNAT respondió %d", resp.StatusCode)
	}
	return raw, nil
}

// LeerCDR reads the ResponseCode, description and notes of a CDR zip.
func LeerCDR(zipCDR []byte) (CDR, error) {
	cdr := CDR{Zip: zipCDR}
	zr, err := zip.NewReader(bytes.NewReader(zipCDR), int64(len(zipCDR)))
	if err != nil {
		return cdr, fmt.Errorf("CDR inválido: %w", err)
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".xml") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return cdr, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 4<<20))
		rc.Close()
		if err != nil {
			return cdr, err
		}
		var r struct {
			Codigo string   `xml:"DocumentResponse>Response>ResponseCode"`
			Desc   string   `xml:"DocumentResponse>Response>Description"`
			Notas  []string `xml:"Note"`
			Enlace string   `xml:"DocumentResponse>DocumentReference>DocumentDescription"`
		}
		if err := xml.Unmarshal(data, &r); err != nil {
			return cdr, fmt.Errorf("CDR ilegible: %w", err)
		}
		cdr.Codigo, cdr.Descripcion, cdr.Notas = strings.TrimSpace(r.Codigo), strings.TrimSpace(r.Desc), r.Notas
		if e := strings.TrimSpace(r.Enlace); strings.HasPrefix(e, "https://") {
			cdr.Enlace = e
		}
		return cdr, nil
	}
	return cdr, errors.New("el CDR no contiene XML")
}

// Ticket states answered by getStatus.
const (
	TicketAceptado  = "0"
	TicketEnProceso = "98"
	TicketRechazado = "99"
)

// EnviarResumen sends a comunicación de baja or a resumen diario
// (sendSummary); SUNAT answers with a ticket to query later.
func (c *Cliente) EnviarResumen(ctx context.Context, nombre string, xmlFirmado []byte) (string, error) {
	z, err := Zip(nombre, xmlFirmado)
	if err != nil {
		return "", err
	}
	body := `<ser:sendSummary><fileName>` + nombre + `.zip</fileName><contentFile>` + base64.StdEncoding.EncodeToString(z) + `</contentFile></ser:sendSummary>`
	resp, err := c.llamar(ctx, "urn:sendSummary", body)
	if err != nil {
		return "", err
	}
	var r struct {
		Ticket string `xml:"Body>sendSummaryResponse>ticket"`
	}
	if err := xml.Unmarshal(resp, &r); err != nil || strings.TrimSpace(r.Ticket) == "" {
		return "", fmt.Errorf("SUNAT no devolvió ticket")
	}
	return strings.TrimSpace(r.Ticket), nil
}

// ConsultarTicket asks for the result of a summary: TicketEnProceso, or
// the final state with its CDR.
func (c *Cliente) ConsultarTicket(ctx context.Context, ticket string) (string, CDR, error) {
	resp, err := c.llamar(ctx, "urn:getStatus", `<ser:getStatus><ticket>`+html.EscapeString(ticket)+`</ticket></ser:getStatus>`)
	if err != nil {
		return "", CDR{}, err
	}
	var r struct {
		Codigo    string `xml:"Body>getStatusResponse>status>statusCode"`
		Contenido string `xml:"Body>getStatusResponse>status>content"`
	}
	if err := xml.Unmarshal(resp, &r); err != nil {
		return "", CDR{}, fmt.Errorf("respuesta de SUNAT ilegible: %w", err)
	}
	estado := strings.TrimSpace(r.Codigo)
	if estado == TicketEnProceso || strings.TrimSpace(r.Contenido) == "" {
		return estado, CDR{}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Contenido))
	if err != nil {
		return estado, CDR{}, err
	}
	cdr, err := LeerCDR(raw)
	return estado, cdr, err
}
