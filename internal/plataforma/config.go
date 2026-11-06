package plataforma

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"contabb/internal/correo"
	"contabb/internal/db"
	"contabb/internal/password"

	"github.com/jackc/pgx/v5"
)

// Config is the platform's mail account and the demo e-mail.
type Config struct {
	SMTPServidor   string
	SMTPPuerto     int
	SMTPUsuario    string
	SMTPRemitente  string
	SMTPNombre     string
	AvisoCorreo    string // who hears of each new request
	DemoActivo     bool   // send the demo data on every request
	DemoLicencia   string
	DemoUsuario    string
	DemoURL        string
	DemoAsunto     string
	DemoMensaje    string
	TieneSMTPClave bool
	TieneDemoClave bool

	smtpClave, demoClave string
}

// Contexts the sealed passwords are bound to.
const (
	ctxSMTP = "plataforma:smtp_clave"
	ctxDemo = "plataforma:demo_clave"
)

// Correo is the account to send with.
func (c Config) Correo() correo.Config {
	return correo.Config{Servidor: c.SMTPServidor, Puerto: c.SMTPPuerto, Usuario: c.SMTPUsuario, Clave: c.smtpClave,
		Remitente: c.SMTPRemitente, Nombre: c.SMTPNombre}
}

func (s *Service) Config(ctx context.Context) (Config, error) {
	var c Config
	var smtp, demo []byte
	err := s.pool.QueryRow(ctx, `SELECT smtp_servidor, smtp_puerto, smtp_usuario, smtp_clave, smtp_remitente, smtp_nombre, aviso_correo,
		demo_activo, demo_licencia, demo_usuario, demo_clave, demo_url, demo_asunto, demo_mensaje FROM plataforma_config WHERE id = 1`).
		Scan(&c.SMTPServidor, &c.SMTPPuerto, &c.SMTPUsuario, &smtp, &c.SMTPRemitente, &c.SMTPNombre, &c.AvisoCorreo,
			&c.DemoActivo, &c.DemoLicencia, &c.DemoUsuario, &demo, &c.DemoURL, &c.DemoAsunto, &c.DemoMensaje)
	if err != nil {
		return c, err
	}
	c.TieneSMTPClave, c.TieneDemoClave = len(smtp) > 0, len(demo) > 0
	if c.TieneSMTPClave {
		p, err := s.caja.Descifrar(smtp, ctxSMTP)
		if err != nil {
			return c, err
		}
		c.smtpClave = string(p)
	}
	if c.TieneDemoClave {
		p, err := s.caja.Descifrar(demo, ctxDemo)
		if err != nil {
			return c, err
		}
		c.demoClave = string(p)
	}
	return c, nil
}

// GuardarConfig stores c. An empty smtpClave or demoClave keeps the stored
// one. A new demo password is also set on the demo user, so the e-mail and
// the login always agree.
func (s *Service) GuardarConfig(ctx context.Context, c Config, smtpClave, demoClave string) error {
	trim := func(p *string) { *p = strings.TrimSpace(*p) }
	for _, p := range []*string{&c.SMTPServidor, &c.SMTPUsuario, &c.SMTPRemitente, &c.SMTPNombre, &c.AvisoCorreo, &c.DemoLicencia,
		&c.DemoUsuario, &c.DemoURL, &c.DemoAsunto} {
		trim(p)
	}
	c.DemoLicencia = strings.ToLower(c.DemoLicencia)
	c.DemoUsuario = strings.ToUpper(c.DemoUsuario)
	c.DemoMensaje = strings.TrimSpace(strings.ReplaceAll(c.DemoMensaje, "\r\n", "\n"))
	if c.SMTPPuerto == 0 {
		c.SMTPPuerto = 587
	}
	if c.SMTPPuerto < 1 || c.SMTPPuerto > 65535 {
		return errors.New("puerto de correo inválido")
	}
	if c.SMTPServidor != "" || c.SMTPRemitente != "" {
		if c.SMTPServidor == "" || !correoValido(c.SMTPRemitente) {
			return errors.New("indique el servidor de correo y un remitente válido")
		}
	}
	if c.AvisoCorreo != "" && !correoValido(c.AvisoCorreo) {
		return errors.New("el correo de aviso no es válido")
	}
	if (smtpClave != "" || demoClave != "") && s.caja == nil {
		return errors.New("el servidor no tiene CONTABB_CLAVE_MAESTRA: no se pueden guardar claves")
	}
	if c.DemoActivo {
		switch {
		case c.SMTPServidor == "":
			return errors.New("para enviar la demo configure primero la cuenta de correo")
		case c.DemoLicencia == "" || c.DemoUsuario == "":
			return errors.New("indique la licencia y el usuario de la demo")
		case c.DemoAsunto == "" || c.DemoMensaje == "":
			return errors.New("indique el asunto y el mensaje del correo de la demo")
		}
		if demoClave == "" {
			old, err := s.Config(ctx)
			if err != nil {
				return err
			}
			if !old.TieneDemoClave || old.DemoLicencia != c.DemoLicencia || old.DemoUsuario != c.DemoUsuario {
				return errors.New("indique la clave del usuario de la demo")
			}
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE plataforma_config SET smtp_servidor=$1, smtp_puerto=$2, smtp_usuario=$3, smtp_remitente=$4,
		smtp_nombre=$5, aviso_correo=$6, demo_activo=$7, demo_licencia=$8, demo_usuario=$9, demo_url=$10, demo_asunto=$11, demo_mensaje=$12
		WHERE id = 1`, c.SMTPServidor, c.SMTPPuerto, c.SMTPUsuario, c.SMTPRemitente, c.SMTPNombre, c.AvisoCorreo, c.DemoActivo,
		c.DemoLicencia, c.DemoUsuario, c.DemoURL, c.DemoAsunto, c.DemoMensaje); err != nil {
		return err
	}
	if smtpClave != "" {
		sealed, err := s.caja.Cifrar([]byte(smtpClave), ctxSMTP)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE plataforma_config SET smtp_clave = $1 WHERE id = 1`, sealed); err != nil {
			return err
		}
	}
	if demoClave != "" {
		if len(demoClave) < 8 {
			return errors.New("la clave de la demo debe tener al menos 8 caracteres")
		}
		if err := s.claveDemo(ctx, c.DemoLicencia, c.DemoUsuario, demoClave); err != nil {
			return err
		}
		sealed, err := s.caja.Cifrar([]byte(demoClave), ctxDemo)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE plataforma_config SET demo_clave = $1 WHERE id = 1`, sealed); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// claveDemo sets the password of the demo user, which must exist and must
// not be the licence's administrator.
func (s *Service) claveDemo(ctx context.Context, licencia, usuario, clave string) error {
	var id int
	if err := s.pool.QueryRow(ctx, `SELECT id FROM licencias WHERE codigo = $1`, licencia).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("no existe la licencia %s", licencia)
		}
		return err
	}
	hash, err := password.Hash(clave)
	if err != nil {
		return err
	}
	var admin bool
	err = s.pool.QueryRow(db.ConLicencia(ctx, id), `UPDATE usuarios SET password_hash = $2 WHERE licencia_id = $3 AND alias = $1 AND NOT es_admin RETURNING es_admin`,
		usuario, hash, id).Scan(&admin)
	if errors.Is(err, pgx.ErrNoRows) {
		var existe bool
		s.pool.QueryRow(db.ConLicencia(ctx, id), `SELECT EXISTS (SELECT 1 FROM usuarios WHERE licencia_id = $2 AND alias = $1)`, usuario, id).Scan(&existe)
		if existe {
			return fmt.Errorf("%s es administrador de la licencia %s: la demo necesita un usuario sin permisos de administración", usuario, licencia)
		}
		return fmt.Errorf("no existe el usuario %s en la licencia %s; créelo primero", usuario, licencia)
	}
	return err
}

func correoValido(s string) bool {
	c := Contacto{Nombre: "x", Correo: s}
	return c.Normalizar() == nil
}

// mensajeDemo fills the demo e-mail for a request.
func (c Config) mensajeDemo(k Contacto) correo.Mensaje {
	r := strings.NewReplacer("{nombre}", k.Nombre, "{licencia}", c.DemoLicencia, "{usuario}", c.DemoUsuario, "{clave}", c.demoClave,
		"{url}", c.DemoURL)
	texto := html.EscapeString(r.Replace(c.DemoMensaje))
	cuerpo := `<div style="font-family:Arial,sans-serif;font-size:15px;line-height:1.5;color:#0f1b2d">` +
		strings.ReplaceAll(texto, "\n", "<br>") + `</div>`
	return correo.Mensaje{Para: []string{k.Correo}, ResponderA: c.AvisoCorreo, Asunto: r.Replace(c.DemoAsunto), HTML: cuerpo}
}

// EnviarDemo mails the demo data to a request and records the outcome.
func (s *Service) EnviarDemo(ctx context.Context, id int) error {
	c, err := s.Config(ctx)
	if err != nil {
		return err
	}
	k, err := s.Contacto(ctx, id)
	if err != nil {
		return err
	}
	if c.DemoLicencia == "" || c.DemoUsuario == "" || !c.TieneDemoClave {
		return errors.New("configure la licencia, el usuario y la clave de la demo")
	}
	err = s.Enviar(ctx, c.Correo(), c.mensajeDemo(k))
	if err != nil {
		s.pool.Exec(ctx, `UPDATE contactos SET demo_error = $2 WHERE id = $1`, id, err.Error())
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE contactos SET demo_enviado = now(), demo_error = '' WHERE id = $1`, id)
	return err
}

// avisar tells the owner of a new request.
func (s *Service) avisar(ctx context.Context, c Config, k Contacto) error {
	fila := func(etiqueta, valor string) string {
		if valor == "" {
			return ""
		}
		return `<tr><td style="padding:4px 12px 4px 0;color:#52606f">` + etiqueta + `</td><td style="padding:4px 0">` +
			strings.ReplaceAll(html.EscapeString(valor), "\n", "<br>") + `</td></tr>`
	}
	cuerpo := `<div style="font-family:Arial,sans-serif;font-size:15px;color:#0f1b2d"><p>Nueva solicitud de demostración en el sitio:</p><table>` +
		fila("Nombre", k.Nombre) + fila("Correo", k.Correo) + fila("Teléfono", k.Telefono) + fila("Mensaje", k.Mensaje) + `</table></div>`
	return s.Enviar(ctx, c.Correo(), correo.Mensaje{Para: []string{c.AvisoCorreo}, ResponderA: k.Correo,
		Asunto: "Solicitud de demo: " + k.Nombre, HTML: cuerpo})
}

// Atender mails a new request: the demo data to the visitor when enabled,
// and a notice to the owner. Failures are logged and recorded; the request
// is already saved.
func (s *Service) Atender(id int) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := s.Config(ctx)
	if err != nil || c.SMTPServidor == "" {
		if err != nil {
			log.Printf("solicitud %d: %v", id, err)
		}
		return
	}
	if c.DemoActivo {
		if err := s.EnviarDemo(ctx, id); err != nil {
			log.Printf("solicitud %d: correo de la demo: %v", id, err)
		}
	}
	if c.AvisoCorreo != "" {
		k, err := s.Contacto(ctx, id)
		if err == nil {
			err = s.avisar(ctx, c, k)
		}
		if err != nil {
			log.Printf("solicitud %d: aviso: %v", id, err)
		}
	}
}

// Probar sends a test message to the notice address (or to the sender).
func (s *Service) Probar(ctx context.Context) (string, error) {
	c, err := s.Config(ctx)
	if err != nil {
		return "", err
	}
	para := c.AvisoCorreo
	if para == "" {
		para = c.SMTPRemitente
	}
	if para == "" {
		return "", errors.New("configure primero la cuenta de correo")
	}
	return para, s.Enviar(ctx, c.Correo(), correo.Mensaje{Para: []string{para}, Asunto: "Prueba de correo de contabb",
		HTML: `<p style="font-family:Arial,sans-serif">La cuenta de correo de la plataforma funciona.</p>`})
}
