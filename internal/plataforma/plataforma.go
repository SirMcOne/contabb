// Package plataforma holds what belongs to the platform rather than to a
// licence: the owner's console with the licences and their payments, the
// demo requests left on the public site and the platform's mail account.
// It works through the owner's connection: the web server's role cannot
// reach these tables.
package plataforma

import (
	"context"
	"io"

	"contabb/internal/correo"
	"contabb/internal/secreto"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	pool *pgxpool.Pool
	caja *secreto.Caja
	// Enviar delivers mail; tests replace it.
	Enviar func(ctx context.Context, c correo.Config, m correo.Mensaje) error
	// Respaldar writes a full copy of the database (PgDump); nil disables
	// the backup and so the clean-ups.
	Respaldar func(ctx context.Context, w io.Writer) error
}

// New takes the owner's pool; caja (nil without a master key) seals the
// stored passwords.
func New(pool *pgxpool.Pool, caja *secreto.Caja) *Service {
	return &Service{pool: pool, caja: caja, Enviar: correo.Enviar}
}

// CajaLista tells whether passwords can be stored.
func (s *Service) CajaLista() bool { return s.caja != nil }
