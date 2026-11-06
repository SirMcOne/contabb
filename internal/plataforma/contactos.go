package plataforma

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Contacto is a demo request from the public site.
type Contacto struct {
	ID                                          int
	Nombre, Correo, Pais, Telefono, Mensaje, IP string
	Estado, Notas                               string
	LicenciaID                                  *int
	Licencia                                    string // code of the licence it became
	DemoEnviado                                 *time.Time
	DemoError                                   string
	Creado                                      time.Time
}

// Estados of a request, in the order they are offered.
var EstadosContacto = []string{"nuevo", "atendido", "descartado"}

// Pais is a country offered for the phone number.
type Pais struct{ Codigo, Nombre, Prefijo string }

// Paises lists Peru first, then the region and the usual others.
var Paises = []Pais{
	{"PE", "Perú", "+51"}, {"AR", "Argentina", "+54"}, {"BO", "Bolivia", "+591"}, {"BR", "Brasil", "+55"},
	{"CL", "Chile", "+56"}, {"CO", "Colombia", "+57"}, {"CR", "Costa Rica", "+506"}, {"CU", "Cuba", "+53"},
	{"EC", "Ecuador", "+593"}, {"SV", "El Salvador", "+503"}, {"ES", "España", "+34"}, {"US", "Estados Unidos", "+1"},
	{"GT", "Guatemala", "+502"}, {"HN", "Honduras", "+504"}, {"MX", "México", "+52"}, {"NI", "Nicaragua", "+505"},
	{"PA", "Panamá", "+507"}, {"PY", "Paraguay", "+595"}, {"PR", "Puerto Rico", "+1"}, {"DO", "República Dominicana", "+1"},
	{"UY", "Uruguay", "+598"}, {"VE", "Venezuela", "+58"}, {"CA", "Canadá", "+1"}, {"DE", "Alemania", "+49"},
	{"FR", "Francia", "+33"}, {"IT", "Italia", "+39"}, {"GB", "Reino Unido", "+44"}, {"CN", "China", "+86"},
	{"JP", "Japón", "+81"},
}

func pais(codigo string) (Pais, bool) {
	for _, p := range Paises {
		if p.Codigo == codigo {
			return p, true
		}
	}
	return Pais{}, false
}

// Normalizar trims and checks a request; the phone gets its country prefix.
func (c *Contacto) Normalizar() error {
	c.Nombre = strings.Join(strings.Fields(c.Nombre), " ")
	c.Correo = strings.TrimSpace(c.Correo)
	c.Mensaje = strings.TrimSpace(c.Mensaje)
	c.Telefono = strings.TrimSpace(c.Telefono)
	if c.Nombre == "" || utf8.RuneCountInString(c.Nombre) > 120 {
		return errors.New("indique su nombre")
	}
	a, err := mail.ParseAddress(c.Correo)
	if err != nil || a.Address != c.Correo || len(c.Correo) > 200 || !strings.Contains(c.Correo[strings.LastIndex(c.Correo, "@"):], ".") {
		return errors.New("indique un correo electrónico válido")
	}
	if utf8.RuneCountInString(c.Mensaje) > 2000 {
		return errors.New("el mensaje es demasiado largo (máximo 2000 caracteres)")
	}
	if c.Telefono == "" {
		c.Pais = ""
		return nil
	}
	p, ok := pais(c.Pais)
	if !ok {
		return errors.New("elija el país del teléfono")
	}
	var digitos strings.Builder
	for _, r := range strings.TrimPrefix(c.Telefono, p.Prefijo+" ") {
		switch {
		case unicode.IsDigit(r):
			digitos.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return errors.New("el teléfono solo lleva números")
		}
	}
	if n := digitos.Len(); n < 6 || n > 15 {
		return errors.New("revise el número de teléfono")
	}
	c.Telefono = p.Prefijo + " " + digitos.String()
	return nil
}

// RegistrarContacto validates and saves a demo request and returns its id.
func (s *Service) RegistrarContacto(ctx context.Context, c Contacto) (int, error) {
	if err := c.Normalizar(); err != nil {
		return 0, err
	}
	var id int
	err := s.pool.QueryRow(ctx, `INSERT INTO contactos (nombre, correo, pais, telefono, mensaje, ip) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		c.Nombre, c.Correo, c.Pais, c.Telefono, c.Mensaje, c.IP).Scan(&id)
	return id, err
}

const contactoCols = `c.id, c.nombre, c.correo, c.pais, c.telefono, c.mensaje, c.ip, c.estado, c.notas, c.licencia_id,
	COALESCE(l.codigo, ''), c.demo_enviado, c.demo_error, c.creado FROM contactos c LEFT JOIN licencias l ON l.id = c.licencia_id`

func scanContacto(row interface{ Scan(...any) error }) (Contacto, error) {
	var c Contacto
	err := row.Scan(&c.ID, &c.Nombre, &c.Correo, &c.Pais, &c.Telefono, &c.Mensaje, &c.IP, &c.Estado, &c.Notas, &c.LicenciaID,
		&c.Licencia, &c.DemoEnviado, &c.DemoError, &c.Creado)
	return c, err
}

// Contactos lists the requests, newest first; estado "" lists them all.
func (s *Service) Contactos(ctx context.Context, estado string) ([]Contacto, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+contactoCols+` WHERE $1 = '' OR c.estado = $1 ORDER BY c.creado DESC LIMIT 500`, estado)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contacto
	for rows.Next() {
		c, err := scanContacto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) Contacto(ctx context.Context, id int) (Contacto, error) {
	return scanContacto(s.pool.QueryRow(ctx, `SELECT `+contactoCols+` WHERE c.id = $1`, id))
}

// SeguirContacto changes a request's state and notes.
func (s *Service) SeguirContacto(ctx context.Context, id int, estado, notas string) error {
	if !slices.Contains(EstadosContacto, estado) {
		return fmt.Errorf("estado inválido: %q", estado)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE contactos SET estado = $2, notas = $3 WHERE id = $1`, id, estado, strings.TrimSpace(notas))
	if err == nil && tag.RowsAffected() == 0 {
		err = errors.New("la solicitud no existe")
	}
	return err
}
