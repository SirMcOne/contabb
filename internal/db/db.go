// Package db opens the PostgreSQL pool and applies embedded migrations.
package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// IARole runs the SQL written by the AI assistant: read-only, a subset of
// tables and columns, and (migration 008) only the user's companies.
const IARole = "contabb_ia"

// IATablas are the tables (and columns) the AI may read.
var IATablas = map[string]string{
	"empresas":           "id, codigo, nombre, ruc, pais",
	"cuentas":            "*",
	"anexos":             "*",
	"comprobantes":       "*",
	"comprobante_lineas": "*",
	"registros":          "*",
	"tablas_generales":   "*",
	"periodos":           "*",
	"tipos_cambio":       "*",
	"ubigeos":            "*",
	"cpe":                "id, empresa_id, tipo, serie, numero, fecha_emision, cliente_doc, cliente_nombre, moneda, total, estado, comprobante_id",
}

// AppRole is the PostgreSQL role the web server uses: it owns nothing, so
// row-level security applies to every query it runs.
const AppRole = "contabb_app"

type licenciaKey struct{}

// ConLicencia returns a context whose database work is limited to licencia.
func ConLicencia(ctx context.Context, licencia int) context.Context {
	return context.WithValue(ctx, licenciaKey{}, licencia)
}

// Licencia returns the licence carried by ctx, if any.
func Licencia(ctx context.Context) (int, bool) {
	id, ok := ctx.Value(licenciaKey{}).(int)
	return id, ok && id > 0
}

// Open connects to PostgreSQL. Every connection taken from the pool gets
// app.licencia from the caller's context (empty when there is none, so a
// query without a licence sees no rows). With setRole, connections switch
// to that role first.
func Open(ctx context.Context, url string, setRole ...string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if len(setRole) > 0 && setRole[0] != "" {
		role := pgx.Identifier{setRole[0]}.Sanitize()
		cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "SET ROLE "+role)
			return err
		}
	}
	cfg.PrepareConn = func(ctx context.Context, c *pgx.Conn) (bool, error) {
		v := ""
		if id, ok := Licencia(ctx); ok {
			v = strconv.Itoa(id)
		}
		if _, err := c.Exec(ctx, "SELECT set_config('app.licencia', $1, false)", v); err != nil {
			return false, err
		}
		return true, nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("no se pudo conectar a PostgreSQL: %w", err)
	}
	return pool, nil
}

// Migrate applies every migrations/NNN_*.sql not yet recorded, each in its
// own transaction.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY, aplicado timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		version, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migración con nombre inválido %s", base)
		}
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sqlText, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("%s: %w", base, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

// GrantApp gives AppRole access to the tables, when the role exists. It
// runs after Migrate so new tables are covered too; licencias and the labour
// legislation stay read-only for the web server and the platform tables are
// out of its reach.
func GrantApp(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `DO $$
	BEGIN
		IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+AppRole+`') THEN
			GRANT USAGE ON SCHEMA public TO `+AppRole+`;
			GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO `+AppRole+`;
			REVOKE INSERT, UPDATE, DELETE ON licencias, schema_migrations, ubigeos, laboral_tablas, laboral_parametros,
				laboral_quinta_tramos, laboral_afp, laboral_regimenes, laboral_feriados, cumplimiento_cronograma FROM `+AppRole+`;
			-- the platform console works through the owner's connection
			REVOKE ALL ON contactos, licencia_pagos, plataforma_usuarios, plataforma_sesiones, plataforma_config, plataforma_respaldos,
				licencia_limpiezas, laboral_bitacora FROM `+AppRole+`;
			GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO `+AppRole+`;
		END IF;
	END $$`)
	if err != nil {
		return err
	}
	var hay bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, IARole).Scan(&hay); err != nil || !hay {
		return err
	}
	sql := "REVOKE ALL ON ALL TABLES IN SCHEMA public FROM " + IARole + "; GRANT USAGE ON SCHEMA public TO " + IARole + "; "
	for t, cols := range IATablas {
		if cols == "*" {
			sql += "GRANT SELECT ON " + t + " TO " + IARole + "; "
		} else {
			sql += "GRANT SELECT (" + cols + ") ON " + t + " TO " + IARole + "; "
		}
	}
	if _, err := pool.Exec(ctx, sql); err != nil {
		return err
	}
	// granting the role needs admin rights; the installer does it as postgres
	var miembro bool
	if err := pool.QueryRow(ctx, `SELECT pg_has_role($1, $2, 'MEMBER')`, AppRole, IARole).Scan(&miembro); err != nil || miembro {
		return err
	}
	_, err = pool.Exec(ctx, "GRANT "+IARole+" TO "+AppRole)
	return err
}
