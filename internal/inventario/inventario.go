// Package inventario keeps the stock of the goods marked as stocked, for the
// companies that keep inventories: warehouses, movements by hand, lots,
// physical counts, the kardex at weighted average or FIFO cost, and the
// monthly cost entry. The kardex is computed from the movements by hand and
// from the documents that already move goods: receptions of purchase
// orders, sales dispatch guides and electronic invoices sold without one.
package inventario

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
}

func New(pool *pgxpool.Pool, c *contab.Service) *Service { return &Service{pool: pool, contab: c} }

// Costing methods.
const (
	Promedio = "promedio" // weighted average, recomputed on each entry
	PEPS     = "peps"     // first in, first out
)

// Config is the company's inventory setup.
type Config struct {
	Metodo          string
	Desde           time.Time // documents before it do not move stock; zero: all
	Almacen         string    // where receptions and sales move stock
	Subdiario       string    // the monthly cost entry's
	CtaFaltantes    string
	CtaSobrantes    string
	CtaOtrasSalidas string
	// production: the materials consumed and the goods finished
	CtaConsumo, CtaProduccion string
}

// Activo tells whether the company keeps inventories (set in the purchasing setup).
func (s *Service) Activo(ctx context.Context, empresa int) bool {
	var ok bool
	s.pool.QueryRow(ctx, `SELECT inventario FROM compras_config WHERE empresa_id=$1`, empresa).Scan(&ok)
	return ok
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{Metodo: Promedio}
	var desde *time.Time
	err := s.pool.QueryRow(ctx, `SELECT metodo, desde, almacen, subdiario, cta_faltantes, cta_sobrantes, cta_otras_salidas,
			cta_consumo, cta_produccion
		FROM inventario_config WHERE empresa_id=$1`, empresa).Scan(&c.Metodo, &desde, &c.Almacen, &c.Subdiario, &c.CtaFaltantes,
		&c.CtaSobrantes, &c.CtaOtrasSalidas, &c.CtaConsumo, &c.CtaProduccion)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if desde != nil {
		c.Desde = *desde
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	var errs contab.ValidationError
	if c.Metodo != Promedio && c.Metodo != PEPS {
		errs = append(errs, "el método de valuación es promedio ponderado o PEPS")
	}
	c.Almacen, c.Subdiario = strings.ToUpper(strings.TrimSpace(c.Almacen)), strings.TrimSpace(c.Subdiario)
	if c.Almacen != "" && !s.existeAlmacen(ctx, empresa, c.Almacen) {
		errs = append(errs, fmt.Sprintf("el almacén %s no existe", c.Almacen))
	}
	if c.Subdiario != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.Subdiario).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
		}
	}
	for _, x := range []*string{&c.CtaFaltantes, &c.CtaSobrantes, &c.CtaOtrasSalidas, &c.CtaConsumo, &c.CtaProduccion} {
		*x = strings.TrimSpace(*x)
		if *x != "" {
			if m := s.cuentaImputable(ctx, empresa, *x); m != "" {
				errs = append(errs, m)
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	var desde any
	if !c.Desde.IsZero() {
		desde = c.Desde
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO inventario_config (empresa_id, metodo, desde, almacen, subdiario, cta_faltantes, cta_sobrantes,
			cta_otras_salidas, cta_consumo, cta_produccion) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (empresa_id) DO UPDATE SET metodo=EXCLUDED.metodo, desde=EXCLUDED.desde, almacen=EXCLUDED.almacen,
			subdiario=EXCLUDED.subdiario, cta_faltantes=EXCLUDED.cta_faltantes, cta_sobrantes=EXCLUDED.cta_sobrantes,
			cta_otras_salidas=EXCLUDED.cta_otras_salidas, cta_consumo=EXCLUDED.cta_consumo, cta_produccion=EXCLUDED.cta_produccion`,
		empresa, c.Metodo, desde, c.Almacen, c.Subdiario, c.CtaFaltantes, c.CtaSobrantes, c.CtaOtrasSalidas, c.CtaConsumo, c.CtaProduccion)
	return err
}

func (s *Service) cuentaImputable(ctx context.Context, empresa int, cuenta string) string {
	var imputable, activo bool
	err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&imputable, &activo)
	switch {
	case err != nil:
		return fmt.Sprintf("la cuenta %s no existe", cuenta)
	case !imputable || !activo:
		return fmt.Sprintf("la cuenta %s no admite movimiento", cuenta)
	}
	return ""
}

// ---- almacenes ----

// Almacen is a warehouse.
type Almacen struct {
	Codigo, Descripcion, Direccion string
	Establecimiento                string // SUNAT annex code
	Activo                         bool
}

func (s *Service) Almacenes(ctx context.Context, empresa int, soloActivos bool) ([]Almacen, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, descripcion, direccion, establecimiento, activo FROM almacenes
		WHERE empresa_id=$1 AND (activo OR NOT $2) ORDER BY codigo`, empresa, soloActivos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Almacen])
}

func (s *Service) existeAlmacen(ctx context.Context, empresa int, codigo string) bool {
	var ok bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM almacenes WHERE empresa_id=$1 AND codigo=$2 AND activo)`, empresa, codigo).Scan(&ok)
	return ok
}

// GuardarAlmacen creates or changes a warehouse.
func (s *Service) GuardarAlmacen(ctx context.Context, empresa int, a Almacen) error {
	a.Codigo, a.Descripcion = strings.ToUpper(strings.TrimSpace(a.Codigo)), strings.ToUpper(strings.TrimSpace(a.Descripcion))
	a.Direccion, a.Establecimiento = strings.TrimSpace(a.Direccion), strings.TrimSpace(a.Establecimiento)
	var errs contab.ValidationError
	if a.Codigo == "" || len(a.Codigo) > 10 {
		errs = append(errs, "el código del almacén tiene de 1 a 10 caracteres")
	}
	if a.Descripcion == "" {
		errs = append(errs, "indique la descripción del almacén")
	}
	if a.Establecimiento == "" {
		a.Establecimiento = "0000"
	}
	if len(a.Establecimiento) != 4 {
		errs = append(errs, "el código de establecimiento de SUNAT tiene 4 dígitos")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO almacenes (empresa_id, codigo, descripcion, direccion, establecimiento, activo)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion,
			direccion=EXCLUDED.direccion, establecimiento=EXCLUDED.establecimiento, activo=EXCLUDED.activo`,
		empresa, a.Codigo, a.Descripcion, a.Direccion, a.Establecimiento, a.Activo)
	return err
}

// ---- tabla 12: tipos de operación ----

// Operacion is a SUNAT table 12 operation type, and whether it is an entry
// (E), an exit (S) or a transfer (T) when registered by hand.
type Operacion struct {
	Codigo, Descripcion string
	Tipo                string
}

// Operaciones are the table 12 operations offered for movements by hand.
var Operaciones = []Operacion{
	{"16", "Saldo inicial", "E"},
	{"02", "Compra", "E"},
	{"18", "Importación", "E"},
	{"19", "Entrada de producción", "E"},
	{"24", "Entrada por devolución del cliente", "E"},
	{"29", "Entrada de bienes en préstamo", "E"},
	{"31", "Entrada de bienes en custodia", "E"},
	{"22", "Entrada por identificación errónea", "E"},
	{"01", "Venta", "S"},
	{"10", "Salida a producción", "S"},
	{"25", "Salida por devolución al proveedor", "S"},
	{"12", "Retiro", "S"},
	{"13", "Mermas", "S"},
	{"14", "Desmedros", "S"},
	{"15", "Destrucción", "S"},
	{"09", "Donación", "S"},
	{"07", "Promoción", "S"},
	{"34", "Publicidad", "S"},
	{"30", "Salida de bienes en préstamo", "S"},
	{"23", "Salida por identificación errónea", "S"},
	{"11", "Transferencia entre almacenes", "T"},
	{"28", "Ajuste por diferencia de inventario", ""},
}

// NombreOperacion names a table 12 operation.
func NombreOperacion(codigo string) string {
	for _, o := range Operaciones {
		if o.Codigo == codigo {
			return o.Descripcion
		}
	}
	return codigo
}

func operacionValida(codigo, tipo string) bool {
	for _, o := range Operaciones {
		if o.Codigo == codigo && o.Tipo == tipo {
			return true
		}
	}
	return false
}
