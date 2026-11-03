package correo

import (
	"bufio"
	"context"
	"encoding/base64"
	"mime"
	"net"
	"net/mail"
	"strings"
	"testing"
)

// servidorFalso is a minimal SMTP server that keeps the last message.
func servidorFalso(t *testing.T) (string, int, *string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var recibido string
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { conn.Write([]byte(s + "\r\n")) }
		say("220 falso")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-falso")
				say("250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH PLAIN"):
				raw, _ := base64.StdEncoding.DecodeString(strings.Fields(strings.TrimSpace(line))[2])
				if string(raw) != "\x00usuario\x00clave" {
					say("535 credenciales")
					continue
				}
				say("235 ok")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
				say("250 ok")
			case cmd == "DATA":
				say("354 adelante")
				var sb strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					sb.WriteString(l)
				}
				recibido = sb.String()
				say("250 recibido")
			case cmd == "QUIT":
				say("221 chau")
				return
			default:
				say("250 ok")
			}
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, &recibido
}

func TestEnviar(t *testing.T) {
	inseguroLocal = true
	defer func() { inseguroLocal = false }()
	host, port, recibido := servidorFalso(t)
	cfg := Config{Servidor: host, Puerto: port, Usuario: "usuario", Clave: "clave", Remitente: "ventas@empresa.pe", Nombre: "Empresa Ñandú SAC"}
	err := Enviar(context.Background(), cfg, Mensaje{Para: []string{"cliente@correo.pe"}, ResponderA: "ventas@empresa.pe",
		Asunto: "Factura F001-1 de Empresa Ñandú", HTML: "<p>Hola</p>",
		Adjuntos: []Adjunto{{Nombre: "20100070970-01-F001-1.xml", Tipo: "application/xml", Datos: []byte("<Invoice/>")}}})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(*recibido))
	if err != nil {
		t.Fatalf("not a valid message: %v\n%s", err, *recibido)
	}
	dec := new(mime.WordDecoder)
	if subj, _ := dec.DecodeHeader(msg.Header.Get("Subject")); subj != "Factura F001-1 de Empresa Ñandú" {
		t.Errorf("subject %q", subj)
	}
	if !strings.Contains(*recibido, `filename="20100070970-01-F001-1.xml"`) ||
		!strings.Contains(*recibido, base64.StdEncoding.EncodeToString([]byte("<Invoice/>"))) {
		t.Errorf("attachment missing:\n%s", *recibido)
	}
	if _, err := Direcciones("a@b.pe; mal"); err == nil {
		t.Error("bad address accepted")
	}
	if d, _ := Direcciones("a@b.pe, c@d.pe"); len(d) != 2 {
		t.Errorf("addresses %v", d)
	}
}

func TestSinTLS(t *testing.T) {
	host, port, _ := servidorFalso(t)
	err := Enviar(context.Background(), Config{Servidor: host, Puerto: port, Remitente: "a@b.pe"}, Mensaje{Para: []string{"c@d.pe"}})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("a server without TLS must be refused: %v", err)
	}
}
