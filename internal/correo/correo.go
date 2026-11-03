// Package correo sends e-mail through an SMTP server: always over TLS
// (implicit on port 465, STARTTLS otherwise), with HTML body and
// attachments.
package correo

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Config is an outgoing mail account.
type Config struct {
	Servidor  string
	Puerto    int
	Usuario   string
	Clave     string
	Remitente string // address the mail comes from
	Nombre    string // name shown with the address
}

func (c Config) Configurado() bool { return c.Servidor != "" && c.Remitente != "" }

type Adjunto struct {
	Nombre, Tipo string
	Datos        []byte
}

type Mensaje struct {
	Para       []string
	ResponderA string
	Asunto     string
	HTML       string
	Adjuntos   []Adjunto
}

// Direcciones splits and checks a list of addresses separated by commas or
// semicolons.
func Direcciones(s string) ([]string, error) {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		a, err := mail.ParseAddress(p)
		if err != nil {
			return nil, fmt.Errorf("correo inválido: %s", p)
		}
		out = append(out, a.Address)
	}
	if len(out) == 0 {
		return nil, errors.New("indique el correo del destinatario")
	}
	return out, nil
}

// inseguroLocal lets tests talk to a plain local server; real servers
// always need TLS.
var inseguroLocal = false

// Enviar delivers m through the account c.
func Enviar(ctx context.Context, c Config, m Mensaje) error {
	if !c.Configurado() {
		return errors.New("no hay una cuenta de correo configurada para enviar")
	}
	if len(m.Para) == 0 {
		return errors.New("indique el correo del destinatario")
	}
	if c.Puerto == 0 {
		c.Puerto = 587
	}
	data, err := componer(c, m)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(c.Servidor, strconv.Itoa(c.Puerto))
	d := net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	if c.Puerto == 465 {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: c.Servidor}}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("no se pudo conectar con el servidor de correo %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	} else {
		conn.SetDeadline(time.Now().Add(60 * time.Second))
	}
	cl, err := smtp.NewClient(conn, c.Servidor)
	if err != nil {
		conn.Close()
		return fmt.Errorf("servidor de correo: %w", err)
	}
	defer cl.Close()
	if c.Puerto != 465 {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(&tls.Config{ServerName: c.Servidor}); err != nil {
				return fmt.Errorf("servidor de correo (TLS): %w", err)
			}
		} else if !inseguroLocal {
			return errors.New("el servidor de correo no ofrece conexión cifrada (STARTTLS); use el puerto 465 u otro servidor")
		}
	}
	if c.Usuario != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.Usuario, c.Clave, c.Servidor)); err != nil {
			return fmt.Errorf("el servidor de correo rechazó el usuario o la clave: %w", err)
		}
	}
	if err := cl.Mail(c.Remitente); err != nil {
		return fmt.Errorf("servidor de correo (remitente): %w", err)
	}
	for _, p := range m.Para {
		if err := cl.Rcpt(p); err != nil {
			return fmt.Errorf("servidor de correo (destinatario %s): %w", p, err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("servidor de correo: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("servidor de correo: %w", err)
	}
	return cl.Quit()
}

// componer builds the MIME message.
func componer(c Config, m Mensaje) ([]byte, error) {
	var b bytes.Buffer
	frontera := limite()
	from := (&mail.Address{Name: c.Nombre, Address: c.Remitente}).String()
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	h("From", from)
	h("To", strings.Join(m.Para, ", "))
	if m.ResponderA != "" {
		h("Reply-To", m.ResponderA)
	}
	h("Subject", mime.QEncoding.Encode("utf-8", m.Asunto))
	h("Date", time.Now().Format(time.RFC1123Z))
	h("Message-ID", "<"+limite()+"@"+dominio(c.Remitente)+">")
	h("MIME-Version", "1.0")
	h("Content-Type", `multipart/mixed; boundary="`+frontera+`"`)
	b.WriteString("\r\n")
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", frontera)
	lineas(&b, []byte(m.HTML))
	for _, a := range m.Adjuntos {
		if strings.ContainsAny(a.Nombre, "\"\r\n") {
			return nil, fmt.Errorf("nombre de adjunto inválido: %q", a.Nombre)
		}
		tipo := a.Tipo
		if tipo == "" {
			tipo = "application/octet-stream"
		}
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; name=\"%s\"\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=\"%s\"\r\n\r\n",
			frontera, tipo, a.Nombre, a.Nombre)
		lineas(&b, a.Datos)
	}
	fmt.Fprintf(&b, "--%s--\r\n", frontera)
	return b.Bytes(), nil
}

// lineas writes data in base64, 76 characters per line.
func lineas(b *bytes.Buffer, data []byte) {
	s := base64.StdEncoding.EncodeToString(data)
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
}

func limite() string {
	r := make([]byte, 12)
	rand.Read(r)
	return hex.EncodeToString(r)
}

func dominio(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return "localhost"
}
