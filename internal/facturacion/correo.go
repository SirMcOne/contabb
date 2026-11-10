package facturacion

import (
	"bytes"
	"context"
	"html/template"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/localization/pe/cpe"
)

// cuentaCorreo is the company's mail account, or the server's.
func (s *Service) cuentaCorreo(cfg Config) (correo.Config, error) {
	nombre := cfg.NombreComercial
	if nombre == "" {
		nombre = cfg.razonSocial
	}
	if cfg.SMTPServidor == "" {
		g := s.CorreoGlobal
		if !g.Configurado() {
			return g, contab.ValidationError{"configure la cuenta de correo saliente en Facturación > Configuración"}
		}
		g.Nombre = nombre
		return g, nil
	}
	c := correo.Config{Servidor: cfg.SMTPServidor, Puerto: cfg.SMTPPuerto, Usuario: cfg.SMTPUsuario, Remitente: cfg.SMTPRemitente, Nombre: nombre}
	if cfg.smtpClave != nil {
		if s.caja == nil {
			return c, contab.ValidationError{"el servidor no tiene clave maestra para leer las credenciales"}
		}
		v, err := s.caja.Descifrar(cfg.smtpClave, contexto(cfg.EmpresaID, "smtp_clave"))
		if err != nil {
			return c, err
		}
		c.Clave = string(v)
	}
	return c, nil
}

// CuentaCorreo is the mail account a company sends from: its own, or the
// server's. Other modules (pay slips) use it too.
func (s *Service) CuentaCorreo(ctx context.Context, empresa int) (correo.Config, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return correo.Config{}, err
	}
	return s.cuentaCorreo(cfg)
}

var cuerpoCorreo = template.Must(template.New("correo").Parse(`<!doctype html>
<html lang="es"><body style="font-family:Arial,Helvetica,sans-serif;color:#1f2933;max-width:560px;margin:0 auto;padding:16px">
<p>Estimado cliente:</p>
<p>{{.Emisor}} le envía su <strong>{{.Tipo}} electrónica {{.Numero}}</strong>.</p>
<table style="border-collapse:collapse;margin:12px 0;font-size:14px">
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Emisor</td><td>{{.Emisor}} · RUC {{.RUC}}</td></tr>
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Fecha de emisión</td><td>{{.Fecha}}</td></tr>
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Total</td><td><strong>{{.Moneda}} {{.Total}}</strong></td></tr>
</table>
{{if .Adjuntos}}<p>Adjuntamos {{.Adjuntos}}.</p>{{end}}
{{range .Enlaces}}<p><a href="{{.URL}}">{{.Nombre}}</a></p>{{end}}
<p style="color:#52606d;font-size:12px">Este correo se generó automáticamente; puede responderlo para comunicarse con {{.Emisor}}.</p>
</body></html>`))

// EnviarCorreo sends an issued voucher by mail: the printed representation,
// the signed XML and SUNAT's CDR (direct channel), or the OSE's links.
func (s *Service) EnviarCorreo(ctx context.Context, empresa int, id int64, para string) error {
	dest, err := correo.Direcciones(para)
	if err != nil {
		return contab.ValidationError{err.Error()}
	}
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return err
	}
	if d.Estado == Borrador || d.Estado == Rechazado || d.Datos.Numero == 0 {
		return contab.ValidationError{"solo se envían por correo los comprobantes emitidos"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return err
	}
	cuenta, err := s.cuentaCorreo(cfg)
	if err != nil {
		return err
	}
	v := d.Datos
	numero := v.Serie + "-" + strconv.Itoa(v.Numero)
	tipo := strings.ToLower(cpe.NombreTipo[v.Tipo])
	var adjuntos []correo.Adjunto
	var nombres []string
	if s.Representar != nil && d.TieneXML {
		if html, err := s.Representar(ctx, empresa, id); err == nil {
			adjuntos = append(adjuntos, correo.Adjunto{Nombre: cfg.ruc + "-" + v.Tipo + "-" + numero + ".html", Tipo: "text/html; charset=utf-8", Datos: html})
			nombres = append(nombres, "la representación impresa (ábrala en el navegador para imprimirla o guardarla como PDF)")
		}
	}
	for _, cual := range []string{"xml", "cdr"} {
		if data, nombre, err := s.Archivo(ctx, empresa, id, cual); err == nil {
			tipoMIME := "application/xml"
			if cual == "cdr" {
				tipoMIME = "application/zip"
				nombres = append(nombres, "la constancia de recepción de SUNAT (CDR)")
			} else {
				nombres = append(nombres, "el XML firmado")
			}
			adjuntos = append(adjuntos, correo.Adjunto{Nombre: nombre, Tipo: tipoMIME, Datos: data})
		}
	}
	type enlace struct{ Nombre, URL string }
	var enlaces []enlace
	for _, e := range []enlace{{"Ver el PDF", d.PDF}, {"Descargar el XML", d.XML}, {"Descargar el CDR", d.CDR}} {
		if strings.HasPrefix(e.URL, "https://") {
			enlaces = append(enlaces, e)
		}
	}
	var body bytes.Buffer
	if err := cuerpoCorreo.Execute(&body, map[string]any{
		"Emisor": cuenta.Nombre, "RUC": cfg.ruc, "Tipo": tipo, "Numero": numero, "Fecha": v.FechaEmision,
		"Moneda": v.Moneda, "Total": v.Totales.Total, "Adjuntos": unir(nombres), "Enlaces": enlaces,
	}); err != nil {
		return err
	}
	// replies go to the company's own account; with the server's there is none
	err = s.enviar(ctx, cuenta, correo.Mensaje{Para: dest, ResponderA: cfg.SMTPRemitente,
		Asunto: strings.ToUpper(tipo[:1]) + tipo[1:] + " electrónica " + numero + " · " + cuenta.Nombre, HTML: body.String(), Adjuntos: adjuntos})
	if err != nil {
		return contab.ValidationError{"no se envió el correo: " + err.Error()}
	}
	_, err = s.pool.Exec(ctx, `UPDATE cpe SET correo_enviado=$3, correo_destino=$4 WHERE id=$1 AND empresa_id=$2`,
		id, empresa, time.Now(), strings.Join(dest, ", "))
	return err
}

// unir joins phrases as Spanish prose: "a, b y c".
func unir(p []string) string {
	switch len(p) {
	case 0:
		return ""
	case 1:
		return p[0]
	}
	return strings.Join(p[:len(p)-1], ", ") + " y " + p[len(p)-1]
}

func capitalizar(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}
