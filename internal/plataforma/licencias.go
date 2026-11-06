package plataforma

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"contabb/internal/db"
	"contabb/internal/money"
	"contabb/internal/password"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Licencia is a customer of the platform with its commercial data.
type Licencia struct {
	ID                                                int
	Codigo, Nombre, Subdominio, Plan                  string
	Activo                                            bool
	RUC, ContactoNombre, ContactoCorreo, ContactoFono string
	Cuota                                             money.Amount
	Moneda, Periodicidad                              string
	Vence                                             *time.Time
	Notas                                             string
	Creado                                            time.Time
	Empresas, Usuarios                                int // filled by Licencias and Licencia
}

var (
	Planes         = []string{"mype", "enterprise"}
	Periodicidades = []string{"mensual", "trimestral", "semestral", "anual"}
	Monedas        = []string{"PEN", "USD"}
	codigoLicencia = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
)

// PorVencer is how close to its due date a licence is flagged.
const PorVencer = 7 * 24 * time.Hour

// Situacion describes the payment state: "sin-fecha", "vencida",
// "por-vencer" or "al-dia".
func (l Licencia) Situacion(hoy time.Time) string {
	switch {
	case l.Vence == nil:
		return "sin-fecha"
	case l.Vence.Before(dia(hoy)):
		return "vencida"
	case l.Vence.Before(dia(hoy).Add(PorVencer)):
		return "por-vencer"
	}
	return "al-dia"
}

func dia(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

const licenciaCols = `id, codigo, nombre, COALESCE(subdominio, ''), plan, activo, ruc, contacto_nombre, contacto_correo, contacto_telefono,
	cuota, moneda, periodicidad, vence, notas, creado FROM licencias`

func scanLicencia(row pgx.Row) (Licencia, error) {
	var l Licencia
	err := row.Scan(&l.ID, &l.Codigo, &l.Nombre, &l.Subdominio, &l.Plan, &l.Activo, &l.RUC, &l.ContactoNombre, &l.ContactoCorreo,
		&l.ContactoFono, &l.Cuota, &l.Moneda, &l.Periodicidad, &l.Vence, &l.Notas, &l.Creado)
	return l, err
}

// contar fills the companies and users of l; they sit behind the licence's
// row-level security.
func (s *Service) contar(ctx context.Context, l *Licencia) error {
	return s.pool.QueryRow(db.ConLicencia(ctx, l.ID), `SELECT (SELECT count(*) FROM empresas WHERE licencia_id = $1 AND activo),
		(SELECT count(*) FROM usuarios WHERE licencia_id = $1 AND activo)`, l.ID).
		Scan(&l.Empresas, &l.Usuarios)
}

func (s *Service) Licencias(ctx context.Context) ([]Licencia, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+licenciaCols+` ORDER BY activo DESC, codigo`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Licencia, error) { return scanLicencia(r) })
	if err != nil {
		return nil, err
	}
	for i := range out {
		if err := s.contar(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) Licencia(ctx context.Context, id int) (Licencia, error) {
	l, err := scanLicencia(s.pool.QueryRow(ctx, `SELECT `+licenciaCols+` WHERE id = $1`, id))
	if err != nil {
		return l, err
	}
	return l, s.contar(ctx, &l)
}

// GuardarLicencia creates (ID 0) or updates a licence and returns its id.
// contacto, when not zero, is the demo request it comes from.
func (s *Service) GuardarLicencia(ctx context.Context, l Licencia, contacto int) (int, error) {
	l.Codigo = strings.ToLower(strings.TrimSpace(l.Codigo))
	l.Subdominio = strings.ToLower(strings.TrimSpace(l.Subdominio))
	l.Nombre = strings.ToUpper(strings.Join(strings.Fields(l.Nombre), " "))
	l.ContactoCorreo = strings.TrimSpace(l.ContactoCorreo)
	switch {
	case !codigoLicencia.MatchString(l.Codigo):
		return 0, errors.New("el código de la licencia lleva de 1 a 8 letras minúsculas o números")
	case l.Subdominio != "" && !codigoLicencia.MatchString(l.Subdominio):
		return 0, errors.New("el subdominio lleva de 1 a 8 letras minúsculas o números")
	case l.Subdominio == "www":
		return 0, errors.New("el subdominio www está reservado")
	case l.Nombre == "":
		return 0, errors.New("indique el nombre de la licencia")
	case !slices.Contains(Planes, l.Plan):
		return 0, errors.New("plan inválido")
	case !slices.Contains(Periodicidades, l.Periodicidad):
		return 0, errors.New("periodicidad inválida")
	case !slices.Contains(Monedas, l.Moneda):
		return 0, errors.New("moneda inválida")
	case l.Cuota < 0:
		return 0, errors.New("la cuota no puede ser negativa")
	}
	if l.ContactoCorreo != "" {
		if c := (Contacto{Nombre: "x", Correo: l.ContactoCorreo}); c.Normalizar() != nil {
			return 0, errors.New("el correo de contacto no es válido")
		}
	}
	var sub *string
	if l.Subdominio != "" {
		sub = &l.Subdominio
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	args := []any{l.Codigo, l.Nombre, sub, l.Plan, l.Activo, strings.TrimSpace(l.RUC), strings.TrimSpace(l.ContactoNombre), l.ContactoCorreo,
		strings.TrimSpace(l.ContactoFono), l.Cuota, l.Moneda, l.Periodicidad, l.Vence, strings.TrimSpace(l.Notas)}
	id := l.ID
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre, subdominio, plan, activo, ruc, contacto_nombre, contacto_correo,
			contacto_telefono, cuota, moneda, periodicidad, vence, notas) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
			args...).Scan(&id)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `UPDATE licencias SET codigo=$1, nombre=$2, subdominio=$3, plan=$4, activo=$5, ruc=$6, contacto_nombre=$7,
			contacto_correo=$8, contacto_telefono=$9, cuota=$10, moneda=$11, periodicidad=$12, vence=$13, notas=$14 WHERE id=$15`,
			append(args, id)...)
		if err == nil && tag.RowsAffected() == 0 {
			return 0, errors.New("la licencia no existe")
		}
	}
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			if strings.Contains(pe.ConstraintName, "subdominio") {
				return 0, fmt.Errorf("el subdominio %s ya es de otra licencia", l.Subdominio)
			}
			return 0, fmt.Errorf("ya existe una licencia con el código %s", l.Codigo)
		}
		return 0, err
	}
	if contacto != 0 {
		if _, err := tx.Exec(ctx, `UPDATE contactos SET licencia_id = $2, estado = 'atendido' WHERE id = $1`, contacto, id); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// Usuario is a user of a licence, as the console shows it.
type Usuario struct {
	Alias, Nombre   string
	EsAdmin, Activo bool
}

func (s *Service) Usuarios(ctx context.Context, licencia int) ([]Usuario, error) {
	rows, err := s.pool.Query(db.ConLicencia(ctx, licencia), `SELECT alias, nombre, es_admin, activo FROM usuarios WHERE licencia_id = $1
		ORDER BY NOT es_admin, alias`, licencia)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Usuario, error) {
		var u Usuario
		err := r.Scan(&u.Alias, &u.Nombre, &u.EsAdmin, &u.Activo)
		return u, err
	})
}

// GuardarAdmin creates the licence's administrator, or resets the password
// of an existing user and makes it administrator.
func (s *Service) GuardarAdmin(ctx context.Context, licencia int, alias, nombre, clave string) error {
	alias = strings.ToUpper(strings.TrimSpace(alias))
	if alias == "" || len(alias) > 10 {
		return errors.New("el alias lleva de 1 a 10 caracteres")
	}
	if len(clave) < 8 {
		return errors.New("la clave debe tener al menos 8 caracteres")
	}
	if nombre = strings.TrimSpace(nombre); nombre == "" {
		nombre = alias
	}
	hash, err := password.Hash(clave)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(db.ConLicencia(ctx, licencia), `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash, es_admin) VALUES ($4, $1, $2, $3, true)
		ON CONFLICT (licencia_id, alias) DO UPDATE SET password_hash = EXCLUDED.password_hash, es_admin = true, activo = true`,
		alias, nombre, hash, licencia)
	return err
}

// Pago is a payment of a licence covering Desde..Hasta.
type Pago struct {
	ID, LicenciaID            int
	Licencia                  string // code, in the list of every payment
	Fecha, Desde, Hasta       time.Time
	Importe                   money.Amount
	Moneda, Medio, Referencia string
	Notas, Usuario            string
	Creado                    time.Time
}

// Pagos lists a licence's payments, or every licence's with licencia 0.
func (s *Service) Pagos(ctx context.Context, licencia int) ([]Pago, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.licencia_id, l.codigo, p.fecha, p.desde, p.hasta, p.importe, p.moneda, p.medio, p.referencia,
		p.notas, COALESCE(u.nombre, ''), p.creado FROM licencia_pagos p JOIN licencias l ON l.id = p.licencia_id
		LEFT JOIN plataforma_usuarios u ON u.id = p.usuario_id
		WHERE $1 = 0 OR p.licencia_id = $1 ORDER BY p.fecha DESC, p.id DESC LIMIT 500`, licencia)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Pago, error) {
		var p Pago
		err := r.Scan(&p.ID, &p.LicenciaID, &p.Licencia, &p.Fecha, &p.Desde, &p.Hasta, &p.Importe, &p.Moneda, &p.Medio, &p.Referencia,
			&p.Notas, &p.Usuario, &p.Creado)
		return p, err
	})
}

// RegistrarPago saves a payment; the licence is then paid at least until
// its end (a later due date never moves back).
func (s *Service) RegistrarPago(ctx context.Context, usuario int, p Pago) error {
	switch {
	case p.Fecha.IsZero() || p.Desde.IsZero() || p.Hasta.IsZero():
		return errors.New("indique la fecha del pago y el periodo que cubre")
	case p.Hasta.Before(p.Desde):
		return errors.New("el periodo termina antes de empezar")
	case p.Importe <= 0:
		return errors.New("el importe debe ser mayor que cero")
	case !slices.Contains(Monedas, p.Moneda):
		return errors.New("moneda inválida")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO licencia_pagos (licencia_id, fecha, desde, hasta, importe, moneda, medio, referencia, notas, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, p.LicenciaID, p.Fecha, p.Desde, p.Hasta, p.Importe, p.Moneda,
		strings.TrimSpace(p.Medio), strings.TrimSpace(p.Referencia), strings.TrimSpace(p.Notas), usuario); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE licencias SET vence = GREATEST(vence, $2) WHERE id = $1`, p.LicenciaID, p.Hasta); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EliminarPago deletes a payment registered by mistake and returns its
// licence. The due date goes back to the latest payment left only when the
// deleted one had set it.
func (s *Service) EliminarPago(ctx context.Context, id int) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var licencia int
	var hasta time.Time
	if err := tx.QueryRow(ctx, `DELETE FROM licencia_pagos WHERE id = $1 RETURNING licencia_id, hasta`, id).Scan(&licencia, &hasta); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, errors.New("el pago no existe")
		}
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE licencias SET vence = (SELECT max(hasta) FROM licencia_pagos WHERE licencia_id = $1)
		WHERE id = $1 AND vence = $2`, licencia, hasta); err != nil {
		return 0, err
	}
	return licencia, tx.Commit(ctx)
}

// Resumen holds the console's home figures.
type Resumen struct {
	Activas, Vencidas, PorVencer, ContactosNuevos int
	CobradoMes                                    []Monto // this month, by currency
}

type Monto struct {
	Moneda  string
	Importe money.Amount
}

func (s *Service) Resumen(ctx context.Context, hoy time.Time) (Resumen, error) {
	var r Resumen
	h := dia(hoy)
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE activo),
			count(*) FILTER (WHERE activo AND vence < $1),
			count(*) FILTER (WHERE activo AND vence >= $1 AND vence < $2),
			(SELECT count(*) FROM contactos WHERE estado = 'nuevo')
		FROM licencias`, h, h.Add(PorVencer)).Scan(&r.Activas, &r.Vencidas, &r.PorVencer, &r.ContactosNuevos); err != nil {
		return r, err
	}
	rows, err := s.pool.Query(ctx, `SELECT moneda, sum(importe) FROM licencia_pagos WHERE fecha >= $1 GROUP BY moneda ORDER BY moneda`,
		time.Date(h.Year(), h.Month(), 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		return r, err
	}
	r.CobradoMes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Monto, error) {
		var m Monto
		err := row.Scan(&m.Moneda, &m.Importe)
		return m, err
	})
	return r, err
}
