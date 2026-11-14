package hotel

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// ---- cargo a habitación desde el punto de venta ----

// HabitacionesPOS lists the stays in house a till can charge to, by room,
// with their main guest.
func (s *Service) HabitacionesPOS(ctx context.Context, empresa int) ([]pos.Habitacion, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, 'E-' || lpad(e.numero::text, 6, '0'), h.numero,
			COALESCE((SELECT trim(g.nombres || ' ' || g.apellidos) FROM hot_estadia_huespedes x JOIN hot_huespedes g ON g.id = x.huesped_id
				WHERE x.estadia_id = e.id ORDER BY x.titular DESC, g.nombres LIMIT 1), ''), 'A', e.cliente_doc, e.cliente_nombre
		FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id
		WHERE e.empresa_id=$1 AND e.estado = 'en_casa' ORDER BY h.numero`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[pos.Habitacion])
}

// HabitacionPOS is a stay in house a till charges to, with the customer of
// the folio: A who pays the stay, B the main guest.
func (s *Service) HabitacionPOS(ctx context.Context, empresa int, estadia int64, folio string) (pos.Habitacion, error) {
	if estadia == 0 {
		return pos.Habitacion{}, contab.ValidationError{"elija la habitación a la que se carga el consumo"}
	}
	e, err := s.Estadia(ctx, empresa, estadia)
	if err != nil {
		return pos.Habitacion{}, err
	}
	if e.Estado != EnCasa {
		return pos.Habitacion{}, contab.ValidationError{"la habitación " + e.Habitacion + " ya hizo el check-out"}
	}
	t := e.Titular()
	h := pos.Habitacion{EstadiaID: e.ID, Estadia: e.Codigo(), Habitacion: e.Habitacion, Huesped: t.Nombre(), Folio: "A",
		ClienteDoc: e.ClienteDoc, ClienteNombre: e.ClienteNombre}
	if folio == "B" {
		h.Folio, h.ClienteDoc, h.ClienteNombre = "B", t.NumeroDoc, t.Nombre()
	}
	if h.ClienteDoc == "-" {
		h.ClienteDoc = ""
	}
	return h, nil
}

// CargarPOS puts a till's sales order on a stay's folio as a consumption
// of the hotel day, inside the sale's transaction. The stay is locked, so
// a check-out closing it waits for the charge (and then sees it).
func (s *Service) CargarPOS(ctx context.Context, tx pgx.Tx, empresa, usuario int, estadia, orden int64, folio, descripcion string,
	importe money.Amount) error {
	var estado, habitacion string
	if err := tx.QueryRow(ctx, `SELECT e.estado, h.numero FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id
		WHERE e.id=$1 AND e.empresa_id=$2 FOR UPDATE OF e`, estadia, empresa).Scan(&estado, &habitacion); err != nil {
		return contab.ValidationError{"la estadía no existe"}
	}
	if estado != EnCasa {
		return contab.ValidationError{"la habitación " + habitacion + " ya hizo el check-out"}
	}
	if folio != "B" {
		folio = "A"
	}
	_, err := tx.Exec(ctx, `INSERT INTO hot_cargos (empresa_id, estadia_id, fecha, concepto, descripcion, importe, orden_id, folio, usuario_id)
		VALUES ($1,$2,$3,'consumo',$4,$5,$6,$7,NULLIF($8, 0))`, empresa, estadia, Hoy(), strings.TrimSpace(descripcion), importe, orden, folio, usuario)
	return err
}

// Vale is what a charge slip of the till shows: the room, the guest and
// the folio a sales order went to.
type Vale struct {
	Estadia, Habitacion, Huesped, Folio string
}

// ValeDeOrden is the charge slip of a sales order charged to a room, if it
// is one.
func (s *Service) ValeDeOrden(ctx context.Context, empresa int, orden int64) (Vale, bool) {
	var estadia int64
	var v Vale
	if err := s.pool.QueryRow(ctx, `SELECT estadia_id, folio FROM hot_cargos WHERE orden_id=$1 AND empresa_id=$2`, orden, empresa).
		Scan(&estadia, &v.Folio); err != nil {
		return v, false
	}
	e, err := s.Estadia(ctx, empresa, estadia)
	if err != nil {
		return v, false
	}
	v.Estadia, v.Habitacion, v.Huesped = e.Codigo(), e.Habitacion, e.Titular().Nombre()
	return v, true
}
