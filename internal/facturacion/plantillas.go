package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// Copiar saves a new draft with all the data of another voucher, dated
// fecha (YYYY-MM-DD): no number, no due date, credit instalments or
// dispatch guides, which belong to the original sale.
func (s *Service) Copiar(ctx context.Context, empresa, usuario int, id int64, fecha string) (int64, error) {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	v := d.Datos
	v.Numero, v.FechaEmision, v.FechaVencimiento = 0, fecha, ""
	v.Cuotas, v.Guias, v.Totales = nil, nil, cpe.Totales{}
	if _, nota := s.tasaReferencia(ctx, empresa, v); !nota {
		if v.PorcentajeIGV, err = s.TasaComprobante(ctx, empresa, fecha, v.Items); err != nil {
			return 0, err
		}
	}
	return s.Guardar(ctx, empresa, usuario, 0, v)
}

// Plantilla is a named detail of items, tied to no voucher type, that is
// loaded when issuing one.
type Plantilla struct {
	ID            int64
	Nombre        string
	Observaciones string
	Items         []cpe.Item
	Modificado    time.Time
}

// Plantillas lists the company's sales templates by name.
func (s *Service) Plantillas(ctx context.Context, empresa int) ([]Plantilla, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, nombre, observaciones, items, modificado FROM cpe_plantillas WHERE empresa_id=$1 ORDER BY nombre`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Plantilla])
}

// Plantilla reads one sales template.
func (s *Service) Plantilla(ctx context.Context, empresa int, id int64) (Plantilla, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, nombre, observaciones, items, modificado FROM cpe_plantillas WHERE id=$1 AND empresa_id=$2`, id, empresa)
	if err != nil {
		return Plantilla{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Plantilla])
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"la plantilla no existe"}
	}
	return p, err
}

// GuardarPlantilla creates (id 0) or replaces a sales template. Its items
// are checked as a voucher's would be; the computed amounts are not kept.
func (s *Service) GuardarPlantilla(ctx context.Context, empresa int, p Plantilla) (int64, error) {
	p.Nombre = strings.TrimSpace(p.Nombre)
	if p.Nombre == "" {
		return 0, contab.ValidationError{"indique el nombre de la plantilla"}
	}
	if len(p.Items) == 0 {
		return 0, contab.ValidationError{"la plantilla necesita al menos un ítem"}
	}
	prueba := cpe.Comprobante{Tipo: cpe.Factura, Moneda: "PEN", Operacion: 1, PorcentajeIGV: "18.00", Items: append([]cpe.Item{}, p.Items...)}
	if err := cpe.Calcular(&prueba); err != nil {
		return 0, err
	}
	for i, it := range p.Items {
		if strings.TrimSpace(it.Descripcion) == "" {
			return 0, contab.ValidationError{fmt.Sprintf("ítem %d: indique la descripción", i+1)}
		}
		it.PrecioUnitario, it.Subtotal, it.IGV, it.Total = "", "", "", ""
		p.Items[i] = it
	}
	if err := s.validarCuentasVentas(ctx, empresa, Config{}, cpe.Comprobante{Items: p.Items}); err != nil {
		return 0, err
	}
	items, err := json.Marshal(p.Items)
	if err != nil {
		return 0, err
	}
	if p.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO cpe_plantillas (empresa_id, nombre, observaciones, items) VALUES ($1,$2,$3,$4) RETURNING id`,
			empresa, p.Nombre, strings.TrimSpace(p.Observaciones), items).Scan(&p.ID)
	} else {
		var tag pgconn.CommandTag
		tag, err = s.pool.Exec(ctx, `UPDATE cpe_plantillas SET nombre=$3, observaciones=$4, items=$5, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			p.ID, empresa, p.Nombre, strings.TrimSpace(p.Observaciones), items)
		if err == nil && tag.RowsAffected() == 0 {
			return 0, contab.ValidationError{"la plantilla no existe"}
		}
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return 0, contab.ValidationError{"ya hay una plantilla llamada " + p.Nombre}
	}
	return p.ID, err
}

// EliminarPlantilla deletes a sales template.
func (s *Service) EliminarPlantilla(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM cpe_plantillas WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// PlantillaDeCPE saves a voucher's items and remarks as a new template,
// named after its customer and number (renamed with a suffix if taken).
func (s *Service) PlantillaDeCPE(ctx context.Context, empresa int, id int64) (int64, error) {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	v := d.Datos
	nombre := strings.TrimSpace(v.ClienteNombre)
	if v.Numero != 0 {
		nombre = fmt.Sprintf("%s · %s-%d", nombre, v.Serie, v.Numero)
	}
	p := Plantilla{Nombre: nombre, Observaciones: v.Observaciones, Items: v.Items}
	for i := 2; ; i++ {
		nid, err := s.GuardarPlantilla(ctx, empresa, p)
		if err == nil || !strings.HasPrefix(err.Error(), "ya hay una plantilla") || i > 20 {
			return nid, err
		}
		p.Nombre = fmt.Sprintf("%s (%d)", nombre, i)
	}
}
